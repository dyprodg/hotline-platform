import { describe, expect, it, vi } from "vitest";

import { EDGES } from "../src/api/crm.ts";
import { FlowEngine, MAX_PARTICLES } from "../src/flow/engine.ts";
import {
  ambientSpawns,
  controlPoint,
  deriveStep,
  describeStep,
  FLOW_EDGES,
  MAX_ROWS,
  MAX_SPAWN_PER_STEP,
  NODES,
  pointAt,
  pushRow,
  spawnFromEvent,
  stageCounts,
  summarize,
} from "../src/flow/model.ts";
import { parseSnapshot } from "../src/wallboard/snapshot.ts";
import { snapshotJson } from "./fixture.ts";

describe("topology", () => {
  it("draws every frozen edge of the contract, between known nodes", () => {
    expect(FLOW_EDGES.map((e) => e.id)).toEqual([...EDGES]);
    const ids = new Set(NODES.map((n) => n.id));
    for (const e of FLOW_EDGES) {
      expect(ids.has(e.from)).toBe(true);
      expect(ids.has(e.to)).toBe(true);
    }
  });

  it("curves start and end at the nodes", () => {
    const a = { x: 0, y: 0 };
    const b = { x: 100, y: 0 };
    const c = controlPoint(a, b, 0.1);
    expect(c).toEqual({ x: 50, y: 10 });
    expect(pointAt(a, c, b, 0)).toEqual(a);
    expect(pointAt(a, c, b, 1)).toEqual(b);
    expect(pointAt(a, c, b, 0.5)).toEqual({ x: 50, y: 5 });
  });
});

describe("deriveStep", () => {
  const counts = (offered: number, answered: number, abandoned: number) => ({ offered, answered, abandoned });

  it("turns the difference of two snapshots into particles per edge", () => {
    const step = deriveStep(counts(10, 8, 1), counts(13, 10, 2));
    expect(step.delta).toEqual(counts(3, 2, 1));
    expect(step.scale).toBe(1);
    const by = (edge: string) => step.spawns.filter((s) => s.edge === edge);
    expect(by("caller->ivr")).toHaveLength(3);
    expect(by("ivr->queue")).toHaveLength(3);
    expect(by("queue->agent")).toHaveLength(2);
    expect(by("agent->crm")).toHaveLength(2);
    expect(by("queue->abandon")).toEqual([{ edge: "queue->abandon", anomaly: true }]);
    expect(step.spawns.filter((s) => s.anomaly)).toHaveLength(1);
  });

  it("draws nothing on the first snapshot or a new day", () => {
    expect(deriveStep(null, counts(500, 400, 20)).spawns).toEqual([]);
    expect(deriveStep(counts(500, 400, 20), counts(3, 2, 0)).spawns).toEqual([]);
  });

  it("thins out a huge step so one particle stands for several contacts", () => {
    const step = deriveStep(counts(0, 0, 0), counts(1000, 900, 50));
    expect(step.scale).toBeGreaterThan(1);
    expect(step.spawns.length).toBeLessThanOrEqual(MAX_SPAWN_PER_STEP + 5);
  });

  it("describes a step in words", () => {
    expect(describeStep(counts(3, 2, 1))).toBe("+3 offered, +2 answered, +1 abandoned");
    expect(describeStep(counts(0, 0, 0))).toBe("");
  });
});

describe("ambient river", () => {
  it("paces the running quarter hour at 60 times real speed, carrying fractions", () => {
    const carry: Record<string, number> = {};
    // 90 offered in a quarter hour = 6 per second at 60x.
    const second = ambientSpawns({ offered: 90, answered: 45, abandoned: 0 }, carry, 1);
    expect(second.filter((s) => s.edge === "caller->ivr")).toHaveLength(6);
    expect(second.filter((s) => s.edge === "queue->agent")).toHaveLength(3);
    const tiny = { offered: 5, answered: 0, abandoned: 0 }; // 1/3 per second
    const out = [0, 1, 2].flatMap(() => ambientSpawns(tiny, carry, 1));
    expect(out.filter((s) => s.edge === "caller->ivr")).toHaveLength(1);
  });
});

describe("CRM events and the event table", () => {
  it("maps an event onto its edge, anomalies in red", () => {
    const event = { seq: 3, ts: "", kind: "case.escalated", actor: "ai-voice-l1", edge: "crm->l2", severity: "anomaly" } as const;
    expect(spawnFromEvent(event)).toEqual({ edge: "crm->l2", anomaly: true });
  });

  it("keeps the newest twenty rows", () => {
    let rows: ReturnType<typeof pushRow> = [];
    for (let i = 0; i < 30; i++) rows = pushRow(rows, { id: i, at: "", source: "stream", what: "", edge: "", anomaly: false });
    expect(rows).toHaveLength(MAX_ROWS);
    expect(rows[0]?.id).toBe(29);
  });

  it("counts stages from the snapshot and from CRM edges", () => {
    const s = stageCounts(parseSnapshot(snapshotJson()), { "crm->l2": 2, "mcp->crm": 1, "ai_l1->mcp": 1 });
    expect(s).toMatchObject({ caller: 1200, queue: 3, abandon: 10, agent: 12, l2: 2, mcp: 2, crm: 1, ai_l1: 1 });
  });

  it("summarises in one sentence", () => {
    expect(summarize(null, 0)).toContain("No figures yet");
    expect(summarize(parseSnapshot(snapshotJson()), 4)).toContain("1200 contacts offered");
  });
});

/** A 2D context that only counts what is drawn. */
function fakeContext() {
  const calls = { arc: 0, fill: 0 };
  const ctx = new Proxy(
    {},
    {
      get: (_, key) => {
        if (key === "arc") return () => calls.arc++;
        if (key === "fill") return () => calls.fill++;
        return () => {};
      },
      set: () => true,
    },
  );
  return { ctx, calls };
}

describe("FlowEngine", () => {
  const make = () => {
    const { ctx, calls } = fakeContext();
    // Also the off-screen background canvas: jsdom has no 2D context.
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue(ctx as unknown as CanvasRenderingContext2D);
    const canvas = document.createElement("canvas");
    Object.defineProperty(canvas, "clientWidth", { value: 1000 });
    return { engine: new FlowEngine(canvas, () => 0), calls, canvas };
  };

  it("never holds more than the particle cap", () => {
    const { engine } = make();
    const many = Array.from({ length: 2000 }, () => ({ edge: "caller->ivr" as const, anomaly: false }));
    engine.add(many, 0, 0);
    engine.step(1, 1);
    expect(engine.particles).toBe(MAX_PARTICLES);
  });

  it("removes particles at the end of their edge", () => {
    const { engine } = make();
    engine.add([{ edge: "caller->ivr", anomaly: false }], 0, 0);
    engine.step(1, 1);
    expect(engine.particles).toBe(1);
    engine.step(2, 50);
    for (let t = 0; t < 100; t++) engine.step(3 + t, 50);
    expect(engine.particles).toBe(0);
  });

  it("draws a still frame for reduced motion, in two paths", () => {
    const { engine, calls, canvas } = make();
    canvas.width = 1000;
    canvas.height = 560;
    engine.still([
      { edge: "caller->ivr", anomaly: false },
      { edge: "queue->abandon", anomaly: true },
    ]);
    expect(engine.particles).toBe(2);
    expect(calls.arc).toBe(2);
    expect(calls.fill).toBeGreaterThanOrEqual(2);
  });

  it("finds the node under a click", () => {
    const { engine } = make();
    engine.resize();
    expect(engine.hit(60, 260)).toBe("caller");
    expect(engine.hit(500, 20)).toBeNull();
  });
});
