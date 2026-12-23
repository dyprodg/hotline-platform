import type { ComponentChildren } from "preact";
import { useEffect, useReducer } from "preact/hooks";

import { type Figure, formatCount, formatDuration, formatMoment, formatName, formatPercent, formatScore } from "../format.ts";
import { follow } from "../nav.ts";
import { Section, Stat, TableBox } from "../ui.tsx";
import { Deflection } from "./deflection.tsx";
import { TARGET_LEVEL, TARGET_SECONDS } from "./erlang.ts";
import { MonitoringStrip } from "./monitoring.tsx";
import { intervalTotals, type Queue, type Snapshot } from "./snapshot.ts";
import { type Connection, initialState, reducer, type State } from "./store.ts";
import { connect } from "./stream.ts";
import { GLYPH, heat, rank, type Tone, TONE, TONE_TEXT, worst } from "./thresholds.ts";

export function Wallboard() {
  const [state, dispatch] = useReducer(reducer, initialState);
  useEffect(() => connect(dispatch), []);
  return <WallboardView state={state} monitoring={<MonitoringStrip />} />;
}

const LABELS: Record<Connection, string> = {
  connecting: "Connecting",
  waiting: "Waiting for figures",
  live: "Live",
  reconnecting: "Reconnecting",
  offline: "Offline",
};

function explain({ connection, snapshot }: State): string {
  const kept = snapshot ? "Showing the last figures received." : "There are no figures to show yet.";
  switch (connection) {
    case "live":
      return "";
    case "connecting":
      return "Loading the current figures.";
    case "waiting":
      return "Connected. The platform has not sent any figures yet.";
    case "reconnecting":
      return `Connection lost. ${kept}`;
    case "offline":
      return `The wallboard service cannot be reached. ${kept} It reconnects by itself.`;
  }
}

// The war room: a status strip, four hero panels, the KPI tiles with their
// thresholds, the Erlang panel and the queue table. On a wide screen of at
// least 52rem height everything fits without scrolling (wallboard.css).
export function WallboardView({ state, monitoring }: { state: State; monitoring?: ComponentChildren }) {
  const { connection, snapshot } = state;
  const stale = connection === "reconnecting" || connection === "offline";
  return (
    <div class="wb">
      <header class="wb-head">
        <h1 tabIndex={-1} class="visually-hidden">
          Live wallboard
        </h1>
        <p class={`badge badge-${connection}`} role="status" data-testid="connection">
          <span class="badge-dot" aria-hidden="true" />
          {LABELS[connection]}
        </p>
        {monitoring}
        <p class="page-note" data-testid="connection-note">
          {explain(state)}
        </p>
        <p class="wb-asof">
          As of <time data-testid="as-of">{formatMoment(snapshot?.asOf ?? null)}</time>
        </p>
      </header>
      <Figures snapshot={snapshot} prev={state.prev} stale={stale} />
    </div>
  );
}

/** ● on target, ▲ watch, ■ breach: shape and word, never colour alone. */
function ToneMark({ tone }: { tone: Tone | undefined }) {
  return tone ? (
    <span class="tone" data-tone={tone}>
      <span aria-hidden="true">{GLYPH[tone]}</span> {TONE_TEXT[tone]}
    </span>
  ) : null;
}

/** The change against about five minutes ago: ▲ or ▼, and whether that is good. */
function Trend(props: { now: Figure; then: Figure; better: "up" | "down"; show: (delta: number) => string }) {
  const { now, then } = props;
  if (now == null || then == null) return <span class="trend" />;
  const delta = now - then;
  if (Math.abs(delta) < 1e-9) return <span class="trend">no change in 5 min</span>;
  const up = delta > 0;
  return (
    <span class="trend" data-good={up === (props.better === "up")}>
      <span aria-hidden="true">{up ? "▲" : "▼"}</span> {props.show(delta)} in 5 min
    </span>
  );
}

const signed = (text: string, delta: number) => (delta > 0 ? `+${text}` : `−${text.replace("-", "")}`);
const points = (delta: number) => signed(`${Math.abs(delta * 100).toFixed(1)} pts`, delta);
const count = (delta: number) => signed(formatCount(Math.abs(delta)), delta);

function Tile(props: { label: string; value: string; id: string; tone?: Tone | undefined }) {
  return (
    <div class="tile" data-tone={props.tone}>
      <dt>{props.label}</dt>
      <dd>
        <span class="kpi" data-testid={props.id}>
          {props.value}
        </span>
        <ToneMark tone={props.tone} />
      </dd>
    </div>
  );
}

