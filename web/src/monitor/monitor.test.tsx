import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { Agent, DeltaBatch } from "../api/ops.ts";
import type { OpsSnapshot } from "../api/v4.ts";
import { Page } from "./index.tsx";
import { EMPTY, fromSnapshot, reduce, siteOf } from "./state.ts";

const agent = (id: string, name: string): Agent => ({
  id,
  name,
  team_id: "team_zh_fiber",
  kind: "human",
  presence: "ON_QUEUE",
  routing: "IDLE",
  since: "2026-12-22T09:00:00Z",
  queues: ["VQ_FIBER_TECH_DE"],
  skills: { fiber: 5 },
  capacity: { voice: 1 },
  interactions: [],
  last_acd_end: "2026-12-22T08:59:00Z",
});

const SNAP: OpsSnapshot = {
  seq: 10,
  server_time: "2026-12-22T09:00:00Z",
  sim_time: "2026-12-22T09:00:00Z",
  agents: [agent("a-zh-01", "Lena Meier"), agent("a-ge-01", "Chloé Favre")],
  interactions: [],
  queues: [{ vq: "VQ_FIBER_TECH_DE", waiting: 0, longest_wait_ms: 0, sl_pct: 80, heat: 0, active_agents: 2, idle_agents: 2 }],
  sites: [
    { id: "site_zh", name: "Zürich-Oerlikon", canton: "ZH", languages: ["de"], trunk: "sbc-zh-01", area_code: "44", up: true },
    { id: "site_ge", name: "Genève", canton: "GE", languages: ["fr"], trunk: "sbc-ge-01", area_code: "22", up: true },
  ],
  queue_kpis: [{ vq: "VQ_FIBER_TECH_DE", offered: 12, answered: 10, abandoned: 2, abandon_rate_pct: 16.7, sl_pct: 75, avg_talk_sec: 240 }],
};

const batch = (seq: number, ev: DeltaBatch["ev"]): DeltaBatch => ({ seq, t: "2026-12-22T09:00:01Z", ev });

describe("monitor reducer", () => {
  it("applies a snapshot, then deltas in sequence", () => {
    let s = fromSnapshot(EMPTY, SNAP);
    expect(Object.keys(s.agents)).toHaveLength(2);
    expect(s.sites).toHaveLength(2);
    s = reduce(s, batch(11, [{ k: "interaction.queued", id: "i-1", vq: "VQ_FIBER_TECH_DE", ch: "voice", lang: "rm" }]));
    expect(s.interactions["i-1"]?.state).toBe("queued");
    s = reduce(s, batch(12, [
      { k: "interaction.assigned", id: "i-1", agent: "a-zh-01", ring: 2 },
      { k: "agent.state_changed", id: "a-zh-01", presence: "ON_QUEUE", routing: "INTERACTING", since: "2026-12-22T09:00:05Z" },
    ]));
    expect(s.interactions["i-1"]?.agent_id).toBe("a-zh-01");
    expect(s.agents["a-zh-01"]?.routing).toBe("INTERACTING");
    expect(s.agents["a-zh-01"]?.interactions).toEqual(["i-1"]);
    s = reduce(s, batch(13, [{ k: "interaction.ended", id: "i-1", agent: "a-zh-01" }]));
    expect(s.interactions["i-1"]).toBeUndefined();
    expect(s.agents["a-zh-01"]?.interactions).toEqual([]);
    // Old batches are ignored.
    expect(reduce(s, batch(12, [{ k: "interaction.queued", id: "i-9" }]))).toBe(s);
  });

  it("tracks queue.stats, abandonment and site alerts", () => {
    let s = fromSnapshot(EMPTY, SNAP);
    s = reduce(s, batch(11, [{ k: "queue.stats", vq: "VQ_FIBER_TECH_DE", waiting: 7, longest_wait_ms: 93_000, sl_pct: 71.4, heat: 0.82 }]));
    expect(s.queues["VQ_FIBER_TECH_DE"]).toMatchObject({ waiting: 7, sl_pct: 71.4, heat: 0.82 });
    s = reduce(s, batch(12, [
      { k: "interaction.queued", id: "i-2", vq: "VQ_FIBER_TECH_DE" },
      { k: "interaction.abandoned", id: "i-2", vq: "VQ_FIBER_TECH_DE", waited_ms: 95_000 },
    ]));
    expect(s.interactions["i-2"]).toBeUndefined();
    expect(s.recent[0]).toMatchObject({ kind: "abandoned", text: "abandoned after 95 s" });
    s = reduce(s, batch(13, [{ k: "alert.fired", id: "site_outage_site_ge", why: "Genève out of service", data: { site: "site_ge" } }]));
    expect(s.sites.find((x) => x.id === "site_ge")?.up).toBe(false);
    expect(s.alerts["site_outage_site_ge"]?.active).toBe(true);
    expect(siteOf("a-ti-02")).toBe("site_ti");
    expect(siteOf("ai-nina")).toBe("ai");
  });
});

