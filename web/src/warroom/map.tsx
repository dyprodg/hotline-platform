// Swiss multi-site map of /warroom: a simplified, hand-drawn silhouette
// (own drawing, no external geodata) in a fixed 0..1000 x 0..640 frame, the
// four sites and the spillover arcs. Geometry lives in SVG attributes, state
// in classes; there is no style attribute anywhere (CSP style-src 'self').
import type { SiteStatus, SpillFlow } from "../api/flex.ts";

/** Site and language-origin anchors in map coordinates. */
export const ANCHORS: Record<string, [number, number]> = {
  ZH: [585, 165],
  BE: [385, 285],
  GE: [95, 500],
  TI: [640, 525],
  // Origins of language spillover: Romansh callers (Graubünden), French callers (Romandie).
  RM: [800, 355],
  FR: [215, 380],
  IT: [640, 525],
  DE: [585, 165],
  EN: [585, 165],
};

const SITE_CODE: Record<string, string> = { site_zh: "ZH", site_be: "BE", site_ge: "GE", site_ti: "TI" };

// Clockwise outline, roughly Basel - Schaffhausen - Bodensee - Graubünden - Ticino - Valais - Genève - Jura.
const OUTLINE =
  "M300 95 L360 70 L430 80 L480 50 L545 40 L600 25 L650 60 L720 70 L790 95 L835 140 L880 190 L940 215 " +
  "L965 280 L930 340 L905 400 L850 395 L800 430 L760 410 L730 470 L700 560 L660 610 L620 570 L600 500 " +
  "L560 470 L520 520 L460 535 L400 560 L330 545 L270 520 L200 535 L130 560 L60 540 L25 505 L70 460 " +
  "L110 410 L150 350 L200 290 L250 230 L270 170 L250 125 Z";

/** The policy routes of the seed (faint): where a language goes when its first site is full. */
const POLICY: { from: string; to: string; label: string }[] = [
  { from: "RM", to: "ZH", label: "RM→DE" },
  { from: "GE", to: "BE", label: "FR→BE" },
  { from: "TI", to: "ZH", label: "IT→ZH" },
  { from: "ZH", to: "BE", label: "DE→BE" },
];

/** A quadratic arc between two anchors, bowed to the left of the direction. */
export function arcPath(from: [number, number], to: [number, number], bow = 0.22): string {
  const [x1, y1] = from;
  const [x2, y2] = to;
  const mx = (x1 + x2) / 2;
  const my = (y1 + y2) / 2;
  const dx = x2 - x1;
  const dy = y2 - y1;
  const cx = mx - dy * bow;
  const cy = my + dx * bow;
  return `M${x1.toFixed(0)} ${y1.toFixed(0)} Q${cx.toFixed(0)} ${cy.toFixed(0)} ${x2.toFixed(0)} ${y2.toFixed(0)}`;
}

/** Width class of an arc by its count (1..4). */
export const weight = (n: number) => (n >= 12 ? 4 : n >= 6 ? 3 : n >= 2 ? 2 : 1);

/** An axis-aligned box in map coordinates. */
export interface Box {
  x: number;
  y: number;
  w: number;
  h: number;
}

const W = 1000;
const H = 640;
// Text widths are estimates: the arc labels are monospace (0.6 em at 18 px),
// the site names proportional (about 0.53 em at 15 px), plus pill padding.
const ARC_CHAR = 10.8;
const NAME_CHAR = 7.9;
const PAD = 8;
const ARC_H = 26;
const NAME_H = 22;

export const overlaps = (a: Box, b: Box) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;

const inside = (b: Box) => b.x >= 4 && b.y >= 4 && b.x + b.w <= W - 4 && b.y + b.h <= H - 4;

/** Point on the arc of arcPath at t (0..1). */
function arcPoint(from: [number, number], to: [number, number], bow: number, t: number): [number, number] {
  const [x1, y1] = from;
  const [x2, y2] = to;
  const cx = (x1 + x2) / 2 - (y2 - y1) * bow;
  const cy = (y1 + y2) / 2 + (x2 - x1) * bow;
  const u = 1 - t;
  return [u * u * x1 + 2 * u * t * cx + t * t * x2, u * u * y1 + 2 * u * t * cy + t * t * y2];
}

export const siteName = (s: SiteStatus) => `${s.name} · ${s.up ? `${s.on_queue} on queue` : "DOWN"}`;

/** Boxes the arc labels must keep clear of: every site disc, site name and the RM origin. */
export function obstacles(sites: SiteStatus[]): Box[] {
  const out: Box[] = [];
  for (const s of sites) {
    const [x, y] = ANCHORS[SITE_CODE[s.id] ?? s.canton] ?? [0, 0];
    out.push({ x: x - 38, y: y - 34, w: 76, h: 68 });
    const w = siteName(s).length * NAME_CHAR + 2 * PAD;
    out.push({ x: x - w / 2, y: y + 44 - 16, w, h: NAME_H });
  }
  const [rx, ry] = ANCHORS.RM ?? [0, 0];
  out.push({ x: rx - 8, y: ry - 14, w: 110, h: 24 });
  return out;
}

