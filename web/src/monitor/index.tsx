// /monitor — Live Ops: routing tree, agent board, supervisor commands with
// an Erlang-C dry-run preview, interaction inspector (synthetic All-IP SIP
// signalling) and chaos quick-triggers. Fed by the ops SSE stream.
import { useEffect, useReducer, useState } from "preact/hooks";

import type { Command, CommandResult, Presence } from "../api/ops.ts";
import { connectOpsStream } from "../api/ops.ts";
import { acdApi, type ChaosRequest, type InteractionTrace, type OpsSnapshot } from "../api/v4.ts";
import { Chip, ErrorNote, Modal, PageHead, type Tone } from "../workspace/ui.tsx";
import "./monitor.css";
import { EMPTY, fmtWait, fromSnapshot, type MonState, reduce, siteOf } from "./state.ts";
import { RoutingTree } from "./tree.tsx";

type Action = { snap: OpsSnapshot } | { batch: Parameters<typeof reduce>[1] } | { poll: OpsSnapshot };

function reducer(s: MonState, a: Action): MonState {
  if ("snap" in a) return fromSnapshot(s, a.snap);
  if ("batch" in a) return reduce(s, a.batch);
  // A poll refreshes sites and KPIs; it replaces everything only before the stream answered.
  return s.seq === 0 ? fromSnapshot(s, a.poll) : { ...s, sites: a.poll.sites, kpis: a.poll.queue_kpis, agentSites: a.poll.agent_sites ?? s.agentSites };
}

const PRESENCES: Presence[] = ["ON_QUEUE", "BREAK", "MEAL", "TRAINING", "MEETING", "OFF_QUEUE"];

const routingTone = (r: string): Tone =>
  r === "IDLE" ? "good" : r === "INTERACTING" || r === "ALERTING" ? "warn" : r === "NOT_RESPONDING" ? "bad" : "neutral";

const SIP_KEYS = [
  "sip.call_id",
  "sip.ani",
  "sip.dnis",
  "sip.trunk",
  "sip.codec",
  "sip.final",
  "sip.q850",
  "sip.reason",
  "sip.mos",
  "site",
  "lang.requested",
  "lang.routed",
  "spill.path",
  "wrapup.code",
  "patience_sec",
] as const;

function useNow(ms: number): number {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    const t = setInterval(() => setNow(Date.now()), ms);
    return () => clearInterval(t);
  }, [ms]);
  return now;
}

function useReducedMotion(): boolean {
  const q = typeof window !== "undefined" && typeof window.matchMedia === "function" ? window.matchMedia("(prefers-reduced-motion: reduce)") : null;
  const [reduced, setReduced] = useState(q?.matches ?? false);
  useEffect(() => {
    if (!q) return;
    const on = () => setReduced(q.matches);
    q.addEventListener?.("change", on);
    return () => q.removeEventListener?.("change", on);
  }, []);
  return reduced;
}

function since(iso: string, now: number): string {
  const t = Date.parse(iso);
  return Number.isFinite(t) ? fmtWait(Math.max(0, now - t)) : "–";
}

