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

export function SwissMap({ sites, flows }: { sites: SiteStatus[]; flows: SpillFlow[] }) {
  const live = flows.filter((f) => ANCHORS[f.from] && ANCHORS[f.to] && f.from !== f.to);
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
      {live.map((f) => {
        const from = ANCHORS[f.from] as [number, number];
        const to = ANCHORS[f.to] as [number, number];
        return (
          <g key={`${f.kind}-${f.from}-${f.to}-${f.lang}`} class={`wr-flow wr-flow-${f.kind}`} data-testid="wr-arc">
            <path class={`wr-arc wr-arc-${f.kind} wr-w${weight(f.count)}`} d={arcPath(from, to)}>
              <title>{`${f.label}: ${f.count} contacts (${f.active} live), ${f.kind}`}</title>
            </path>
            <text class="wr-arc-label" x={(from[0] + to[0]) / 2} y={(from[1] + to[1]) / 2 - 10}>
              {`${f.label} ${f.count}`}
            </text>
          </g>
        );
      })}
      <g class="wr-origin">
        <circle cx={ANCHORS.RM?.[0]} cy={ANCHORS.RM?.[1]} r={6} />
        <text x={(ANCHORS.RM?.[0] ?? 0) + 10} y={(ANCHORS.RM?.[1] ?? 0) + 4}>
          RM callers
        </text>
      </g>
      {sites.map((s) => {
        const code = SITE_CODE[s.id] ?? s.canton;
        const [x, y] = ANCHORS[code] ?? [0, 0];
        return (
          <g key={s.id} class={`wr-site wr-site-${s.status}`} data-testid={`wr-site-${code}`}>
            <circle cx={x} cy={y} r={22} />
            <text class="wr-site-code" x={x} y={y + 6}>
              {code}
            </text>
            <text class="wr-site-name" x={x} y={y + 44}>
              {`${s.name} · ${s.up ? `${s.on_queue} on queue` : "DOWN"}`}
            </text>
          </g>
        );
      })}
    </svg>
  );
}
