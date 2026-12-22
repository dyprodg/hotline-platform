// The traffic flow as data: the topology, what one snapshot step or CRM
// event adds to it, and a summary in words. No drawing here, so all of it is
// unit-tested (test/flow.test.ts).
import type { CRMEvent, EdgeID } from "../api/crm.ts";
import type { Snapshot } from "../wallboard/snapshot.ts";

export type NodeID = "caller" | "ivr" | "queue" | "abandon" | "agent" | "ai_l1" | "mcp" | "crm" | "l2" | "audit";

export interface FlowNode {
  id: NodeID;
  label: string;
  /** Short mono label on the canvas. */
  hud: string;
  /** Position in the 1000 × 560 virtual canvas. */
  x: number;
  y: number;
  /** Label under the node (count above), where lines would cross it. */
  below?: boolean;
}

export const WIDTH = 1000;
export const HEIGHT = 560;

export const NODES: readonly FlowNode[] = [
  { id: "caller", label: "Callers", hud: "CALLERS", x: 60, y: 260 },
  { id: "ivr", label: "Voice menu (IVR)", hud: "IVR", x: 190, y: 260 },
  { id: "queue", label: "Queues", hud: "QUEUES", x: 330, y: 260 },
  { id: "abandon", label: "Abandoned", hud: "ABANDONED", x: 330, y: 470, below: true },
  { id: "agent", label: "Level-1 agents", hud: "L1 AGENTS", x: 490, y: 140 },
  { id: "ai_l1", label: "Voice AI level 1", hud: "AI VOICE L1", x: 490, y: 380, below: true },
  { id: "mcp", label: "MCP tools", hud: "MCP", x: 640, y: 380 },
  { id: "crm", label: "CRM and devices (CPE)", hud: "CRM · CPE", x: 760, y: 260 },
  { id: "l2", label: "Second-level queue", hud: "2ND LEVEL", x: 860, y: 450, below: true },
  { id: "audit", label: "Audit and resolved", hud: "AUDIT · RESOLVED", x: 940, y: 260 },
];

export interface FlowEdge {
  id: EdgeID;
  from: NodeID;
  to: NodeID;
  /** Bend of the curve, as a share of its length; positive bends left. */
  bend: number;
}

/** The frozen edges of internal/telco/api, drawn as curves. */
export const FLOW_EDGES: readonly FlowEdge[] = [
  { id: "caller->ivr", from: "caller", to: "ivr", bend: 0 },
  { id: "ivr->queue", from: "ivr", to: "queue", bend: 0 },
  { id: "queue->agent", from: "queue", to: "agent", bend: 0.12 },
  { id: "queue->abandon", from: "queue", to: "abandon", bend: 0 },
  { id: "agent->crm", from: "agent", to: "crm", bend: 0.12 },
  { id: "ai_l1->mcp", from: "ai_l1", to: "mcp", bend: 0 },
  { id: "mcp->crm", from: "mcp", to: "crm", bend: 0.1 },
  { id: "crm->l2", from: "crm", to: "l2", bend: 0.12 },
  { id: "l2->crm", from: "l2", to: "crm", bend: 0.12 },
  { id: "crm->audit", from: "crm", to: "audit", bend: 0 },
];

/** Drawn but carries no particles: contacts the AI takes from the queue. */
export const STATIC_LINKS: readonly [NodeID, NodeID][] = [["queue", "ai_l1"]];

export const nodeById = (id: NodeID): FlowNode => NODES.find((n) => n.id === id) as FlowNode;

export interface Point {
  x: number;
  y: number;
}

/** Control point of the quadratic curve of an edge. */
export function controlPoint(a: Point, b: Point, bend: number): Point {
  const mx = (a.x + b.x) / 2;
  const my = (a.y + b.y) / 2;
  // Normal of the chord, scaled by its length.
  return { x: mx - (b.y - a.y) * bend, y: my + (b.x - a.x) * bend };
}

/** A point on the curve at t in [0, 1]. */
export function pointAt(a: Point, c: Point, b: Point, t: number): Point {
  const u = 1 - t;
  return { x: u * u * a.x + 2 * u * t * c.x + t * t * b.x, y: u * u * a.y + 2 * u * t * c.y + t * t * b.y };
}

export interface Spawn {
  edge: EdgeID;
  anomaly: boolean;
}

export interface Counts {
  offered: number;
  answered: number;
  abandoned: number;
}

export const countsOf = (s: Snapshot): Counts => ({
  offered: s.today.offered,
  answered: s.today.answered,
  abandoned: s.today.abandoned,
});

/** Above this many contacts in one step a particle stands for several. */
export const MAX_SPAWN_PER_STEP = 120;

export interface Step {
  delta: Counts;
  spawns: Spawn[];
  /** Contacts per particle in this step. */
  scale: number;
}

/**
 * What happened between two snapshots, as particles. A new day (counters
 * going down) starts from zero rather than drawing negative traffic.
 */
