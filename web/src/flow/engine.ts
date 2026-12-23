// The particle river on a Canvas 2D: hairline grid, curved edges, mono HUD
// labels, one dot per contact. Kept cheap for slow phones and Lighthouse's
// throttled CPU: one pre-rendered background, two paths per frame, at most
// MAX_PARTICLES dots, no shadowBlur.
import type { EdgeID } from "../api/crm.ts";
import {
  ambientSpawns,
  controlPoint,
  type Counts,
  FLOW_EDGES,
  HEIGHT,
  NODES,
  type NodeID,
  nodeById,
  type Point,
  pointAt,
  type Spawn,
  type StageCounts,
  STATIC_LINKS,
  WIDTH,
} from "./model.ts";

export const MAX_PARTICLES = 600;
/** A quiet stream for this long lets the ambient river take over. */
const QUIET_MS = 4000;
const SPREAD_MS = 1500;

interface Palette {
  ink: string;
  ink2: string;
  line: string;
  flow: string;
  anomaly: string;
  page: string;
}

interface Curve {
  a: Point;
  c: Point;
  b: Point;
  slow: boolean;
}

const MONO = 'ui-monospace, "SF Mono", Menlo, Consolas, monospace';

export class FlowEngine {
  private ctx: CanvasRenderingContext2D | null;
  private background: HTMLCanvasElement | null = null;
  private palette: Palette = { ink: "#14171a", ink2: "#565d66", line: "#dcdfe3", flow: "#2a6fc4", anomaly: "#ff3b14", page: "#f4f5f6" };
  private curves = new Map<EdgeID, Curve>();
  private edgeIndex: EdgeID[] = FLOW_EDGES.map((e) => e.id);
  // Particles in flat arrays: edge, position, speed, anomaly.
  private edge = new Uint8Array(MAX_PARTICLES);
  private t = new Float32Array(MAX_PARTICLES);
  private speed = new Float32Array(MAX_PARTICLES);
  private red = new Uint8Array(MAX_PARTICLES);
  private count = 0;
  private pending: { due: number; spawn: Spawn }[] = [];
  private frame = 0;
  private last = 0;
  private scale = 1;
  private dpr = 1;
  private lastStep = -Infinity;
  private interval: Counts = { offered: 0, answered: 0, abandoned: 0 };
  private carry: Record<string, number> = {};
  private stages: StageCounts | null = null;
  selected: NodeID | null = null;
  running = false;

  private canvas: HTMLCanvasElement;
  private random: () => number;

  constructor(canvas: HTMLCanvasElement, random: () => number = Math.random) {
    this.canvas = canvas;
    this.random = random;
    // jsdom has no 2D context and says so on the console; tests pass a stub.
    this.ctx = canvas.getContext("2d");
    for (const e of FLOW_EDGES) {
      const a = nodeById(e.from);
      const b = nodeById(e.to);
      this.curves.set(e.id, { a, b, c: controlPoint(a, b, e.bend), slow: e.id === "crm->l2" });
    }
  }

  get particles(): number {
    return this.count;
  }

  /** Reads the colours of the page, for light and dark mode. */
  readPalette(): void {
    // The tokens are light-dark() pairs, which a canvas cannot read: a probe
    // element resolves each one to the colour of the active theme.
    const probe = document.createElement("i");
    probe.hidden = true;
    (this.canvas.parentElement ?? document.body).append(probe);
    const v = (name: string, fallback: string) => {
      probe.style.setProperty("color", `var(${name}, ${fallback})`);
      return getComputedStyle(probe).color || fallback;
    };
    this.palette = {
      ink: v("--ink", this.palette.ink),
      ink2: v("--ink-2", this.palette.ink2),
      line: v("--line", this.palette.line),
      flow: v("--answered", this.palette.flow),
      anomaly: v("--accent", this.palette.anomaly),
      page: v("--page", this.palette.page),
    };
    probe.remove();
    this.background = null;
  }

  /** Matches the backing store to the box and the device pixel ratio. */
  resize(): void {
    const width = this.canvas.clientWidth;
    if (width === 0) return;
    this.dpr = Math.min(window.devicePixelRatio || 1, 2);
    this.scale = width / WIDTH;
    this.canvas.width = Math.round(width * this.dpr);
    this.canvas.height = Math.round(HEIGHT * this.scale * this.dpr);
    this.background = null;
    this.draw();
  }

