import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { DeployToast, FADE_MS, LIVE_MS } from "../shop/deploy-toast.tsx";
import { clock, type DeployStatus, parseStatus, STATUS_URL, STREAM_URL } from "./api.ts";
import { Page, STAGES, stageStates } from "./index.tsx";

class FakeEventSource {
  static last: FakeEventSource | null = null;
  listeners: Record<string, ((ev: MessageEvent<string>) => void)[]> = {};
  onerror: (() => void) | null = null;
  url: string;
  closed = false;
  constructor(url: string) {
    this.url = url;
    FakeEventSource.last = this;
  }
  addEventListener(type: string, fn: (ev: MessageEvent<string>) => void) {
    (this.listeners[type] ??= []).push(fn);
  }
  emit(data: unknown) {
    for (const fn of this.listeners["deploy"] ?? []) fn({ data: JSON.stringify(data) } as MessageEvent<string>);
  }
  close() {
    this.closed = true;
  }
}

const IDLE: DeployStatus = { phase: "idle", short_sha: "", title: "", services: {}, started_at: "", updated_at: "", duration_s: 0, history: [] };

function status(over: Partial<DeployStatus>): DeployStatus {
  return { ...IDLE, ...over };
}

let first: unknown = IDLE;

beforeEach(() => {
  FakeEventSource.last = null;
  first = IDLE;
  vi.stubGlobal("EventSource", FakeEventSource);
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    if (String(input) === STATUS_URL) return new Response(JSON.stringify(first), { status: 200 });
    return new Response("not found", { status: 404 });
  });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const stream = async () => {
  await waitFor(() => expect(FakeEventSource.last?.url).toBe(STREAM_URL));
  return FakeEventSource.last!;
};

describe("parseStatus", () => {
  it("keeps only the allowlisted fields and valid values", () => {
    const s = parseStatus({
      phase: "rolling_out",
      short_sha: "abc1234",
      title: "feat: x\u0007\u001b",
      services: { simulator: "ready", "kpi-service": "exploded", postgres: "ready" },
      duration_s: 12.7,
      pod: "wallboard-api-7d9f",
      history: [{ phase: "live", short_sha: "NOTHEX!" }, { phase: "bogus" }],
    });
    expect(s).not.toBeNull();
    expect(Object.keys(s!).sort()).toEqual(["duration_s", "history", "phase", "services", "short_sha", "started_at", "title", "updated_at"]);
    expect(s!.title).toBe("feat: x");
    expect(s!.services).toEqual({ simulator: "ready" });
    expect(s!.duration_s).toBe(12);
    expect(s!.history).toHaveLength(1);
    expect(s!.history[0]!.short_sha).toBe("");
    expect(parseStatus({ phase: "deploying" })).toBeNull();
    expect(parseStatus("x")).toBeNull();
  });

  it("formats the clock", () => {
    expect(clock(0)).toBe("00:00");
    expect(clock(83)).toBe("01:23");
    expect(clock(3725)).toBe("1:02:05");
  });
});

describe("stageStates", () => {
  it("maps every phase onto the seven stages", () => {
    expect(STAGES.map((s) => s.label)).toEqual(["Commit", "CI", "Cosign Sign", "GHCR", "Argo CD", "Rollout", "Live"]);
    expect(stageStates({ phase: "idle", services: {} })).toEqual(Array(7).fill("waiting"));
    expect(stageStates({ phase: "building", services: {} }).slice(0, 3)).toEqual(["done", "active", "waiting"]);
    expect(stageStates({ phase: "syncing", services: {} })).toEqual(["done", "done", "done", "done", "active", "waiting", "waiting"]);
    expect(stageStates({ phase: "live", services: {} })).toEqual(Array(7).fill("done"));
  });

  it("puts a failure on the stage that was running", () => {
    expect(stageStates({ phase: "failed", services: {} }, "signing")[2]).toBe("failed");
    expect(stageStates({ phase: "failed", services: { "crm-service": "failed" } })[5]).toBe("failed");
    expect(stageStates({ phase: "failed", services: {} })[1]).toBe("failed");
  });
});

