// /twin — Time-travel what-if fork of the contact-center twin. Rewind the
// scripted fiber-cut morning to a moment, choose a decision, and the server
// restores a bit-identical checkpoint (fingerprint), forks it into baseline
// and what-if, plays both through the same arrivals and compares service
// level, abandons, handle time and the B2B SLA credits in CHF.
import { useState } from "preact/hooks";

import { chf, flexApi, pp, type Strategy, type TwinPoint, type TwinRun } from "../api/flex.ts";
import { ErrorNote, PageHead } from "../workspace/ui.tsx";
import "./twin.css";

const W = 400;
const H = 170;
const PAD = 12;

export const STRATEGIES: { id: Strategy; label: string; hint: string }[] = [
  { id: "ring_expand", label: "Ring-Routing expansion", hint: "R2 after 8 s, R3 after 20 s, plus the neighbouring language pool" },
  { id: "add_agents", label: "+5 agents", hint: "five backfill agents from Bern log on to Fiber DE" },
  { id: "overflow", label: "Emergency overflow", hint: "Billing DE agents join Fiber DE behind an emergency ring" },
];

const INCIDENT_MIN = 42;

/** Clock label of a minute after 09:00. */
export const minuteClock = (m: number) => `${String(9 + Math.floor(m / 60)).padStart(2, "0")}:${String(m % 60).padStart(2, "0")}`;

const x = (min: number, horizon: number) => PAD + (Math.max(0, Math.min(horizon, min)) / Math.max(1, horizon)) * (W - 2 * PAD);
const y = (pct: number) => H - PAD - (Math.max(0, Math.min(100, pct)) / 100) * (H - 2 * PAD);

/** The SVG path of a service-level curve. */
export function linePath(points: TwinPoint[], horizon: number): string {
  return points.map((p, i) => `${i ? "L" : "M"}${x(p.min, horizon).toFixed(1)} ${y(p.sl_pct).toFixed(1)}`).join(" ");
}

function Chart({
  title,
  own,
  other,
  horizon,
  kind,
}: {
  title: string;
  own: TwinPoint[];
  other: TwinPoint[];
  horizon: number;
  kind: "base" | "fork";
}) {
  return (
    <svg class="tw-chart" viewBox={`0 0 ${W} ${H}`} role="img" aria-label={title}>
      <line class="tw-target" x1={PAD} x2={W - PAD} y1={y(80)} y2={y(80)} />
      <text class="tw-axis" x={W - PAD} y={y(80) - 4}>
        target 80 %
      </text>
      {[0, 50, 100].map((v) => (
        <text key={v} class="tw-axis tw-axis-left" x={2} y={y(v) + 4}>
          {v}
        </text>
      ))}
      <path class="tw-line tw-line-ghost" d={linePath(other, horizon)} />
      <path class={`tw-line tw-line-${kind}`} d={linePath(own, horizon)} data-testid={`tw-line-${kind}`} />
    </svg>
  );
}

