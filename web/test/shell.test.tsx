import { readFileSync } from "node:fs";
import { join } from "node:path";

import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, describe, expect, it, vi } from "vitest";

import { ROUTES, routeFor } from "../src/routes.ts";
import { Rail } from "../src/shell/rail.tsx";
import { Topbar } from "../src/shell/topbar.tsx";
import { parseSnapshot } from "../src/wallboard/snapshot.ts";
import { initialState, reducer, TREND_MS } from "../src/wallboard/store.ts";
import { heat, rank, TONE, worst } from "../src/wallboard/thresholds.ts";
import { snapshotJson } from "./fixture.ts";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("thresholds", () => {
  it("rates figures where higher is better and where lower is better", () => {
    expect([0.85, 0.8, 0.75, 0.6, null].map(TONE.serviceLevel)).toEqual(["ok", "ok", "warn", "breach", undefined]);
    expect([0.02, 0.05, 0.07, 0.12].map(TONE.abandonRate)).toEqual(["ok", "ok", "warn", "breach"]);
    expect([10_000, 20_000, 45_000, 95_000].map(TONE.waitMs)).toEqual(["ok", "ok", "warn", "breach"]);
  });

  it("takes the worse tone and sorts breaches first", () => {
    expect(worst("ok", undefined, "warn")).toBe("warn");
    expect(worst(undefined, "breach", "ok")).toBe("breach");
    expect(worst(undefined)).toBeUndefined();
    expect(["ok", undefined, "breach", "warn"].map((t) => rank(t as never))).toEqual([2, 3, 0, 1]);
    expect([0, 1, 3, 5, 12].map(heat)).toEqual([undefined, 1, 2, 3, 4]);
  });
});

describe("trend baseline", () => {
  const at = (minute: number) => ({ ...parseSnapshot(snapshotJson()), asOf: new Date(Date.UTC(2026, 0, 5, 9, minute)).toISOString() });
  const play = (...minutes: number[]) =>
    minutes.reduce((state, m) => reducer(state, { type: "snapshot", snapshot: at(m) }), initialState);

  it("keeps the figures of about five minutes ago", () => {
    expect(play(0).prev).toBeUndefined();
    expect(play(0, 1, 2).prev?.asOf).toBe(at(0).asOf);
    expect(TREND_MS).toBe(300_000);
    // Past five minutes the baseline moves on to the last figures.
    expect(play(0, 1, 4, 6).prev?.asOf).toBe(at(4).asOf);
  });
});

describe("Rail", () => {
  const routes = ROUTES.filter((r) => !r.adminOnly);

  it("groups the pages and marks the current one", () => {
    render(<Rail routes={routes} current="/report" expanded onToggle={() => {}} />);
    const nav = screen.getByRole("navigation", { name: "Pages" });
    expect(within(nav).getAllByRole("group").map((g) => g.getAttribute("aria-label"))).toEqual([
      "Operations",
      "Planning",
      "Automation",
      "Customers",
      "Admin",
    ]);
    const report = within(nav).getByRole("link", { name: "Report" });
    expect(report.getAttribute("aria-current")).toBe("page");
    // One tab stop: the current page.
    expect(within(nav).getAllByRole("link").filter((a) => a.tabIndex === 0)).toEqual([report]);
  });

  it("gives every page its own symbol from the sprite", () => {
    const sprite = readFileSync(join(process.cwd(), "public/icons.svg"), "utf8");
    const symbols = new Set([...sprite.matchAll(/<symbol id="([a-z-]+)"/g)].map((m) => m[1]));
    const icons = ROUTES.map((r) => r.icon);
    expect(icons.filter((i) => !symbols.has(i))).toEqual([]);
    expect(new Set(icons).size).toBe(icons.length);
  });

  it("drops empty groups and walks the links with the arrow keys", () => {
    const few = routes.filter((r) => r.path === "/" || r.path === "/flow");
    const toggle = vi.fn();
    render(<Rail routes={few} current="/" expanded={false} onToggle={toggle} />);
    expect(screen.getAllByRole("group")).toHaveLength(1);
    const [live, flow] = screen.getAllByRole("link") as [HTMLElement, HTMLElement];
    live.focus();
    fireEvent.keyDown(live, { key: "ArrowDown" });
    expect(document.activeElement).toBe(flow);
    fireEvent.keyDown(flow, { key: "ArrowDown" });
    expect(document.activeElement).toBe(live);
    fireEvent.click(screen.getByRole("button", { name: "Expand navigation" }));
    expect(toggle).toHaveBeenCalledOnce();
  });
});

describe("Topbar", () => {
  const props = { session: null, kiosk: false, onKiosk: () => {}, onSwitch: () => {} };

  it("names the page, keeps the emergency slot empty and shows the clock", () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ configured: true, targets: { up: 3, down: 0 }, alerts: [] }))));
    render(<Topbar {...props} route={routeFor("/report")} monitor />);
    expect(screen.getByText("Planning")).toBeTruthy();
    expect(screen.getByTestId("emergency").textContent).toBe("");
    expect(document.querySelector("time.clock")?.textContent).toMatch(/^\d\d:\d\d:\d\d$/);
    expect(screen.getByText("Simulated")).toBeTruthy();
  });

  it("shows a critical alert in the emergency slot", async () => {
    const alerts = [
      { name: "CRMDown", severity: "critical", since: "2026-01-05T09:00:00Z" },
      { name: "SlowQueue", severity: "warning", since: "2026-01-05T09:00:00Z" },
    ];
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ configured: true, targets: { up: 2, down: 1 }, alerts }))));
    render(<Topbar {...props} route={routeFor("/")} monitor />);
    await waitFor(() => expect(screen.getByTestId("emergency").textContent).toContain("Critical: CRMDown"));
    expect(screen.getByTestId("emergency").textContent).not.toContain("SlowQueue");
  });

  it("does not poll the monitoring for a role without the wallboard", () => {
    const fetch = vi.fn();
    vi.stubGlobal("fetch", fetch);
    render(<Topbar {...props} route={routeFor("/report")} monitor={false} />);
    expect(fetch).not.toHaveBeenCalled();
  });
});
