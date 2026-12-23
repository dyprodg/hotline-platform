import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { chf, type ChaosState, type WarRoomSnapshot } from "../api/flex.ts";
import { Page, slTone } from "./index.tsx";
import { arcPath, weight } from "./map.tsx";

const STEPS = [
  "Fiber cut in Zürich-Altstetten",
  "Call wave on Fiber DE",
  "Outage announcement with ETA",
  "Ticketing answers 503",
  "Zürich site loses its uplink",
  "B2B credits accrue",
  "Rewind and decide differently",
];

function chaos(step: number): ChaosState {
  return {
    scenario_id: "fiber_cut_zh",
    title: "Glasfaserschnitt Zürich-Altstetten",
    step,
    total: 7,
    active: step > 0,
    started_at: "2026-12-23T08:42:00Z",
    steps: STEPS.map((title, i) => ({ n: i + 1, title, narrate: `narrate ${i + 1}`, focus: "/warroom", action: "a", done: i < step })),
    ...(step >= 7 ? { twin_link: "/twin?rewind=42&strategy=add_agents" } : {}),
  };
}

function snapshot(step: number): WarRoomSnapshot {
  const down = step >= 5;
  return {
    at: "2026-12-23T09:10:00Z",
    synthetic: true,
    sl_pct: 64.2,
    sl_target_pct: 80,
    abandon_pct: 11.5,
    waiting: 14,
    mood: -0.4,
    penalty_risk_chf: 4380,
    penalty_risk_text: "CHF 4'380",
    contracts: [
      {
        contract_id: "SLA-ENT-001",
        customer: "Alpenbank Synthetic AG",
        tier: "Enterprise 24x7",
        vq: "VQ_BUSINESS_VIP",
        measured: { sl_pct: 70, abandon_pct: 4, contacts: 20 },
        breaches: ["SL 70.0 % < 90 %"],
        credit_pct: 5,
        credit_rappen: 120000,
        credit_chf: 1200,
        capped: false,
      },
    ],
    ticks: [
      { at: "2026-12-23T09:05:00Z", contract_id: "SLA-ENT-001", customer: "Alpenbank Synthetic AG", delta_chf: 1200, total_chf: 1200 },
    ],
    briefing: {
      sentences: [
        "SL 64 % against target 80 % (below target); main cause: fiber cut Zürich-Altstetten since 09:42 (step 1/7).",
        "1 B2B contract(s) breaching.",
        "Recommendation: move +5 agents onto VQ_FIBER_TECH_DE; run the twin fork to quantify the effect.",
      ],
      root_cause: "fiber_cut_zh",
      recommendation: { strategy: "add_agents", vq: "VQ_FIBER_TECH_DE", text: "move +5 agents" },
    },
    sites: [
      {
        id: "site_zh",
        name: "Zürich-Oerlikon",
        canton: "ZH",
        languages: ["de"],
        up: !down,
        agents: 8,
        on_queue: down ? 0 : 6,
        active: 3,
        waiting: 9,
        spill_in: 0,
        spill_out: down ? 5 : 0,
        status: down ? "down" : "strained",
        status_label: down ? "out of service" : "strained",
      },
      {
        id: "site_be",
        name: "Bern / Biel-Bienne",
        canton: "BE",
        languages: ["de", "fr"],
        up: true,
        agents: 4,
        on_queue: 4,
        active: 4,
        waiting: 1,
        spill_in: 7,
        spill_out: 0,
        status: "ok",
        status_label: "in service",
      },
      {
        id: "site_ge",
        name: "Genève",
        canton: "GE",
        languages: ["fr"],
        up: true,
        agents: 3,
        on_queue: 3,
        active: 2,
        waiting: 0,
        spill_in: 0,
        spill_out: 2,
        status: "ok",
        status_label: "in service",
      },
      {
        id: "site_ti",
        name: "Lugano",
        canton: "TI",
        languages: ["it"],
        up: true,
        agents: 3,
        on_queue: 3,
        active: 1,
        waiting: 0,
        spill_in: 0,
        spill_out: 0,
        status: "ok",
        status_label: "in service",
      },
    ],
    spillover: [
      { from: "RM", to: "ZH", lang: "rm", kind: "language", label: "RM→DE", count: 3, active: 1 },
      { from: "GE", to: "BE", lang: "fr", kind: "site", label: "FR GE→BE", count: 2, active: 1 },
      ...(down ? [{ from: "ZH", to: "BE", lang: "de", kind: "failover" as const, label: "DE ZH→BE", count: 5, active: 4 }] : []),
    ],
    chaos: chaos(step),
  };
}

