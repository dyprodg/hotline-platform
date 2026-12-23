// /warroom — Executive war room. A wallboard for management: service level,
// abandon rate, the B2B SLA penalty risk in CHF (a ticker that only rises
// during the day), a rule-based 30-second briefing, the Swiss multi-site map
// with live spillover and the 7-step chaos director "Glasfaserschnitt
// Zürich-Altstetten". Every contract is synthetic.
import { useEffect, useState } from "preact/hooks";

import { type ChaosState, chf, flexApi, type WarRoomSnapshot } from "../api/flex.ts";
import { follow } from "../nav.ts";
import { Chip, ErrorNote, PageHead, type Tone, useLoad } from "../workspace/ui.tsx";
import { SwissMap } from "./map.tsx";
import "./warroom.css";

const POLL_MS = 5000;

const pct = (v: number) => `${v.toFixed(1)} %`;

/** Tone of the service level against its target. */
export const slTone = (sl: number, target: number): Tone => (sl >= target ? "good" : sl >= target - 10 ? "warn" : "bad");

const moodLabel = (m: number) => (m <= -0.25 ? "tense" : m >= 0.25 ? "positive" : "neutral");

const clock = (iso: string) =>
  new Date(iso).toLocaleTimeString("de-CH", {
    hour: "2-digit",
    minute: "2-digit",
    timeZone: "Europe/Zurich",
  });