class FakeEventSource {
  static last: FakeEventSource | null = null;
  listeners: Record<string, ((ev: MessageEvent<string>) => void)[]> = {};
  url: string;
  constructor(url: string) {
    this.url = url;
    FakeEventSource.last = this;
  }
  addEventListener(type: string, fn: (ev: MessageEvent<string>) => void) {
    (this.listeners[type] ??= []).push(fn);
  }
  emit(type: string, data: unknown) {
    for (const fn of this.listeners[type] ?? []) fn({ data: JSON.stringify(data) } as MessageEvent<string>);
  }
  close() {}
}

let requests: { method: string; url: string; body?: unknown }[] = [];

beforeEach(() => {
  requests = [];
  vi.stubGlobal("EventSource", FakeEventSource);
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    requests.push({ method, url, body });
    if (url.endsWith("/acd/snapshot")) return new Response(JSON.stringify(SNAP), { status: 200 });
    if (url.includes("/acd/commands?dry_run=1")) {
      return new Response(
        JSON.stringify({
          id: "dryrun-000001",
          applied: ["a-zh-01"],
          audit_seq: 0,
          impact: { queues: [{ vq_id: "VQ_FIBER_TECH_DE", before_sl_pct: 82.5, after_sl_pct: 61.3, delta_sl_pct: -21.2, before_ewt_sec: 12, after_ewt_sec: 48 }] },
        }),
        { status: 200 },
      );
    }
    if (url.endsWith("/acd/commands")) return new Response(JSON.stringify({ id: "cmd-000001", applied: ["a-zh-01"], audit_seq: 1 }), { status: 200 });
    return new Response(JSON.stringify({ error: "not found", code: "not_found" }), { status: 404 });
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

describe("/monitor page", () => {
  it("shows named agents and previews an Erlang-C impact before applying", async () => {
    render(<Page />);
    FakeEventSource.last?.emit("snapshot", SNAP);
    const board = await screen.findByTestId("mon-board");
    await waitFor(() => expect(within(board).getByText("Lena Meier")).toBeTruthy());
    expect(within(board).getByText("Chloé Favre")).toBeTruthy();
    expect(FakeEventSource.last?.url).toBe("/api/v1/crm/ops/stream");

    fireEvent.click(within(board).getByLabelText("Select Lena Meier"));
    fireEvent.click(screen.getByRole("button", { name: "Preview impact" }));
    const dry = await screen.findByTestId("mon-dry");
    expect(within(dry).getByText("82.5%")).toBeTruthy();
    expect(within(dry).getByText("61.3%")).toBeTruthy();
    expect(requests.some((r) => r.url.includes("dry_run=1") && (r.body as { type: string }).type === "agent.set_presence")).toBe(true);
    expect(requests.some((r) => r.url.endsWith("/acd/commands"))).toBe(false);

    fireEvent.click(within(dry).getByText("Apply"));
    await waitFor(() => expect(requests.some((r) => r.url.endsWith("/acd/commands"))).toBe(true));
    expect(await screen.findByText(/Applied agent.set_presence to 1/)).toBeTruthy();
  });

  it("renders an accessible routing tree and a table view", async () => {
    render(<Page />);
    FakeEventSource.last?.emit("snapshot", SNAP);
    expect(await screen.findByRole("img", { name: /Routing tree: 1 queues, 2 sites, 2 agents/ })).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Show as table" }));
    expect(screen.getByRole("table", { name: "Queues" })).toBeTruthy();
  });
});