describe("/deploy", () => {
  it("follows the stream: stages, pills, timer, history and an announcement", async () => {
    render(<Page />);
    const es = await stream();
    expect(screen.getByText("Idle")).toBeTruthy();
    expect(screen.getByTestId("dp-announce").textContent).toBe("No rollout in progress.");

    act(() =>
      es.emit(
        status({
          phase: "rolling_out",
          short_sha: "abc1234",
          title: "feat: live board",
          services: { simulator: "ready", "event-gateway": "updating", "kpi-service": "pending", "wallboard-api": "pending", "crm-service": "failed" },
          duration_s: 75,
          history: [
            status({ phase: "live", short_sha: "0ff1ce0", title: "fix: older", duration_s: 190, updated_at: "2026-12-22T10:00:00Z" }),
            status({ phase: "failed", short_sha: "badc0de", title: "feat: broken", duration_s: 61 }),
          ],
        }),
      ),
    );

    expect(screen.getByTestId("dp-announce").textContent).toBe("Rollout abc1234: Rolling out.");
    expect(screen.getByText("feat: live board")).toBeTruthy();
    expect(screen.getByRole("timer").textContent).toBe("01:15");

    const rollout = screen.getByRole("button", { name: "Rollout: in progress" });
    expect(rollout.getAttribute("aria-current")).toBe("step");
    expect(screen.getByRole("button", { name: "Argo CD: done" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Live: waiting" })).toBeTruthy();

    const pill = (name: string) => screen.getByText(name).closest("li")!;
    expect(pill("simulator").dataset["state"]).toBe("ready");
    expect(pill("event-gateway").dataset["state"]).toBe("updating");
    expect(pill("crm-service").dataset["state"]).toBe("failed");

    const table = screen.getByRole("table");
    const rows = within(table).getAllByRole("row");
    expect(rows).toHaveLength(3);
    expect(within(rows[1]!).getByText("0ff1ce0")).toBeTruthy();
    expect(within(rows[1]!).getByText("03:10")).toBeTruthy();
    expect(within(rows[2]!).getByText("Failed")).toBeTruthy();

    act(() => es.emit(status({ phase: "live", short_sha: "abc1234", duration_s: 99 })));
    expect(screen.getByTestId("dp-announce").textContent).toBe("Rollout abc1234 is live.");
    expect(screen.getByRole("button", { name: "Live: done" })).toBeTruthy();
    expect(screen.getByRole("timer").textContent).toBe("01:39");
  });

  it("moves between the stages with the keyboard and explains them", async () => {
    first = status({ phase: "signing", short_sha: "abc1234" });
    render(<Page />);
    await stream();
    const sign = await screen.findByRole("button", { name: "Cosign Sign: in progress" });
    expect(sign.tabIndex).toBe(0);
    sign.focus();
    fireEvent.keyDown(sign, { key: "ArrowRight" });
    const ghcr = screen.getByRole("button", { name: "GHCR: waiting" });
    expect(document.activeElement).toBe(ghcr);
    expect(ghcr.tabIndex).toBe(0);
    expect(sign.tabIndex).toBe(-1);
    expect(screen.getByText(/Only signed, verified images/)).toBeTruthy();
    fireEvent.keyDown(ghcr, { key: "End" });
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Live: waiting" }));
    fireEvent.keyDown(document.activeElement!, { key: "Home" });
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Commit: done" }));
  });

  it("marks a failure on the stage that was running", async () => {
    render(<Page />);
    const es = await stream();
    act(() => es.emit(status({ phase: "syncing", short_sha: "abc1234" })));
    act(() => es.emit(status({ phase: "failed", short_sha: "abc1234" })));
    expect(screen.getByRole("button", { name: "Argo CD: failed" })).toBeTruthy();
    expect(screen.getByTestId("dp-announce").textContent).toBe("Rollout abc1234 failed.");
  });

  it("ignores broken messages and shows a lost connection", async () => {
    render(<Page />);
    const es = await stream();
    act(() => {
      for (const fn of es.listeners["deploy"] ?? []) fn({ data: "{not json" } as MessageEvent<string>);
      es.emit({ phase: "hacked", log: "secret" });
    });
    expect(screen.getByText("Idle")).toBeTruthy();
    act(() => es.onerror?.());
    expect(es.closed).toBe(true);
    expect(screen.getByText(/Reconnecting/)).toBeTruthy();
  });

  it("uses no inline style attribute", async () => {
    first = status({ phase: "rolling_out", short_sha: "abc1234", services: { simulator: "updating" } });
    const { container } = render(<Page />);
    await stream();
    await screen.findByText("Rolling out");
    expect(container.querySelector("[style]")).toBeNull();
  });
});

describe("storefront toast", () => {
  it("appears while a rollout runs, links to /deploy and hides when idle", async () => {
    render(<DeployToast />);
    const es = await stream();
    expect(screen.queryByRole("status")).toBeNull();

    act(() => es.emit(status({ phase: "building", short_sha: "abc1234" })));
    const toast = screen.getByRole("status");
    expect(toast.textContent).toContain("Update rollt gerade aus (abc1234)");
    expect(within(toast).getByRole("link", { name: "Live ansehen →" }).getAttribute("href")).toBe("/deploy");
    expect(toast.dataset["open"]).toBe("true");
    expect(toast.getAttribute("style")).toBeNull();

    vi.useFakeTimers();
    act(() => es.emit(status({ phase: "idle" })));
    expect(screen.getByRole("status").dataset["open"]).toBe("false");
    act(() => {
      vi.advanceTimersByTime(FADE_MS + 1);
    });
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("shows a check briefly once the rollout is live", async () => {
    render(<DeployToast />);
    const es = await stream();
    act(() => es.emit(status({ phase: "rolling_out", short_sha: "abc1234" })));
    vi.useFakeTimers();
    act(() => es.emit(status({ phase: "live", short_sha: "abc1234" })));
    const toast = screen.getByRole("status");
    expect(toast.dataset["kind"]).toBe("live");
    expect(toast.textContent).toContain("✓");
    expect(toast.textContent).toContain("Update ist live (abc1234)");
    act(() => {
      vi.advanceTimersByTime(LIVE_MS + FADE_MS + 1);
    });
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("stays away for visitors who only see a finished or failed rollout", async () => {
    first = status({ phase: "live", short_sha: "abc1234" });
    render(<DeployToast />);
    const es = await stream();
    expect(screen.queryByRole("status")).toBeNull();
    act(() => es.emit(status({ phase: "failed", short_sha: "abc1234" })));
    expect(screen.queryByRole("status")).toBeNull();
  });

  it("can be dismissed", async () => {
    first = status({ phase: "signing", short_sha: "abc1234" });
    render(<DeployToast />);
    const es = await stream();
    const close = await screen.findByRole("button", { name: "Hinweis schliessen" });
    vi.useFakeTimers();
    fireEvent.click(close);
    act(() => {
      vi.advanceTimersByTime(FADE_MS + 1);
    });
    expect(screen.queryByRole("status")).toBeNull();
    act(() => es.emit(status({ phase: "syncing", short_sha: "abc1234" })));
    expect(screen.queryByRole("status")).toBeNull();
  });
});