function ChaosDirector({ chaos, onChange }: { chaos: ChaosState; onChange: (c: ChaosState) => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const run = async (action: "trigger" | "step" | "reset") => {
    setBusy(true);
    setError(null);
    try {
      onChange((await flexApi.chaos(action)).chaos);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };
  const current = chaos.steps[chaos.step - 1];
  const done = chaos.step >= chaos.total;
  return (
    <section class="wr-panel wr-chaos" aria-labelledby="wr-chaos-title" data-testid="wr-chaos">
      <header class="wr-panel-head">
        <h2 id="wr-chaos-title">Chaos director · {chaos.title}</h2>
        <span class="wr-muted">
          Step {chaos.step} / {chaos.total}
        </span>
      </header>
      <div class="wr-actions">
        <button type="button" class="button button-primary button-small" disabled={busy} onClick={() => void run("trigger")}>
          {chaos.active ? "Restart" : "Trigger"}
        </button>
        <button type="button" class="button button-small" disabled={busy || !chaos.active || done} onClick={() => void run("step")}>
          Next step
        </button>
        <button type="button" class="button button-small" disabled={busy || !chaos.active} onClick={() => void run("reset")}>
          Reset
        </button>
      </div>
      <ErrorNote error={error} />
      <ol class="wr-steps">
        {chaos.steps.map((s) => (
          <li
            key={s.n}
            class={s.n === chaos.step ? "wr-step wr-step-now" : s.done ? "wr-step wr-step-done" : "wr-step"}
            aria-current={s.n === chaos.step ? "step" : undefined}
          >
            <span class="wr-step-n">{s.n}</span>
            <span>{s.title}</span>
          </li>
        ))}
      </ol>
      {current && (
        <p class="wr-narrate" aria-live="polite" data-testid="wr-narrate">
          {current.narrate}
        </p>
      )}
      {chaos.twin_link && (
        <a class="button button-small" href={chaos.twin_link} onClick={(e) => follow(e, chaos.twin_link ?? "/twin")}>
          Open the time machine at the outage start
        </a>
      )}
    </section>
  );
}

export function Page() {
  const [tick, setTick] = useState(0);
  const [kiosk, setKiosk] = useState(false);
  const [chaos, setChaos] = useState<ChaosState | null>(null);
  const snap = useLoad<WarRoomSnapshot>((signal) => flexApi.warroom({ signal }), [tick]);
  useEffect(() => {
    const id = setInterval(() => !document.hidden && setTick((n) => n + 1), POLL_MS);
    return () => clearInterval(id);
  }, []);
  const data = snap.data;
  // A fresh snapshot supersedes the answer of the last chaos action.
  useEffect(() => setChaos(null), [data]);
  const chaosNow = chaos ?? data?.chaos;

  return (
    <div class={kiosk ? "wr-shell wr-kiosk" : "wr-shell"} data-testid="warroom">
      <PageHead title="Executive war room">
        Live from the ACD. Contracts and customers are synthetic; the briefing is a rule template, not generated text.
      </PageHead>
      <div class="wr-actions">
        <button type="button" class="button button-small" aria-pressed={kiosk} onClick={() => setKiosk(!kiosk)}>
          {kiosk ? "Leave kiosk mode" : "Kiosk mode"}
        </button>
      </div>
      <ErrorNote error={snap.error} />
      {data && (
        <>
          <dl class="wr-tiles">
            <div class={`wr-tile wr-tone-${slTone(data.sl_pct, data.sl_target_pct)}`}>
              <dt>Service level</dt>
              <dd>{pct(data.sl_pct)}</dd>
              <dd class="wr-sub">target {data.sl_target_pct.toFixed(0)} %</dd>
            </div>
            <div class={`wr-tile wr-tone-${data.abandon_pct > 8 ? "bad" : data.abandon_pct > 4 ? "warn" : "good"}`}>
              <dt>Abandon rate</dt>
              <dd>{pct(data.abandon_pct)}</dd>
              <dd class="wr-sub">{data.waiting} waiting</dd>
            </div>
            <div class={`wr-tile wr-tone-${data.penalty_risk_chf > 0 ? "bad" : "good"}`} id="ticker">
              <dt>Penalty risk today</dt>
              <dd data-testid="wr-ticker">{data.penalty_risk_text}</dd>
              <dd class="wr-sub">{data.contracts.filter((c) => c.breaches.length > 0).length} contracts breaching</dd>
            </div>
            <div class={`wr-tile wr-tone-${data.mood <= -0.25 ? "warn" : "good"}`}>
              <dt>Caller mood</dt>
              <dd>{moodLabel(data.mood)}</dd>
              <dd class="wr-sub">{data.mood.toFixed(1)} on -1..1</dd>
            </div>
          </dl>

          <section class="wr-panel wr-brief" aria-labelledby="wr-brief-title" data-testid="wr-briefing">
            <h2 id="wr-brief-title">Briefing in 30 seconds</h2>
            <ol>
              {data.briefing.sentences.map((s) => (
                <li key={s}>{s}</li>
              ))}
            </ol>
            <a
              class="button button-small"
              href={`/twin?strategy=${data.briefing.recommendation.strategy}`}
              onClick={(e) => follow(e, `/twin?strategy=${data.briefing.recommendation.strategy}`)}
            >
              Check the recommendation in the twin
            </a>
          </section>

          <div class="wr-grid">
            <section class="wr-panel" aria-labelledby="wr-map-head" id="map">
              <h2 id="wr-map-head">Sites and spillover</h2>
              <SwissMap sites={data.sites} flows={data.spillover} />
              <ul class="wr-legend" aria-label="Legend">
                <li>
                  <span class="wr-key wr-key-language" /> language spill (RM→DE)
                </li>
                <li>
                  <span class="wr-key wr-key-site" /> site spill (FR→BE/GE)
                </li>
                <li>
                  <span class="wr-key wr-key-failover" /> failover, site down
                </li>
              </ul>
              <div class="wr-scroll" tabIndex={0} role="region" aria-label="Sites table">
                <table class="wr-table">
                  <caption>Sites</caption>
                  <thead>
                    <tr>
                      <th scope="col">Site</th>
                      <th scope="col">Status</th>
                      <th scope="col">On queue</th>
                      <th scope="col">Live</th>
                      <th scope="col">Waiting</th>
                      <th scope="col">Spill in / out</th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.sites.map((s) => (
                      <tr key={s.id}>
                        <th scope="row">
                          {s.name} ({s.canton})
                        </th>
                        <td>
                          <Chip tone={s.status === "ok" ? "good" : s.status === "down" ? "bad" : "warn"}>{s.status_label}</Chip>
                        </td>
                        <td>{s.on_queue}</td>
                        <td>{s.active}</td>
                        <td>{s.waiting}</td>
                        <td>
                          {s.spill_in} / {s.spill_out}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </section>

            <div class="wr-side">
              {chaosNow && (
                <ChaosDirector
                  chaos={chaosNow}
                  onChange={(c) => {
                    setChaos(c);
                    setTick((n) => n + 1);
                  }}
                />
              )}
              <section class="wr-panel" aria-labelledby="wr-contracts-title">
                <h2 id="wr-contracts-title">B2B contracts (synthetic)</h2>
                <div class="wr-scroll" tabIndex={0} role="region" aria-label="Contracts table">
                  <table class="wr-table" data-testid="wr-contracts">
                    <thead>
                      <tr>
                        <th scope="col">Customer</th>
                        <th scope="col">Breaches</th>
                        <th scope="col">Credit</th>
                      </tr>
                    </thead>
                    <tbody>
                      {data.contracts.map((c) => (
                        <tr key={c.contract_id}>
                          <th scope="row">
                            {c.customer}
                            <span class="wr-muted"> · {c.tier}</span>
                          </th>
                          <td>{c.breaches.length ? c.breaches.join(", ") : "none"}</td>
                          <td class="wr-num">{chf(c.credit_chf)}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
                {data.ticks.length > 0 && (
                  <ul class="wr-ticks" aria-label="Ticker history">
                    {data.ticks
                      .slice(-5)
                      .reverse()
                      .map((t) => (
                        <li key={`${t.at}-${t.contract_id}`}>
                          {clock(t.at)} {t.customer} +{chf(t.delta_chf)}
                        </li>
                      ))}
                  </ul>
                )}
              </section>
            </div>
          </div>
        </>
      )}
    </div>
  );
}