export interface PlacedFlow {
  flow: SpillFlow;
  from: [number, number];
  to: [number, number];
  bow: number;
  text: string;
  box: Box;
}

// Where along the arc (t) and how far off it (px, along y) a label may sit, best first.
const SLOTS: [number, number][] = [];
for (const t of [0.5, 0.4, 0.6, 0.3, 0.7, 0.22, 0.78])
  for (const dy of [0, -30, 30, -60, 60, -90, 90]) SLOTS.push([t, dy]);

/**
 * Lays out the live arcs: arcs sharing a route fan out (each one bowed a bit
 * more), and every label takes the first slot along its arc that overlaps no
 * site, site name or other label and stays inside the frame.
 */
export function layoutFlows(sites: SiteStatus[], flows: SpillFlow[]): PlacedFlow[] {
  const taken = obstacles(sites);
  const seen = new Map<string, number>();
  const out: PlacedFlow[] = [];
  for (const flow of flows) {
    const from = ANCHORS[flow.from];
    const to = ANCHORS[flow.to];
    if (!from || !to || flow.from === flow.to) continue;
    const route = [flow.from, flow.to].sort().join("-");
    const n = seen.get(route) ?? 0;
    seen.set(route, n + 1);
    const bow = 0.22 + 0.12 * n;
    const text = `${flow.label} ${flow.count}`;
    const w = text.length * ARC_CHAR + 2 * PAD;
    const at = ([t, dy]: [number, number]): Box => {
      const [x, y] = arcPoint(from, to, bow, t);
      return { x: x - w / 2, y: y + dy - ARC_H / 2, w, h: ARC_H };
    };
    const slot = SLOTS.find((sl) => {
      const b = at(sl);
      return inside(b) && !taken.some((o) => overlaps(o, b));
    });
    const box = at(slot ?? [0.5, 0]);
    taken.push(box);
    out.push({ flow, from, to, bow, text, box });
  }
  return out;
}

export function SwissMap({ sites, flows }: { sites: SiteStatus[]; flows: SpillFlow[] }) {
  const live = layoutFlows(sites, flows);
  return (
    <svg class="wr-map" viewBox="0 0 1000 640" role="img" aria-labelledby="wr-map-title">
      <title id="wr-map-title">Switzerland: four sites and their live spillover</title>
      <path class="wr-land" d={OUTLINE} />
      {POLICY.map((p) => (
        <path
          key={p.label}
          class="wr-arc wr-arc-policy"
          d={arcPath(ANCHORS[p.from] as [number, number], ANCHORS[p.to] as [number, number])}
        />
      ))}
      {live.map(({ flow: f, from, to, bow }) => (
        <path
          key={`${f.kind}-${f.from}-${f.to}-${f.lang}`}
          class={`wr-arc wr-arc-${f.kind} wr-w${weight(f.count)}`}
          d={arcPath(from, to, bow)}
          data-testid="wr-arc"
        >
          <title>{`${f.label}: ${f.count} contacts (${f.active} live), ${f.kind}`}</title>
        </path>
      ))}
      <g class="wr-origin">
        <circle cx={ANCHORS.RM?.[0]} cy={ANCHORS.RM?.[1]} r={6} />
        <text x={(ANCHORS.RM?.[0] ?? 0) + 10} y={(ANCHORS.RM?.[1] ?? 0) + 4}>
          RM callers
        </text>
      </g>
      {sites.map((s) => {
        const code = SITE_CODE[s.id] ?? s.canton;
        const [x, y] = ANCHORS[code] ?? [0, 0];
        const name = siteName(s);
        const w = name.length * NAME_CHAR + 2 * PAD;
        return (
          <g key={s.id} class={`wr-site wr-site-${s.status}`} data-testid={`wr-site-${code}`}>
            <circle cx={x} cy={y} r={22} />
            <text class="wr-site-code" x={x} y={y + 6}>
              {code}
            </text>
            <rect class="wr-pill" x={x - w / 2} y={y + 28} width={w} height={NAME_H} rx={NAME_H / 2} />
            <text class="wr-site-name" x={x} y={y + 44}>
              {name}
            </text>
          </g>
        );
      })}
      {/* Labels last, so they sit on top of every arc. */}
      {live.map(({ flow: f, text, box }) => (
        <g key={`${f.kind}-${f.from}-${f.to}-${f.lang}`} class={`wr-flow wr-flow-${f.kind}`} data-testid="wr-arc-label">
          <rect class="wr-pill" x={box.x} y={box.y} width={box.w} height={box.h} rx={box.h / 2} />
          <text class="wr-arc-label" x={box.x + box.w / 2} y={box.y + box.h / 2 + 6}>
            {text}
          </text>
        </g>
      ))}
    </svg>
  );
}