  setInterval(counts: Counts): void {
    this.interval = counts;
  }

  setStages(stages: StageCounts): void {
    this.stages = stages;
    if (!this.running) this.draw();
  }

  /** Queues particles, spread over a moment so a step reads as a stream. */
  add(spawns: Spawn[], now = performance.now(), spread = SPREAD_MS): void {
    this.lastStep = now;
    for (const spawn of spawns) {
      if (this.pending.length + this.count >= MAX_PARTICLES) break;
      this.pending.push({ due: now + this.random() * spread, spawn });
    }
  }

  private place(spawn: Spawn, t = 0): void {
    if (this.count >= MAX_PARTICLES) return;
    const i = this.count++;
    this.edge[i] = Math.max(0, this.edgeIndex.indexOf(spawn.edge));
    this.t[i] = t;
    // One edge takes 1.4 to 2.4 seconds.
    this.speed[i] = 1 / (1400 + this.random() * 1000);
    this.red[i] = spawn.anomaly ? 1 : 0;
  }

  /** Advances by dt milliseconds; exported for tests. */
  step(now: number, dt: number): void {
    if (now - this.lastStep > QUIET_MS) {
      for (const spawn of ambientSpawns(this.interval, this.carry, dt / 1000)) {
        if (this.count + this.pending.length >= MAX_PARTICLES) break;
        this.pending.push({ due: now + this.random() * 300, spawn });
      }
    }
    if (this.pending.length) {
      const later: typeof this.pending = [];
      for (const p of this.pending) {
        if (p.due <= now) this.place(p.spawn);
        else later.push(p);
      }
      this.pending = later;
    }
    let i = 0;
    while (i < this.count) {
      const curve = this.curves.get(this.edgeIndex[this.edge[i] as number] as EdgeID);
      const t = this.t[i] as number;
      // The second level is the bottleneck: dots slow down as they near it.
      const k = curve?.slow ? 1 - 0.75 * t : 1;
      const next = t + (this.speed[i] as number) * dt * k;
      if (next >= 1) {
        // Swap-remove: move the last particle here.
        const j = --this.count;
        this.edge[i] = this.edge[j] as number;
        this.t[i] = this.t[j] as number;
        this.speed[i] = this.speed[j] as number;
        this.red[i] = this.red[j] as number;
        continue;
      }
      this.t[i] = next;
      i++;
    }
  }

  /** A still picture for reduced motion: dots spread evenly along the edges. */
  still(spawns: Spawn[]): void {
    this.count = 0;
    this.pending = [];
    const byEdge = new Map<EdgeID, Spawn[]>();
    for (const s of spawns) byEdge.set(s.edge, [...(byEdge.get(s.edge) ?? []), s]);
    for (const list of byEdge.values()) {
      list.slice(0, 14).forEach((s, k, all) => this.place(s, (k + 0.5) / all.length));
    }
    this.draw();
  }

  start(): void {
    if (this.running || !this.ctx) return;
    this.running = true;
    this.last = performance.now();
    const loop = (now: number) => {
      if (!this.running) return;
      const dt = Math.min(now - this.last, 50);
      this.last = now;
      this.step(now, dt);
      this.draw();
      this.frame = requestAnimationFrame(loop);
    };
    this.frame = requestAnimationFrame(loop);
  }

  stop(): void {
    this.running = false;
    cancelAnimationFrame(this.frame);
  }

  /** The node under a point in CSS pixels of the canvas, if any. */
  hit(x: number, y: number): NodeID | null {
    const vx = x / this.scale;
    const vy = y / this.scale;
    let best: NodeID | null = null;
    let distance = 40 * 40;
    for (const n of NODES) {
      const d = (n.x - vx) ** 2 + (n.y - vy) ** 2;
      if (d < distance) {
        distance = d;
        best = n.id;
      }
    }
    return best;
  }

