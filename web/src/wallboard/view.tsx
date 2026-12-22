import type { ComponentChildren } from "preact";
import { useEffect, useReducer } from "preact/hooks";

import { formatCount, formatDuration, formatMoment, formatName, formatPercent, formatScore } from "../format.ts";
import { Section, Stat, TableBox } from "../ui.tsx";
import { Deflection } from "./deflection.tsx";
import { MonitoringStrip } from "./monitoring.tsx";
import { intervalTotals, type Snapshot } from "./snapshot.ts";
import { type Connection, initialState, reducer, type State } from "./store.ts";
import { connect } from "./stream.ts";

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

export function WallboardView({ state, monitoring }: { state: State; monitoring?: ComponentChildren }) {
  const { connection, snapshot } = state;
  const stale = connection === "reconnecting" || connection === "offline";
  return (
    <>
      <header class="page-head">
        <h1 tabIndex={-1}>Live wallboard</h1>
        <div class="page-meta">
          <p class={`badge badge-${connection}`} role="status" data-testid="connection">
            <span class="badge-dot" aria-hidden="true" />
            {LABELS[connection]}
          </p>
          <p>
            As of <time data-testid="as-of">{formatMoment(snapshot?.asOf ?? null)}</time>
          </p>
        </div>
        <p class="page-note" data-testid="connection-note">
          {explain(state)}
        </p>
      </header>
      {monitoring}
      <Figures snapshot={snapshot} stale={stale} />
    </>
  );
}

function Figures({ snapshot, stale }: { snapshot: Snapshot | null; stale: boolean }) {
  const queues = snapshot?.queues ?? [];
  const today = snapshot?.today;
  const waiting = snapshot && queues.reduce((n, q) => n + q.waiting, 0);
  const longest = Math.max(0, ...queues.map((q) => q.longestWaitMs));
  const interval = snapshot && intervalTotals(queues);
  return (
    <div class={stale ? "stale" : ""} data-testid="figures">
      <div class="columns">
        <Section id="now" title="Right now">
          <dl class="hero">
            <div>
              <dt>Contacts waiting</dt>
              <dd class="hero-value" data-testid="waiting">
                {formatCount(waiting)}
              </dd>
            </div>
            <Stat label="Longest wait" value={formatDuration(waiting ? longest : null)} id="longest-wait" />
          </dl>
        </Section>
        <Agents agents={snapshot?.agents} />
        <Section id="interval" title="This quarter hour">
          <dl class="stats stats-stack">
            <Stat label="Offered" value={formatCount(interval?.offered)} id="interval-offered" />
            <Stat label="Answered" value={formatCount(interval?.answered)} id="interval-answered" />
            <Stat label="Abandoned" value={formatCount(interval?.abandoned)} id="interval-abandoned" />
          </dl>
        </Section>
      </div>
      <Section id="today" title="Today">
        <dl class="stats">
          <Stat label="Service level" value={formatPercent(today?.serviceLevel)} id="service-level" />
          <Stat label="Abandon rate" value={formatPercent(today?.abandonRate)} id="abandon-rate" />
          <Stat label="Speed of answer" value={formatDuration(today?.asaMs)} id="asa" />
          <Stat label="Handle time" value={formatDuration(today?.ahtMs)} id="aht" />
          <Stat label="Occupancy" value={formatPercent(snapshot?.agents.occupancyToday)} id="occupancy" />
          <Stat label="Solved at first contact" value={formatPercent(today?.firstContactResolution)} id="fcr" />
          <Stat label="Satisfaction, 1 to 5" value={formatScore(today?.csat)} id="csat" />
          <Stat label="Contacts offered" value={formatCount(today?.offered)} id="offered" />
        </dl>
      </Section>
      <Deflection snapshot={snapshot} />
      <Section id="queues" title="Queues">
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
              {queues.map((q) => (
                <tr key={q.id} data-queue={q.id}>
                  <th scope="row">{formatName(q.id)}</th>
                  <td class={q.waiting > 0 ? "is-waiting" : ""}>{formatCount(q.waiting)}</td>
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
    </div>
  );
}

function Agents({ agents }: { agents: Snapshot["agents"] | undefined }) {
  const rows: [id: string, label: string, count: number | undefined][] = [
    ["interacting", "With a customer", agents?.interacting],
    ["idle", "Free", agents?.idle],
    ["off-queue", "Off queue", agents?.offQueue],
    ["break", "On a break", agents?.onBreak],
    ["meal", "At lunch", agents?.meal],
  ];
  const all = Math.max(agents?.loggedIn ?? 0, 1);
  return (
    <Section
      id="agents"
      title="Agents"
      aside={<span data-testid="logged-in">{formatCount(agents?.loggedIn)} logged in</span>}
    >
      <dl class="bars">
        {rows.map(([id, label, n = 0]) => (
          <div key={id}>
            <dt>{label}</dt>
            <dd>
              <span data-testid={`agents-${id}`}>{formatCount(agents ? n : null)}</span>
              <svg class="bar" aria-hidden="true" width="100%" height="6">
                <rect class="bar-track" width="100%" height="6" rx="3" />
                <rect class="bar-fill" width={`${(100 * n) / all}%`} height="6" rx="3" />
              </svg>
            </dd>
          </div>
        ))}
      </dl>
    </Section>
  );
}