export function deriveStep(prev: Counts | null, next: Counts): Step {
  const d = (key: keyof Counts) => (prev ? Math.max(0, next[key] - prev[key]) : 0);
  const reset = prev !== null && next.offered < prev.offered;
  const delta = reset ? { offered: 0, answered: 0, abandoned: 0 } : { offered: d("offered"), answered: d("answered"), abandoned: d("abandoned") };
  const total = 2 * delta.offered + 2 * delta.answered + delta.abandoned;
  const scale = Math.max(1, Math.ceil(total / MAX_SPAWN_PER_STEP));
  const spawns: Spawn[] = [];
  const add = (edge: EdgeID, n: number, anomaly = false) => {
    for (let i = 0; i < Math.round(n / scale); i++) spawns.push({ edge, anomaly });
  };
  add("caller->ivr", delta.offered);
  add("ivr->queue", delta.offered);
  add("queue->agent", delta.answered);
  add("agent->crm", delta.answered);
  add("queue->abandon", delta.abandoned, true);
  return { delta, spawns, scale };
}

/** A CRM event becomes one particle on its edge. */
export function spawnFromEvent(event: CRMEvent): Spawn {
  return { edge: event.edge, anomaly: event.severity === "anomaly" };
}

/**
 * Particles for one second of the running quarter hour, at 60 times real
 * speed: the river keeps moving while no step arrives (quiet stream, or a
 * test clock that stands still). Fractions carry over through `carry`.
 */
export function ambientSpawns(interval: Counts, carry: Record<string, number>, dtSec: number): Spawn[] {
  const perSec = (n: number) => (n / 900) * 60 * dtSec; // quarter hour → 15 s
  const out: Spawn[] = [];
  const emit = (edge: EdgeID, rate: number, anomaly = false) => {
    const total = (carry[edge] ?? 0) + rate;
    const whole = Math.floor(total);
    carry[edge] = total - whole;
    for (let i = 0; i < whole; i++) out.push({ edge, anomaly });
  };
  emit("caller->ivr", perSec(interval.offered));
  emit("ivr->queue", perSec(interval.offered));
  emit("queue->agent", perSec(interval.answered));
  emit("agent->crm", perSec(interval.answered));
  emit("queue->abandon", perSec(interval.abandoned), true);
  return out;
}

export interface FlowEventRow {
  id: number;
  at: string;
  source: "stream" | "crm";
  what: string;
  edge: string;
  anomaly: boolean;
}

export const MAX_ROWS = 20;

/** Keeps the newest rows first, at most MAX_ROWS. */
export const pushRow = (rows: FlowEventRow[], row: FlowEventRow): FlowEventRow[] => [row, ...rows].slice(0, MAX_ROWS);

export function describeStep(delta: Counts): string {
  const parts = [];
  if (delta.offered) parts.push(`+${delta.offered} offered`);
  if (delta.answered) parts.push(`+${delta.answered} answered`);
  if (delta.abandoned) parts.push(`+${delta.abandoned} abandoned`);
  return parts.join(", ");
}

export type StageCounts = Record<NodeID, number>;

export const emptyStages = (): StageCounts => ({
  caller: 0,
  ivr: 0,
  queue: 0,
  abandon: 0,
  agent: 0,
  ai_l1: 0,
  mcp: 0,
  crm: 0,
  l2: 0,
  audit: 0,
});

/** Live counts per stage: core figures from the snapshot, CRM ones from events seen. */
export function stageCounts(snapshot: Snapshot | null, crmEdges: Partial<Record<EdgeID, number>>): StageCounts {
  const s = emptyStages();
  if (snapshot) {
    s.caller = snapshot.today.offered;
    s.ivr = snapshot.today.offered;
    s.queue = snapshot.queues.reduce((n, q) => n + q.waiting, 0);
    s.abandon = snapshot.today.abandoned;
    s.agent = snapshot.agents.interacting;
  }
  const e = (id: EdgeID) => crmEdges[id] ?? 0;
  s.ai_l1 += e("ai_l1->mcp");
  s.mcp += e("ai_l1->mcp") + e("mcp->crm");
  s.crm += e("agent->crm") + e("mcp->crm") + e("l2->crm");
  s.l2 += e("crm->l2");
  s.audit += e("crm->audit");
  return s;
}

export const STAGE_NOTES: Record<NodeID, string> = {
  caller: "Contacts offered today",
  ivr: "Contacts through the voice menu today",
  queue: "Contacts waiting right now",
  abandon: "Contacts abandoned today",
  agent: "Agents with a customer right now",
  ai_l1: "Voice AI tool calls seen on this page",
  mcp: "MCP calls seen on this page",
  crm: "CRM writes seen on this page",
  l2: "Escalations to the second level seen on this page",
  audit: "Audit entries seen on this page",
};

/** The summary the canvas carries as its accessible name. */
export function summarize(snapshot: Snapshot | null, crmEvents: number): string {
  if (!snapshot) return "Traffic flow from callers to the CRM. No figures yet.";
  const waiting = snapshot.queues.reduce((n, q) => n + q.waiting, 0);
  return (
    `Traffic flow from callers to the CRM. Today ${snapshot.today.offered} contacts offered, ` +
    `${snapshot.today.answered} answered, ${snapshot.today.abandoned} abandoned; ${waiting} waiting now. ` +
    `${crmEvents} CRM events on this page.`
  );
}
