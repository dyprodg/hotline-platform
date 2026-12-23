import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { TwinPoint, TwinRun } from "../api/flex.ts";
import { linePath, minuteClock, Page } from "./index.tsx";

const curve = (base: number, n: number): TwinPoint[] =>
  Array.from({ length: n }, (_, i) => ({ t: "2026-12-23T08:43:00Z", min: i + 1, sl_pct: base + i / 2, abandon_pct: 5, waiting: 3 }));

function run(rewind: number): TwinRun {
  const kpi = (sl: number, chfv: number, abandoned: number) => ({
    arrivals: 120,
    offered: 130,
    answered: 110,
    abandoned,
    sl_pct: sl,
    abandon_pct: 12,
    aht_sec: 290,
    penalty_chf: chfv,
    accruals: [],
  });
  return {
    scenario: "fiber_cut_zh",
    start: "2026-12-23T08:00:00Z",
    incident_min: 42,
    rewind_min: rewind,
    synthetic: true,
    result: {
      seed: 20261222,
      checkpoint: { at: "2026-12-23T08:42:00Z", fingerprint: "a1b2c3d4e5f6a1b2c3d4e5f6", seq: 812 },
      horizon_min: 45,
      baseline: { label: "Baseline", curve: curve(40, 45), kpi: kpi(41.2, 4380, 30) },
      what_if: { label: "What-if: add_agents", curve: curve(70, 45), kpi: kpi(77.2, 1880, 9) },
      delta: { sl_pp: 36, abandon_pp: -14.3, aht_sec: 14, abandoned_calls: -21, penalty_saved_chf: 2500 },
    },
  };
}

let bodies: Record<string, unknown>[] = [];

beforeEach(() => {
  bodies = [];
  history.replaceState(null, "", "/twin?strategy=overflow");
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    if (String(input).endsWith("/twin/run") && init?.method === "POST") {
      const body = JSON.parse(String(init.body)) as Record<string, unknown>;
      bodies.push(body);
      return new Response(JSON.stringify(run(body.rewind_min as number)), { status: 200 });
    }
    return new Response("{}", { status: 404 });
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  history.replaceState(null, "", "/");
});

describe("/twin", () => {
  it("draws curves into the chart frame", () => {
    expect(minuteClock(42)).toBe("09:42");
    expect(minuteClock(75)).toBe("10:15");
    const d = linePath(
      [
        { t: "", min: 0, sl_pct: 100, abandon_pct: 0, waiting: 0 },
        { t: "", min: 45, sl_pct: 0, abandon_pct: 0, waiting: 0 },
      ],
      45,
    );
    expect(d).toBe("M12.0 12.0 L388.0 158.0");
  });

  it("rewinds, forks with the chosen strategy and shows CHF saved", async () => {
    const { container } = render(<Page />);
    expect(screen.getByTestId("tw-at").textContent).toBe("09:42");
    expect((screen.getByRole("radio", { name: /Emergency overflow/ }) as HTMLInputElement).checked).toBe(true);
    fireEvent.input(screen.getByTestId("tw-rewind"), { target: { value: "30" } });
    expect(screen.getByTestId("tw-at").textContent).toBe("09:30");
    fireEvent.click(screen.getByRole("radio", { name: /\+5 agents/ }));
    fireEvent.click(screen.getByRole("button", { name: "Fork and compare" }));
    await waitFor(() => expect(screen.getByTestId("tw-saved").textContent).toBe("CHF 2'500"));
    expect(bodies[0]).toEqual({ strategy: "add_agents", rewind_min: 30, horizon_min: 45, agents: 5 });
    expect(screen.getByTestId("tw-proof").textContent).toContain("a1b2c3d4e5f6a1b2c3d4e5f6");
    expect(screen.getByTestId("tw-line-base").getAttribute("d")).toMatch(/^M/);
    expect(screen.getByTestId("tw-line-fork").getAttribute("d")).toMatch(/^M/);
    expect(screen.getByTestId("tw-delta").textContent).toContain("+36.0 pp");
    expect(container.querySelector("[style]")).toBeNull();
  });
});