/** A half ring: the service level against the target mark. */
function Gauge({ level }: { level: Figure }) {
  const share = Math.min(Math.max(level ?? 0, 0), 1);
  const angle = Math.PI * (1 - TARGET_LEVEL);
  const at = (r: number) => `${60 + r * Math.cos(angle)} ${60 - r * Math.sin(angle)}`;
  return (
    <svg class="gauge" viewBox="0 0 120 64" aria-hidden="true">
      <path class="gauge-track" d="M10 60a50 50 0 0 1 100 0" pathLength={100} />
      {level != null && <path class="gauge-arc" d="M10 60a50 50 0 0 1 100 0" pathLength={100} stroke-dasharray={`${share * 100} 100`} />}
      <path class="gauge-target" d={`M${at(41)}L${at(59)}`} />
    </svg>
  );
}

function queueTone(q: Queue): Tone | undefined {
  return worst(q.waiting > 0 ? TONE.waitMs(q.longestWaitMs) : undefined, TONE.serviceLevel(q.today.serviceLevel));
}

function Figures({ snapshot, prev, stale }: { snapshot: Snapshot | null; prev: Snapshot | undefined; stale: boolean }) {
  const queues = (snapshot?.queues ?? [])
    .map((q) => ({ q, tone: queueTone(q) }))
    .sort((a, b) => rank(a.tone) - rank(b.tone) || a.q.id.localeCompare(b.q.id));
  const today = snapshot?.today;
  const sum = (s: Snapshot | null | undefined) => s && s.queues.reduce((n, q) => n + q.waiting, 0);
  const waiting = sum(snapshot);
  const longest = Math.max(0, ...queues.map(({ q }) => q.longestWaitMs));
  const interval = snapshot && intervalTotals(snapshot.queues);
  const level = today?.serviceLevel;
  const levelTone = TONE.serviceLevel(level);
  const waitTone = waiting ? TONE.waitMs(longest) : snapshot ? "ok" : undefined;
  return (
    <div class={stale ? "stale" : ""} data-testid="figures">
      <div class="wb-grid">
        <Section id="now" title="Right now" cls="wb-hero" tone={waitTone}>
          <div class="hero">
            <dl>
              <dt>Contacts waiting</dt>
              <dd class="hero-value kpi" data-testid="waiting">
                {formatCount(waiting)}
              </dd>
            </dl>
            <Trend now={waiting} then={sum(prev)} better="down" show={count} />
            <div class="hero-foot">
              <dl>
                <Stat label="Longest wait" value={formatDuration(waiting ? longest : null)} id="longest-wait" />
              </dl>
              <ToneMark tone={waitTone} />
            </div>
          </div>
        </Section>
        <Section id="level" title="Service level today" cls="wb-hero" tone={levelTone}>
          <div class="hero">
            <dl>
              <dt>Answered within {TARGET_SECONDS}s</dt>
              <dd class="hero-value kpi" data-testid="service-level">
                {formatPercent(level)}
              </dd>
            </dl>
            <Trend now={level} then={prev?.today.serviceLevel} better="up" show={points} />
            <div class="hero-foot">
              <Gauge level={level} />
              <p class="hero-target">
                Target {formatPercent(TARGET_LEVEL)} in {TARGET_SECONDS}s <ToneMark tone={levelTone} />
              </p>
            </div>
          </div>
        </Section>
        <Agents agents={snapshot?.agents} />
        <Section id="interval" title="This quarter hour" cls="wb-interval">
          <dl class="stats stats-stack">
            <Stat label="Offered" value={formatCount(interval?.offered)} id="interval-offered" />
            <Stat label="Answered" value={formatCount(interval?.answered)} id="interval-answered" />
            <Stat label="Abandoned" value={formatCount(interval?.abandoned)} id="interval-abandoned" />
          </dl>
        </Section>
        <Section id="today" title="Today" cls="wb-kpis">
          <dl class="tiles">
            <Tile label="Abandon rate" value={formatPercent(today?.abandonRate)} id="abandon-rate" tone={TONE.abandonRate(today?.abandonRate)} />
            <Tile label="Speed of answer" value={formatDuration(today?.asaMs)} id="asa" tone={TONE.waitMs(today?.asaMs)} />
            <Tile label="Handle time" value={formatDuration(today?.ahtMs)} id="aht" />
            <Tile
              label="Occupancy"
              value={formatPercent(snapshot?.agents.occupancyToday)}
              id="occupancy"
              tone={TONE.occupancy(snapshot?.agents.occupancyToday)}
            />
            <Tile
              label="Solved at first contact"
              value={formatPercent(today?.firstContactResolution)}
              id="fcr"
              tone={TONE.fcr(today?.firstContactResolution)}
            />
            <Tile label="Satisfaction, 1 to 5" value={formatScore(today?.csat)} id="csat" tone={TONE.csat(today?.csat)} />
            <Tile label="Contacts offered" value={formatCount(today?.offered)} id="offered" />
            <Tile label="Contacts answered" value={formatCount(today?.answered)} id="answered" />
          </dl>
        </Section>
        <Section id="queues" title="Queues" cls="wb-queues" aside="Most urgent first">
          <TableBox label="Queue table">
            <table data-testid="queues">
              <thead>
                <tr class="groups">
                  <td />
                  <th colSpan={2} scope="colgroup">
                    Now
                  </th>
                  <th colSpan={2} scope="colgroup">
                    Quarter hour
                  </th>
                  <th colSpan={5} scope="colgroup">
                    Today
                  </th>
                </tr>
                <tr>
                  <th scope="col">Queue</th>
                  <th scope="col">Waiting</th>
                  <th scope="col">Longest</th>
                  <th scope="col">Offered</th>
                  <th scope="col">Service level</th>
                  <th scope="col">Offered</th>
                  <th scope="col">Service level</th>
                  <th scope="col">Abandoned</th>
                  <th scope="col">Speed of answer</th>
                  <th scope="col">Handle time</th>
                </tr>
              </thead>
              <tbody>
                {queues.map(({ q, tone }) => (
                  <tr key={q.id} data-queue={q.id} data-tone={tone}>
                    <th scope="row">
                      {tone && (
                        <span class="glyph" aria-hidden="true">
                          {GLYPH[tone]}
                        </span>
                      )}
                      {formatName(q.id)}
                      {tone && <span class="visually-hidden">, {TONE_TEXT[tone]}</span>}
                    </th>
                    <td class={q.waiting > 0 ? "is-waiting" : ""} data-heat={heat(q.waiting)}>
                      {formatCount(q.waiting)}
                    </td>
                    <td>{formatDuration(q.waiting > 0 ? q.longestWaitMs : null)}</td>
                    <td>{formatCount(q.interval.offered)}</td>
                    <td>{formatPercent(q.interval.serviceLevel)}</td>
                    <td>{formatCount(q.today.offered)}</td>
                    <td>{formatPercent(q.today.serviceLevel)}</td>
                    <td>{formatPercent(q.today.abandonRate)}</td>
                    <td>{formatDuration(q.today.asaMs)}</td>
                    <td>{formatDuration(q.today.ahtMs)}</td>
                  </tr>
                ))}
                {queues.length === 0 && (
                  <tr>
                    <td colSpan={10} class="empty">
                      No queue has had a contact yet.
                    </td>
                  </tr>
                )}
              </tbody>
            </table>
          </TableBox>
        </Section>
        <Deflection snapshot={snapshot} />
      </div>
    </div>
  );
}