export function Page() {
  const q = new URLSearchParams(location.search);
  const initial = STRATEGIES.some((s) => s.id === q.get("strategy")) ? (q.get("strategy") as Strategy) : "add_agents";
  const [rewind, setRewind] = useState(Math.min(90, Math.max(0, Number(q.get("rewind") ?? INCIDENT_MIN) || 0)));
  const [strategy, setStrategy] = useState<Strategy>(initial);
  const [horizon, setHorizon] = useState(45);
  const [run, setRun] = useState<TwinRun | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const go = async (e: Event) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      setRun(await flexApi.twin({ strategy, rewind_min: rewind, horizon_min: Math.min(horizon, 120 - rewind), agents: 5 }));
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  const r = run?.result;
  const d = r?.delta;
  return (
    <div class="tw-shell" data-testid="twin">
      <PageHead title="Time machine · what-if fork">
        A scripted Zürich morning (09:00–11:00, fiber cut at {minuteClock(INCIDENT_MIN)}). Same seed, same arrivals in both futures; only
        your decision differs.
      </PageHead>

      <form class="tw-controls" onSubmit={(e) => void go(e)}>
        <label class="tw-slider">
          <span>
            Rewind to <strong data-testid="tw-at">{minuteClock(rewind)}</strong>
            {rewind === INCIDENT_MIN && " (outage start)"}
          </span>
          <input
            type="range"
            min={0}
            max={90}
            step={1}
            value={rewind}
            aria-valuetext={minuteClock(rewind)}
            onInput={(e) => setRewind(Number((e.target as HTMLInputElement).value))}
            data-testid="tw-rewind"
          />
        </label>
        <fieldset class="tw-strategies">
          <legend>Decision at the fork</legend>
          {STRATEGIES.map((s) => (
            <label key={s.id} class={strategy === s.id ? "tw-strategy tw-strategy-on" : "tw-strategy"}>
              <input type="radio" name="tw-strategy" value={s.id} checked={strategy === s.id} onChange={() => setStrategy(s.id)} />
              <span>
                <strong>{s.label}</strong>
                <span class="tw-muted">{s.hint}</span>
              </span>
            </label>
          ))}
        </fieldset>
        <label>
          Horizon
          <select value={String(horizon)} onChange={(e) => setHorizon(Number((e.target as HTMLSelectElement).value))}>
            {[30, 45, 60].map((h) => (
              <option key={h} value={String(h)}>
                {h} min
              </option>
            ))}
          </select>
        </label>
        <button type="submit" class="button button-primary" disabled={busy}>
          {busy ? "Forking…" : "Fork and compare"}
        </button>
      </form>

      <ErrorNote error={error} />

      {r && d && (
        <>
          <p class="tw-proof" data-testid="tw-proof">
            Checkpoint {minuteClock(run.rewind_min)} restored bit-identically · fingerprint <code>{r.checkpoint.fingerprint}</code> · seed{" "}
            {r.seed} · {r.baseline.kpi.arrivals} identical arrivals in both futures
          </p>
          <div class="tw-sides">
            {[
              { side: r.baseline, other: r.what_if, kind: "base" as const },
              { side: r.what_if, other: r.baseline, kind: "fork" as const },
            ].map(({ side, other, kind }) => (
              <section key={kind} class={`tw-panel tw-panel-${kind}`} aria-label={side.label}>
                <h2>{kind === "base" ? "Baseline (what happened)" : (STRATEGIES.find((s) => s.id === strategy)?.label ?? side.label)}</h2>
                <Chart
                  title={`Service level of ${side.label} over ${r.horizon_min} min`}
                  own={side.curve}
                  other={other.curve}
                  horizon={r.horizon_min}
                  kind={kind}
                />
                <dl class="tw-kpis">
                  <div>
                    <dt>SL</dt>
                    <dd>{side.kpi.sl_pct.toFixed(1)} %</dd>
                  </div>
                  <div>
                    <dt>Abandoned</dt>
                    <dd>
                      {side.kpi.abandon_pct.toFixed(1)} % ({side.kpi.abandoned})
                    </dd>
                  </div>
                  <div>
                    <dt>AHT</dt>
                    <dd>{Math.round(side.kpi.aht_sec)} s</dd>
                  </div>
                  <div>
                    <dt>B2B credits</dt>
                    <dd>{chf(side.kpi.penalty_chf)}</dd>
                  </div>
                </dl>
              </section>
            ))}
          </div>
          <table class="tw-delta" data-testid="tw-delta">
            <caption>What-if minus baseline</caption>
            <tbody>
              <tr>
                <th scope="row">Service level</th>
                <td class={d.sl_pp > 0 ? "tw-good" : d.sl_pp < 0 ? "tw-bad" : ""}>{pp(d.sl_pp)}</td>
              </tr>
              <tr>
                <th scope="row">Abandon rate</th>
                <td class={d.abandon_pp < 0 ? "tw-good" : d.abandon_pp > 0 ? "tw-bad" : ""}>{pp(d.abandon_pp)}</td>
              </tr>
              <tr>
                <th scope="row">Abandoned calls</th>
                <td>{d.abandoned_calls > 0 ? `+${d.abandoned_calls}` : d.abandoned_calls}</td>
              </tr>
              <tr>
                <th scope="row">Average handle time</th>
                <td>{`${d.aht_sec > 0 ? "+" : ""}${d.aht_sec.toFixed(0)} s`}</td>
              </tr>
              <tr class="tw-saved">
                <th scope="row">B2B SLA penalty saved</th>
                <td data-testid="tw-saved">{chf(d.penalty_saved_chf)}</td>
              </tr>
            </tbody>
          </table>
        </>
      )}
    </div>
  );
}
