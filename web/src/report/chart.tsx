// Two small SVG charts on a shared frame. Pointer and arrow keys move the same
// readout; the table under each chart holds every value as text.
import type { ComponentChildren } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";

import type { Figure } from "../format.ts";
import "./report.css";

export interface Series {
  name: string;
  /** CSS class suffix; the colour belongs to the series, not its position. */
  mark: "answered" | "abandoned" | "level";
  values: Figure[];
}

interface ChartProps {
  id: string;
  title: string;
  /** Column heading of the table, e.g. "Hour". */
  unit: string;
  labels: string[];
  series: Series[];
  format: (value: Figure) => string;
}

const HEIGHT = 220;
const MARGIN = { top: 12, right: 8, bottom: 26, left: 48 };
const PLOT = HEIGHT - MARGIN.top - MARGIN.bottom;

function useWidth() {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(560);
  useEffect(() => {
    const element = ref.current;
    if (!element || !("ResizeObserver" in window)) return;
    const observer = new ResizeObserver(([entry]) => entry && setWidth(Math.max(entry.contentRect.width, 240)));
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  return [ref, width] as const;
}

/** The smallest of 1, 2, 5 times a power of ten that needs at most `count` steps. */
export function niceStep(max: number, count = 4): number {
  if (max <= 0) return 1;
  const power = 10 ** Math.floor(Math.log10(max / count));
  const step = [1, 2, 5, 10].find((n) => n * power * count >= max) ?? 10;
  return Math.max(step * power, 1);
}

interface Frame {
  center: (index: number) => number;
  band: number;
  y: (value: number) => number;
}

function Chart(props: ChartProps & { ticks: number[]; tickFormat?: (tick: number) => string; crosshair?: boolean; children: (frame: Frame) => ComponentChildren }) {
  const { id, title, unit, labels, series, format, ticks } = props;
  const [box, width] = useWidth();
  const [active, setActive] = useState<number | null>(null);
  const top = ticks.at(-1) ?? 1;
  const band = (width - MARGIN.left - MARGIN.right) / Math.max(labels.length, 1);
  const frame: Frame = {
    band,
    center: (index) => MARGIN.left + band * (index + 0.5),
    y: (value) => MARGIN.top + PLOT * (1 - value / top),
  };
  const every = Math.ceil(44 / band);
  const last = labels.length - 1;
  const current = active !== null && active <= last ? active : null;
  const tip = useRef<HTMLDivElement>(null);
  // The readout follows the pointer through custom properties set by CSSOM:
  // no style attribute, so the policy style-src 'self' holds.
  useLayoutEffect(() => {
    const style = tip.current?.style;
    if (!style || current === null) return;
    const x = frame.center(current);
    const left = x < width / 2;
    style.setProperty("--tip-start", left ? `${x + 14}px` : "auto");
    style.setProperty("--tip-end", left ? "auto" : `${width - x + 14}px`);
  });

  const onPointerMove = (event: PointerEvent) => {
    const x = event.clientX - (event.currentTarget as Element).getBoundingClientRect().left;
    setActive(Math.min(Math.max(Math.floor((x - MARGIN.left) / band), 0), last));
  };
  const onKeyDown = (event: KeyboardEvent) => {
    const from = current ?? -1;
    const to = { ArrowRight: from + 1, ArrowLeft: current === null ? last : from - 1, Home: 0, End: last }[event.key];
    if (to === undefined) {
      if (event.key === "Escape") setActive(null);
      return;
    }
    event.preventDefault();
    setActive(Math.min(Math.max(to, 0), last));
  };

  return (
    <figure class="chart" aria-labelledby={`${id}-title`}>
      <figcaption>
        <span id={`${id}-title`} class="chart-title">
          {title}
        </span>
        {series.length > 1 && (
          <ul class="legend">
            {series.map((s) => (
              <li key={s.name}>
                <span class={`key key-${s.mark}`} aria-hidden="true" />
                {s.name}
              </li>
            ))}
          </ul>
        )}
      </figcaption>
      <div class="plot" ref={box}>
        <svg
          width={width}
          height={HEIGHT}
          role="img"
          aria-label={`${title}. Use the arrow keys to read single values; the table below holds all of them.`}
          tabIndex={0}
          onPointerMove={onPointerMove}
          onPointerLeave={() => setActive(null)}
          onKeyDown={onKeyDown}
          onBlur={() => setActive(null)}
        >
          {ticks.map((tick) => (
            <g key={tick}>
              <line
                class={tick === 0 ? "baseline" : "grid"}
                x1={MARGIN.left}
                x2={width - MARGIN.right}
                y1={frame.y(tick)}
                y2={frame.y(tick)}
              />
              <text class="tick" x={MARGIN.left - 8} y={frame.y(tick)} dy="0.32em" text-anchor="end">
                {(props.tickFormat ?? format)(tick)}
              </text>
            </g>
          ))}
          {labels.map(
            (label, i) =>
              i % every === 0 && (
                <text key={label} class="tick" x={frame.center(i)} y={HEIGHT - 8} text-anchor="middle">
                  {label}
                </text>
              ),
          )}
          {current !== null &&
            (props.crosshair ? (
              <line
                class="crosshair"
                x1={frame.center(current)}
                x2={frame.center(current)}
                y1={MARGIN.top}
                y2={MARGIN.top + PLOT}
              />
            ) : (
              <rect class="hover" x={frame.center(current) - band / 2} width={band} y={MARGIN.top} height={PLOT} />
            ))}
          {props.children(frame)}
        </svg>
        <div class="tooltip" role="status" hidden={current === null} ref={tip}>
          {current !== null && (
            <>
              <p>{labels[current]}</p>
              {series.map((s) => (
                <p key={s.name}>
                  <span class={`key key-${s.mark}`} aria-hidden="true" />
                  <strong>{format(s.values[current])}</strong> {s.name}
                </p>
              ))}
            </>
          )}
        </div>
      </div>
      <details>
        <summary>Show as table</summary>
        <table>
          <thead>
            <tr>
              <th scope="col">{unit}</th>
              {series.map((s) => (
                <th scope="col" key={s.name}>
                  {s.name}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {labels.map((label, i) => (
              <tr key={label}>
                <th scope="row">{label}</th>
                {series.map((s) => (
                  <td key={s.name}>{format(s.values[i])}</td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </details>
    </figure>
  );
}

/** Beside the hovered band, on the side with more room. */
/** A column with round upper corners that stands on y0. */
function column(x: number, width: number, y0: number, y1: number, round: boolean): string {
  const r = round ? Math.min(4, width / 2, y0 - y1) : 0;
  return `M${x},${y0}V${y1 + r}q0,${-r} ${r},${-r}H${x + width - r}q${r},0 ${r},${r}V${y0}Z`;
}

/** Columns stacked from the first series upwards. */
export function StackedColumns(props: ChartProps) {
  const totals = props.labels.map((_, i) => props.series.reduce((n, s) => n + (s.values[i] ?? 0), 0));
  const max = Math.max(0, ...totals);
  const step = niceStep(max);
  const ticks = Array.from({ length: Math.max(Math.ceil(max / step), 1) + 1 }, (_, i) => i * step);
  return (
    <Chart {...props} ticks={ticks}>
      {({ center, band, y }) =>
        props.labels.map((label, i) => {
          const width = Math.min(24, band * 0.7);
          let base = 0;
          return props.series.map((s, n) => {
            const value = s.values[i] ?? 0;
            const from = base;
            base += value;
            // Two pixels of surface separate the segments.
            const y0 = y(from) - (from > 0 ? 2 : 0);
            const y1 = y(base);
            if (value <= 0 || y0 - y1 < 0.5) return null;
            const top = props.series.slice(n + 1).every((later) => !later.values[i]);
            return (
              <path key={`${label}-${s.name}`} class={`mark-${s.mark}`} d={column(center(i) - width / 2, width, y0, y1, top)} />
            );
          });
        })
      }
    </Chart>
  );
}

/** One line for a share between 0 and 1. A missing value interrupts it. */
export function ShareLine(props: ChartProps) {
  const values = props.series[0]?.values ?? [];
  return (
    <Chart {...props} ticks={[0, 0.25, 0.5, 0.75, 1]} tickFormat={(tick) => `${tick * 100}%`} crosshair>
      {({ center, y }) => {
        let path = "";
        let open = false;
        values.forEach((value, i) => {
          if (value == null) {
            open = false;
            return;
          }
          path += `${open ? "L" : "M"}${center(i)},${y(value)}`;
          open = true;
        });
        return (
          <>
            <path class="line" d={path} />
            {values.map((value, i) => value != null && <circle key={i} class="dot" cx={center(i)} cy={y(value)} r={4} />)}
          </>
        );
      }}
    </Chart>
  );
}