const STATES = ["interacting", "idle", "off-queue", "break", "meal"] as const;

function Agents({ agents }: { agents: Snapshot["agents"] | undefined }) {
  const counts = [agents?.interacting, agents?.idle, agents?.offQueue, agents?.onBreak, agents?.meal];
  const labels = ["With a customer", "Free", "Off queue", "On a break", "At lunch"];
  const all = Math.max(agents?.loggedIn ?? 0, 1);
  let x = 0;
  return (
    <Section
      id="agents"
      title="Agents"
      cls="wb-agents"
      aside={<span data-testid="logged-in">{formatCount(agents?.loggedIn)} logged in</span>}
    >
      <svg class="stack" viewBox="0 0 100 10" preserveAspectRatio="none" aria-hidden="true">
        <rect class="stack-track" width="100" height="10" />
        {STATES.map((id, i) => {
          const width = (100 * (counts[i] ?? 0)) / all;
          const rect = <rect key={id} class={`seg seg-${id}`} x={x} width={width} height="10" />;
          x += width;
          return rect;
        })}
      </svg>
      <dl class="bars">
        {STATES.map((id, i) => (
          <div key={id}>
            <dt>
              <span class={`key seg-${id}`} aria-hidden="true" />
              {labels[i]}
            </dt>
            <dd data-testid={`agents-${id}`}>{formatCount(agents ? (counts[i] ?? 0) : null)}</dd>
          </div>
        ))}
      </dl>
      {agents?.loggedIn === 0 && (
        <p class="empty" data-testid="quiet-hint">
          Quiet shift window — trigger live traffic in the{" "}
          <a href="/warroom" onClick={(e) => follow(e, "/warroom")}>
            War Room
          </a>
        </p>
      )}
    </Section>
  );
}