export function Page() {
  const [state, dispatch] = useReducer(reducer, EMPTY);
  const [view, setView] = useState<"tree" | "table">("tree");
  const [selected, setSelected] = useState<string[]>([]);
  const [error, setError] = useState<unknown>(null);
  const [preview, setPreview] = useState<{ cmd: Command; result: CommandResult } | null>(null);
  const [notice, setNotice] = useState("");
  const [inspect, setInspect] = useState<InteractionTrace | null>(null);
  const [presence, setPresence] = useState<Presence>("BREAK");
  const [queue, setQueue] = useState("");
  const now = useNow(1000);
  const reduced = useReducedMotion();

  useEffect(() => {
    const stream = connectOpsStream({
      onSnapshot: (snap) => dispatch({ snap: snap as OpsSnapshot }),
      onDelta: (batch) => dispatch({ batch }),
    });
    const abort = new AbortController();
    const poll = () =>
      acdApi.snapshot({ signal: abort.signal }).then(
        (poll) => dispatch({ poll }),
        (e: unknown) => !abort.signal.aborted && setError(e),
      );
    void poll();
    const t = setInterval(poll, 10_000);
    return () => {
      stream.close();
      abort.abort();
      clearInterval(t);
    };
  }, []);

  const agents = Object.values(state.agents).sort((a, b) => a.name.localeCompare(b.name));
  const queues = Object.keys(state.queues).sort();
  const contacts = Object.values(state.interactions).sort((a, b) => a.enqueued_at.localeCompare(b.enqueued_at));
  const alerts = Object.values(state.alerts).filter((a) => a.active);

  const run = async (cmd: Command, dry: boolean) => {
    setError(null);
    try {
      const result = await acdApi.command(cmd, dry);
      if (dry) setPreview({ cmd, result });
      else {
        setPreview(null);
        const rej = result.rejected?.length ? `, rejected: ${result.rejected.map((r) => `${r.id} (${r.message})`).join("; ")}` : "";
        setNotice(`Applied ${cmd.type} to ${result.applied.length}${rej}`);
      }
    } catch (e) {
      setError(e);
    }
  };
  const chaos = async (body: ChaosRequest, label: string) => {
    setError(null);
    try {
      const res = await acdApi.chaos(body);
      dispatch({ poll: { ...(await acdApi.snapshot()), sites: res.sites } });
      setNotice(label);
    } catch (e) {
      setError(e);
    }
  };
  const open = async (id: string) => {
    try {
      setInspect(await acdApi.trace(id));
    } catch (e) {
      setError(e);
    }
  };
  const toggle = (id: string) => setSelected((s) => (s.includes(id) ? s.filter((x) => x !== id) : [...s, id]));

  return (
    <div class="mon-shell">
      <PageHead title="Live operations">
        Ring-Routing in real time: queues, sites and agents. Signalling is synthetic All-IP SIP; no real telephony.
      </PageHead>
      {alerts.map((a) => (
        <p key={a.id} class="mon-alert" role="status">
          Alert: {a.why}
        </p>
      ))}
      <ErrorNote error={error} />
      {notice && (
        <p class="mon-notice" role="status">
          {notice}
        </p>
      )}

      <section class="mon-kpis" aria-label="Queue KPIs">
        {state.kpis.map((k) => (
          <div key={k.vq} class="mon-kpi">
            <strong>{k.vq.replace(/^VQ_/, "")}</strong>
            <span>
              {k.offered} offered · {k.answered} answered · {k.abandoned} abandoned
            </span>
            <span>
              Abandon {k.abandon_rate_pct.toFixed(1)}% · SL {k.sl_pct.toFixed(1)}%
            </span>
          </div>
        ))}
      </section>

      <section class="mon-panel" aria-labelledby="mon-chaos">
        <h2 id="mon-chaos">Chaos quick-trigger</h2>
        <div class="mon-actions">
          {state.sites.map((s) => (
            <button
              key={s.id}
              type="button"
              class="button button-small"
              onClick={() => chaos({ action: s.up ? "site_down" : "site_up", site: s.id }, `Site ${s.name} ${s.up ? "down" : "up"}`)}
            >
              {`Site ${s.name} ${s.up ? "down" : "up"}`}
            </button>
          ))}
          <button
            type="button"
            class="button button-small"
            onClick={() => chaos({ action: "surge", vq: "VQ_FIBER_TECH_DE", factor: 3, burst: 12 }, "Fibre outage surge started")}
          >
            Fibre outage surge
          </button>
          <button type="button" class="button button-small" onClick={() => chaos({ action: "calm" }, "Demand back to normal")}>
            Calm
          </button>
        </div>
      </section>

      <section class="mon-panel" aria-labelledby="mon-tree-h">
        <div class="mon-head">
          <h2 id="mon-tree-h">Routing tree</h2>
          <button type="button" class="button button-small" onClick={() => setView(view === "tree" ? "table" : "tree")}>
            {view === "tree" ? "Show as table" : "Show as tree"}
          </button>
        </div>
        {view === "tree" ? (
          <RoutingTree state={state} motion={!reduced} onAgent={toggle} />
        ) : (
          <table class="mon-table">
            <caption>Queues</caption>
            <thead>
              <tr>
                <th scope="col">Queue</th>
                <th scope="col">Waiting</th>
                <th scope="col">Longest wait</th>
                <th scope="col">SL</th>
                <th scope="col">Emergency</th>
              </tr>
            </thead>
            <tbody>
              {queues.map((id) => {
                const q = state.queues[id];
                if (!q) return null;
                return (
                  <tr key={id}>
                    <td>{id}</td>
                    <td>{q.waiting}</td>
                    <td>{fmtWait(q.longest_wait_ms)}</td>
                    <td>{q.sl_pct.toFixed(1)}%</td>
                    <td>{q.emergency ? "active" : "–"}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </section>

      <section class="mon-panel" aria-labelledby="mon-board">
        <h2 id="mon-board">Agent board</h2>
        {selected.length > 0 && (
          <div class="mon-bulk" role="toolbar" aria-label="Supervisor commands">
            <span>{selected.length} selected</span>
            <label>
              Presence{" "}
              <select value={presence} onChange={(e) => setPresence((e.target as HTMLSelectElement).value as Presence)}>
                {PRESENCES.map((p) => (
                  <option key={p} value={p}>
                    {p}
                  </option>
                ))}
              </select>
            </label>
            <button
              type="button"
              class="button button-small"
              onClick={() => run({ type: "agent.set_presence", agent_ids: selected, args: { presence } }, true)}
            >
              Preview impact
            </button>
            <label>
              Queue{" "}
              <select value={queue} onChange={(e) => setQueue((e.target as HTMLSelectElement).value)}>
                <option value="">choose…</option>
                {queues.map((q) => (
                  <option key={q} value={q}>
                    {q}
                  </option>
                ))}
              </select>
            </label>
            <button
              type="button"
              class="button button-small"
              disabled={!queue}
              onClick={() => run({ type: "agent.queue_assign", agent_ids: selected, args: { vq_id: queue } }, true)}
            >
              Preview assign
            </button>
            <button
              type="button"
              class="button button-small"
              disabled={!queue}
              onClick={() => run({ type: "agent.queue_remove", agent_ids: selected, args: { vq_id: queue } }, true)}
            >
              Preview remove
            </button>
            <button
              type="button"
              class="button button-small"
              onClick={() => {
                if (window.confirm(`Force logoff ${selected.length} agent(s)? Live contacts go back to the queue.`)) {
                  void run({ type: "agent.force_logoff", agent_ids: selected }, false);
                }
              }}
            >
              Force logoff
            </button>
          </div>
        )}
        <table class="mon-table" data-testid="mon-board">
          <caption>Agents (named)</caption>
          <thead>
            <tr>
              <th scope="col">Select</th>
              <th scope="col">Name</th>
              <th scope="col">Team</th>
              <th scope="col">Site</th>
              <th scope="col">Presence</th>
              <th scope="col">Routing</th>
              <th scope="col">Since</th>
              <th scope="col">Queues</th>
              <th scope="col">Contact</th>
            </tr>
          </thead>
          <tbody>
            {agents.map((a) => (
              <tr key={a.id} class={selected.includes(a.id) ? "mon-sel" : ""}>
                <td>
                  <input type="checkbox" aria-label={`Select ${a.name}`} checked={selected.includes(a.id)} onChange={() => toggle(a.id)} />
                </td>
                <td>{a.name}</td>
                <td>{a.team_id}</td>
                <td>{siteOf(a.id, state.agentSites).replace("site_", "").toUpperCase()}</td>
                <td>{a.presence}</td>
                <td>
                  <Chip tone={routingTone(a.routing)}>{a.routing}</Chip>
                </td>
                <td>{since(a.since, now)}</td>
                <td>{a.queues.length}</td>
                <td>
                  {a.interactions[0] ? (
                    <button type="button" class="button button-small" onClick={() => open(a.interactions[0] ?? "")}>
                      {a.interactions[0]}
                    </button>
                  ) : (
                    "–"
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </section>

      <section class="mon-panel" aria-labelledby="mon-contacts">
        <h2 id="mon-contacts">Waiting and live contacts</h2>
        <table class="mon-table">
          <caption>{contacts.length} contacts</caption>
          <thead>
            <tr>
              <th scope="col">ID</th>
              <th scope="col">Queue</th>
              <th scope="col">Channel</th>
              <th scope="col">Language</th>
              <th scope="col">State</th>
              <th scope="col">Ring</th>
              <th scope="col">Waiting</th>
            </tr>
          </thead>
          <tbody>
            {contacts.slice(0, 40).map((ix) => (
              <tr key={ix.id}>
                <td>
                  <button type="button" class="button button-small" onClick={() => open(ix.id)}>
                    {ix.id}
                  </button>
                </td>
                <td>{ix.vq_id}</td>
                <td>{ix.channel}</td>
                <td>{ix.language}</td>
                <td>{ix.state}</td>
                <td>R{ix.ring}</td>
                <td>{since(ix.enqueued_at, now)}</td>
              </tr>
            ))}
          </tbody>
        </table>
        <ul class="mon-recent" aria-label="Recent endings">
          {state.recent.map((r, i) => (
            <li key={`${r.id}-${r.kind}-${i}`} class={`mon-recent-${r.kind}`}>
              {r.id} · {r.vq.replace(/^VQ_/, "")} · {r.text}
            </li>
          ))}
        </ul>
      </section>

      {preview && (
        <Modal title="Erlang-C dry run" id="mon-dry" testId="mon-dry" onClose={() => setPreview(null)}>
          <p>
            {preview.cmd.type} on {preview.result.applied.length} target(s). Nothing changes until you apply.
          </p>
          {preview.result.rejected?.map((r) => (
            <p key={r.id} class="error">
              {r.id}: {r.message}
            </p>
          ))}
          <table class="mon-table">
            <caption>Projected service level per queue</caption>
            <thead>
              <tr>
                <th scope="col">Queue</th>
                <th scope="col">SL before</th>
                <th scope="col">SL after</th>
                <th scope="col">Δ</th>
                <th scope="col">EWT before</th>
                <th scope="col">EWT after</th>
              </tr>
            </thead>
            <tbody>
              {(preview.result.impact?.queues ?? []).map((q) => (
                <tr key={q.vq_id}>
                  <td>{q.vq_id}</td>
                  <td>{q.before_sl_pct.toFixed(1)}%</td>
                  <td>{q.after_sl_pct.toFixed(1)}%</td>
                  <td class={q.delta_sl_pct < 0 ? "mon-neg" : "mon-pos"}>
                    {q.delta_sl_pct > 0 ? "+" : ""}
                    {q.delta_sl_pct.toFixed(1)}
                  </td>
                  <td>{q.before_ewt_sec} s</td>
                  <td>{q.after_ewt_sec} s</td>
                </tr>
              ))}
            </tbody>
          </table>
          <button type="button" class="button button-primary" onClick={() => run({ ...preview.cmd }, false)}>
            Apply
          </button>
        </Modal>
      )}

      {inspect && (
        <Modal title={`Contact ${inspect.interaction.id}`} id="mon-inspect" wide onClose={() => setInspect(null)}>
          <h3>All-IP SIP (synthetic)</h3>
          <dl class="mon-dl">
            {SIP_KEYS.filter((k) => inspect.interaction.attributes?.[k]).map((k) => (
              <div key={k}>
                <dt>{k}</dt>
                <dd>{inspect.interaction.attributes?.[k]}</dd>
              </div>
            ))}
          </dl>
          <h3>Routing decisions</h3>
          <ol class="mon-trace">
            {inspect.trace.map((d, i) => (
              <li key={i} class={d.accepted ? "mon-ok" : ""}>
                R{d.ring} {d.agent_id ? `${d.agent_id} ` : ""}
                {d.accepted ? "✓ " : ""}
                {d.reason}
              </li>
            ))}
          </ol>
        </Modal>
      )}
    </div>
  );
}