  private renderBackground(): HTMLCanvasElement | null {
    const bg = document.createElement("canvas");
    bg.width = this.canvas.width;
    bg.height = this.canvas.height;
    const g = bg.getContext("2d");
    if (!g) return null;
    const p = this.palette;
    const unit = this.dpr * this.scale;
    g.setTransform(unit, 0, 0, unit, 0, 0);
    const hair = 1 / unit; // one device pixel
    // Grid: hairlines every 40 units, a tick mark at every crossing.
    g.strokeStyle = p.line;
    g.lineWidth = hair;
    g.beginPath();
    for (let x = 0; x <= WIDTH; x += 40) {
      g.moveTo(x, 0);
      g.lineTo(x, HEIGHT);
    }
    for (let y = 0; y <= HEIGHT; y += 40) {
      g.moveTo(0, y);
      g.lineTo(WIDTH, y);
    }
    g.globalAlpha = 0.55;
    g.stroke();
    g.globalAlpha = 1;
    // Edges.
    g.strokeStyle = p.ink2;
    g.lineWidth = 1.25 * hair * this.dpr;
    g.beginPath();
    for (const { a, b, c } of this.curves.values()) {
      g.moveTo(a.x, a.y);
      g.quadraticCurveTo(c.x, c.y, b.x, b.y);
    }
    g.stroke();
    g.setLineDash([4, 4]);
    g.beginPath();
    for (const [from, to] of STATIC_LINKS) {
      const a = nodeById(from);
      const b = nodeById(to);
      g.moveTo(a.x, a.y);
      g.lineTo(b.x, b.y);
    }
    g.stroke();
    g.setLineDash([]);
    // The bottleneck: a neck narrowing into the second level.
    const l2 = nodeById("l2");
    g.strokeStyle = p.anomaly;
    g.lineWidth = 2 * hair * this.dpr;
    g.beginPath();
    g.moveTo(l2.x - 46, l2.y - 34);
    g.lineTo(l2.x - 10, l2.y - 8);
    g.moveTo(l2.x + 46, l2.y - 34);
    g.lineTo(l2.x + 10, l2.y - 8);
    g.stroke();
    // Nodes and labels.
    const px = 1 / this.scale; // one CSS pixel in virtual units
    for (const n of NODES) {
      g.fillStyle = p.page;
      g.strokeStyle = n.id === "abandon" || n.id === "l2" ? p.anomaly : p.ink;
      g.lineWidth = 1.5 * px;
      g.beginPath();
      g.rect(n.x - 6 * px, n.y - 6 * px, 12 * px, 12 * px);
      g.fill();
      g.stroke();
      g.fillStyle = p.ink;
      g.font = `600 ${10 * px}px ${MONO}`;
      g.textAlign = n.id === "caller" ? "left" : n.id === "audit" ? "right" : "center";
      const lx = n.id === "caller" ? n.x - 8 * px : n.id === "audit" ? n.x + 8 * px : n.x;
      g.fillText(n.hud, lx, n.below ? n.y + 24 * px : n.y - 14 * px);
    }
    return bg;
  }

  draw(): void {
    const g = this.ctx;
    if (!g || this.canvas.width === 0) return;
    this.background ??= this.renderBackground();
    g.setTransform(1, 0, 0, 1, 0, 0);
    g.clearRect(0, 0, this.canvas.width, this.canvas.height);
    if (this.background) g.drawImage(this.background, 0, 0);
    const unit = this.dpr * this.scale;
    g.setTransform(unit, 0, 0, unit, 0, 0);
    const px = 1 / this.scale;
    const p = this.palette;
    for (const red of [0, 1]) {
      g.fillStyle = red ? p.anomaly : p.flow;
      const r = (red ? 3 : 2.25) * px;
      g.beginPath();
      for (let i = 0; i < this.count; i++) {
        if (this.red[i] !== red) continue;
        const curve = this.curves.get(this.edgeIndex[this.edge[i] as number] as EdgeID);
        if (!curve) continue;
        const q = pointAt(curve.a, curve.c, curve.b, this.t[i] as number);
        g.moveTo(q.x + r, q.y);
        g.arc(q.x, q.y, r, 0, Math.PI * 2);
      }
      g.fill();
    }
    // Counts under the nodes, and the selected node.
    g.font = `${10 * px}px ${MONO}`;
    g.fillStyle = p.ink2;
    for (const n of NODES) {
      g.textAlign = n.id === "caller" ? "left" : n.id === "audit" ? "right" : "center";
      const lx = n.id === "caller" ? n.x - 8 * px : n.id === "audit" ? n.x + 8 * px : n.x;
      if (this.stages) g.fillText(String(this.stages[n.id]), lx, n.below ? n.y - 14 * px : n.y + 22 * px);
      if (n.id === this.selected) {
        g.strokeStyle = p.ink;
        g.lineWidth = 1.5 * px;
        g.strokeRect(n.x - 11 * px, n.y - 11 * px, 22 * px, 22 * px);
      }
    }
  }
}
