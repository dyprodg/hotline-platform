// Pure helpers of Flow Studio: edges (mirrors flowengine.NodeEdges), node
// geometry and Bézier paths. No DOM, so they are unit-tested directly.
import type { FlowNode } from "../api/v4.ts";

export interface Edge {
  from: string;
  label: string;
  to: string;
}

export const NODE_W = 140;
export const NODE_H = 48;

interface Case {
  when?: unknown;
  next?: unknown;
}

/** All outgoing edges of a node in deterministic order. */
export function nodeEdges(n: FlowNode): Edge[] {
  const out: Edge[] = [];
  if (n.next) out.push({ from: n.id, label: "next", to: n.next });
  for (const k of Object.keys(n.on ?? {}).sort()) {
    const to = n.on?.[k];
    if (to) out.push({ from: n.id, label: `on.${k}`, to });
  }
  if (n.type === "decision") {
    const cases = Array.isArray(n.config?.["cases"]) ? (n.config["cases"] as Case[]) : [];
    cases.forEach((c, i) => {
      if (typeof c?.next === "string" && c.next) out.push({ from: n.id, label: `case[${i}]`, to: c.next });
    });
    const def = n.config?.["default"];
    if (typeof def === "string" && def) out.push({ from: n.id, label: "default", to: def });
  }
  return out;
}

export function allEdges(nodes: FlowNode[]): Edge[] {
  return nodes.flatMap(nodeEdges);
}

/** A cubic Bézier from the right side of one node to the left side of another. */
export function edgePath(a: FlowNode, b: FlowNode): string {
  const x1 = (a.x ?? 0) + NODE_W;
  const y1 = (a.y ?? 0) + NODE_H / 2;
  const x2 = b.x ?? 0;
  const y2 = (b.y ?? 0) + NODE_H / 2;
  const dx = Math.max(40, Math.abs(x2 - x1) / 2);
  return `M${x1},${y1} C${x1 + dx},${y1} ${x2 - dx},${y2} ${x2},${y2}`;
}

/** Midpoint of an edge, for its label. */
export function edgeMid(a: FlowNode, b: FlowNode): { x: number; y: number } {
  return {
    x: ((a.x ?? 0) + NODE_W + (b.x ?? 0)) / 2,
    y: ((a.y ?? 0) + (b.y ?? 0) + NODE_H) / 2 - 4,
  };
}

/** A grid spot no node occupies yet. */
export function freeSpot(nodes: FlowNode[]): { x: number; y: number } {
  for (let row = 0; row < 20; row++) {
    for (let col = 0; col < 8; col++) {
      const x = 40 + col * 180;
      const y = 40 + row * 100;
      const hit = nodes.some((n) => Math.abs((n.x ?? 0) - x) < NODE_W && Math.abs((n.y ?? 0) - y) < NODE_H + 20);
      if (!hit) return { x, y };
    }
  }
  return { x: 40, y: 40 + nodes.length * 60 };
}

/** The canvas size that holds every node. */
export function canvasSize(nodes: FlowNode[]): { w: number; h: number } {
  let w = 800;
  let h = 360;
  for (const n of nodes) {
    w = Math.max(w, (n.x ?? 0) + NODE_W + 60);
    h = Math.max(h, (n.y ?? 0) + NODE_H + 60);
  }
  return { w, h };
}

/** A node id that does not exist yet (n1, n2, …). */
export function nextNodeId(nodes: FlowNode[]): string {
  let i = nodes.length + 1;
  while (nodes.some((n) => n.id === `n${i}`)) i++;
  return `n${i}`;
}

/** Removes a node and every reference to it. */
export function deleteNode(nodes: FlowNode[], id: string): FlowNode[] {
  return nodes
    .filter((n) => n.id !== id)
    .map((n) => {
      const cp: FlowNode = { ...n };
      if (cp.next === id) delete cp.next;
      if (cp.on) cp.on = Object.fromEntries(Object.entries(cp.on).filter(([, to]) => to !== id));
      return cp;
    });
}
