// The live network pulse of the hero: about a thousand particles form an
// abstract Switzerland, clustered around the four service regions. Rings of
// light run out of every hub, packets travel along the backbone, and a
// region with an outage turns red and pulses slowly: red dots show where
// HelvetiaTel is working right now. Canvas 2D only, no library. With
// prefers-reduced-motion the picture is drawn once and stays still.
import { inside, nearestRegion, OUTLINE_PATH, REGIONS, type RegionCode, VIEW_H, VIEW_W } from "./swiss.ts";

export type PulseLevel = "operational" | "degraded" | "outage";

export interface PulseInput {
  regions: Partial<Record<RegionCode, PulseLevel>>;
  /** Contacts waiting in the contact center: more traffic, more packets. */
  load: number;
}

interface Particle {
  x: number;
  y: number;
  phase: number;
  region: RegionCode;
  size: number;
}

const LINKS: readonly [RegionCode, RegionCode][] = [
  ["ZH", "BE"],
  ["BE", "GE"],
  ["ZH", "TI"],
  ["BE", "TI"],
  ["GE", "ZH"],
];

const COLORS: Record<PulseLevel, string> = { operational: "#f3f5f7", degraded: "#f2b544", outage: "#ff3b14" };

/** A small deterministic generator, so the silhouette is the same on every visit. */
function rng(seed: number) {
  let a = seed >>> 0;
  return () => {
    a = (a + 0x6d2b79f5) >>> 0;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

export function particles(count: number): Particle[] {
  const rand = rng(20261223);
  const out: Particle[] = [];
  for (let guard = 0; out.length < count && guard < count * 20; guard++) {
    const x = rand() * VIEW_W;
    const y = rand() * VIEW_H;
    if (!inside(x, y)) continue;
    out.push({ x, y, phase: rand() * Math.PI * 2, region: nearestRegion(x, y), size: 2 + rand() * 2.2 });
  }
  return out;
}

const hub = (code: RegionCode) => REGIONS.find((r) => r.code === code) ?? (REGIONS[0] as (typeof REGIONS)[number]);

/**
 * Starts the pulse on a canvas. read() is asked for the live state on every
 * frame. Returns the function that stops it.
 */
export function startPulse(canvas: HTMLCanvasElement, read: () => PulseInput): () => void {
  const ctx = canvas.getContext?.("2d");
  if (!ctx) return () => {};
  const still = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
  const dots = particles(innerWidth < 700 ? 700 : 1300);
  const outline = new Path2D(OUTLINE_PATH);
  let scale = 1;
  let ox = 0;
  let oy = 0;

  const fit = () => {
    const ratio = Math.min(devicePixelRatio || 1, 2);
    const w = canvas.clientWidth || VIEW_W;
    const h = canvas.clientHeight || VIEW_H;
    canvas.width = Math.round(w * ratio);
    canvas.height = Math.round(h * ratio);
    scale = Math.min(w / VIEW_W, h / VIEW_H) * ratio;
    ox = (canvas.width - VIEW_W * scale) / 2;
    oy = (canvas.height - VIEW_H * scale) / 2;
  };

  const draw = (t: number) => {
    const { regions, load } = read();
    ctx.setTransform(1, 0, 0, 1, 0, 0);
    ctx.clearRect(0, 0, canvas.width, canvas.height);
    ctx.setTransform(scale, 0, 0, scale, ox, oy);

    // The silhouette, barely there.
    ctx.lineWidth = 1.2;
    ctx.strokeStyle = "rgba(243,245,247,0.16)";
    ctx.stroke(outline);

    // Backbone with travelling packets; more contacts, more packets.
    ctx.lineWidth = 0.8;
    ctx.strokeStyle = "rgba(243,245,247,0.12)";
    const packets = 1 + Math.min(4, Math.floor(load / 6));
    for (const [a, b] of LINKS) {
      const p = hub(a);
      const q = hub(b);
      ctx.beginPath();
      ctx.moveTo(p.x, p.y);
      ctx.lineTo(q.x, q.y);
      ctx.stroke();
      for (let k = 0; k < packets; k++) {
        const f = (t / 2600 + k / packets + (p.x + q.y) / 997) % 1;
        ctx.fillStyle = "rgba(243,245,247,0.75)";
        ctx.fillRect(p.x + (q.x - p.x) * f - 1.5, p.y + (q.y - p.y) * f - 1.5, 3, 3);
      }
    }

    // Rings per region: one every 1.8 s, every 4 s while it has an outage.
    const ring: Partial<Record<RegionCode, number>> = {};
    for (const r of REGIONS) {
      const level = regions[r.code] ?? "operational";
      const period = level === "outage" ? 4000 : 1800;
      ring[r.code] = ((t + r.x * 3) % period) / period;
    }
    for (const d of dots) {
      const level = regions[d.region] ?? "operational";
      const h = hub(d.region);
      const dist = Math.hypot(d.x - h.x, d.y - h.y);
      const front = (ring[d.region] ?? 0) * 260;
      const glow = Math.max(0, 1 - Math.abs(dist - front) / 22);
      const jitter = still ? 0 : 1.4;
      const x = d.x + Math.sin(t / 1400 + d.phase) * jitter;
      const y = d.y + Math.cos(t / 1700 + d.phase) * jitter;
      ctx.globalAlpha = Math.min(1, (level === "operational" ? 0.5 : 0.75) + glow * 0.5);
      ctx.fillStyle = glow > 0.5 || level !== "operational" ? COLORS[level] : COLORS.operational;
      ctx.fillRect(x, y, d.size, d.size);
    }
    ctx.globalAlpha = 1;

    // The hubs.
    for (const r of REGIONS) {
      const level = regions[r.code] ?? "operational";
      ctx.fillStyle = COLORS[level];
      ctx.beginPath();
      ctx.arc(r.x, r.y, level === "outage" ? 7 : 4.5, 0, Math.PI * 2);
      ctx.fill();
    }
  };

  fit();
  let frame = 0;
  const loop = (t: number) => {
    if (!document.hidden) draw(t);
    frame = requestAnimationFrame(loop);
  };
  const onResize = () => {
    fit();
    if (still) draw(0);
  };
  addEventListener("resize", onResize);
  let timer = 0;
  if (still) {
    draw(0);
    // A still picture still follows the status, every ten seconds.
    timer = window.setInterval(() => draw(0), 10_000);
  } else {
    frame = requestAnimationFrame(loop);
  }
  return () => {
    cancelAnimationFrame(frame);
    clearInterval(timer);
    removeEventListener("resize", onResize);
  };
}