let step = 0;
let posts: unknown[] = [];

beforeEach(() => {
  step = 0;
  posts = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    if (url.endsWith("/warroom/snapshot")) return new Response(JSON.stringify(snapshot(step)), { status: 200 });
    if (init?.method === "POST" && url.endsWith("/chaos/scenario")) {
      const body = JSON.parse(String(init.body)) as { action: string; scenario: string };
      posts.push(body);
      step = body.action === "reset" ? 0 : body.action === "trigger" ? 1 : Math.min(7, step + 1);
      return new Response(JSON.stringify({ chaos: chaos(step) }), { status: 200 });
    }
    return new Response(JSON.stringify({ error: "not found", code: "not_found" }), { status: 404 });
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("/warroom", () => {
  it("formats CHF the Swiss way and grades the service level", () => {
    expect(chf(4380)).toBe("CHF 4'380");
    expect(chf(1234567)).toBe("CHF 1'234'567");
    expect(slTone(82, 80)).toBe("good");
    expect(slTone(72, 80)).toBe("warn");
    expect(slTone(50, 80)).toBe("bad");
    expect(weight(1)).toBe(1);
    expect(weight(12)).toBe(4);
    expect(arcPath([0, 0], [100, 0])).toBe("M0 0 Q50 22 100 0");
  });

  it("shows the ticker, briefing, map arcs and walks the 7-step chaos director", async () => {
    render(<Page />);
    expect(await screen.findByTestId("wr-ticker")).toHaveProperty("textContent", "CHF 4'380");
    expect(within(screen.getByTestId("wr-briefing")).getAllByRole("listitem")).toHaveLength(3);
    expect(screen.getAllByTestId("wr-arc")).toHaveLength(2);
    expect(screen.getByTestId("wr-site-ZH").getAttribute("class")).toContain("wr-site-strained");

    const director = screen.getByTestId("wr-chaos");
    expect(within(director).getByText(/Glasfaserschnitt Zürich-Altstetten/)).toBeTruthy();
    fireEvent.click(within(director).getByRole("button", { name: "Trigger" }));
    await waitFor(() => expect(screen.getByTestId("wr-narrate").textContent).toBe("narrate 1"));
    for (let n = 2; n <= 7; n++) {
      fireEvent.click(within(screen.getByTestId("wr-chaos")).getByRole("button", { name: "Next step" }));
      await waitFor(() => expect(screen.getByTestId("wr-narrate").textContent).toBe(`narrate ${n}`));
    }
    expect(within(screen.getByTestId("wr-chaos")).getByRole("button", { name: "Next step" })).toHaveProperty("disabled", true);
    expect(screen.getByRole("link", { name: /time machine/ }).getAttribute("href")).toContain("/twin?rewind=42");
    // Zürich is down now: grey site, dashed failover arc.
    await waitFor(() => expect(screen.getByTestId("wr-site-ZH").getAttribute("class")).toContain("wr-site-down"));
    expect(document.querySelector(".wr-arc-failover")).not.toBeNull();
    expect(posts[0]).toEqual({ action: "trigger", scenario: "fiber_cut_zh" });

    fireEvent.click(within(screen.getByTestId("wr-chaos")).getByRole("button", { name: "Reset" }));
    await waitFor(() => expect(screen.queryByTestId("wr-narrate")).toBeNull());
  });

  it("has no style attribute anywhere", async () => {
    const { container } = render(<Page />);
    await screen.findByTestId("wr-ticker");
    fireEvent.click(screen.getByRole("button", { name: "Kiosk mode" }));
    expect(container.querySelector("[style]")).toBeNull();
    expect(screen.getByTestId("warroom").getAttribute("class")).toContain("wr-kiosk");
  });
});
