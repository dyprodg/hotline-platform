// /adherence — Real-time adherence. Agents are named by default; the
// pseudonymize switch shows stable pseudonyms instead. Every agent gets a
// dual-track timeline (plan above, actual below, deviations hatched);
// exceptions are excused with a reason code into the hash-chained journal.
import { useEffect, useMemo, useState } from "preact/hooks";

import {
  type AdherenceException,
  type AdherenceSnapshot,
  type AgentAdherence,
  type ReasonCode,
  rtaApi,
  type Severity,
} from "../api/v4.ts";
import { Chip, ErrorNote, Modal, PageHead, type Tone, useLoad } from "../workspace/ui.tsx";
import "./adherence.css";

const W = 720;
const TRACK = 14;

const SEVERITY_LABEL: Record<Severity, string> = {
  in_adherence: "In adherence",
  late_login: "Late login",
  late_break_return: "Late from break",
  unscheduled_aux: "Unscheduled aux",
  offline_during_shift: "Offline in shift",
  early_logout: "Early logout",
  overtime: "Overtime",
};

const REASON_LABEL: Record<ReasonCode, string> = {
  medical: "Medical",
  technical_issue: "Technical issue",
  coaching_override: "Coaching override",
  emergency_cover: "Emergency cover",
  system_error: "System error",
};

const severityTone = (s: Severity): Tone =>
  s === "in_adherence" ? "good" : s === "overtime" || s === "late_break_return" ? "warn" : "bad";

const pct = (v: number) => `${v.toFixed(1)} %`;

const clock = (iso: string) =>
  new Date(iso).toLocaleTimeString("de-CH", { hour: "2-digit", minute: "2-digit", timeZone: "Europe/Zurich" });

const minutes = (sec: number) => (sec >= 60 ? `${Math.round(sec / 60)} min` : `${sec} s`);

/** Maps an instant to the x coordinate of the timeline. */
export function scaleX(iso: string, start: number, end: number): number {
  const t = Date.parse(iso);
  if (!Number.isFinite(t) || end <= start) return 0;
  return Math.min(W, Math.max(0, ((t - start) / (end - start)) * W));
}

function Timeline({ agent, start, end }: { agent: AgentAdherence; start: number; end: number }) {
  const ticks: number[] = [];
  const hour = 3_600_000;
  for (let t = Math.ceil(start / hour) * hour; t < end; t += hour) ticks.push(t);
  const span = (from: string, to: string) => {
    const x = scaleX(from, start, end);
    return { x, width: Math.max(0.5, scaleX(to, start, end) - x) };
  };
  return (
    <svg
      class="adh-timeline"
      viewBox={`0 0 ${W} ${TRACK * 2 + 22}`}
      preserveAspectRatio="none"
      role="img"
      aria-label={`Plan and actual of ${agent.name}`}
    >
      {agent.timeline.planned.map((p, i) => (
        <rect key={`p${i}`} {...span(p.start, p.end)} y={0} height={TRACK} class={`adh-plan adh-act-${p.activity || "none"}`}>
          <title>{`Plan ${p.activity} ${clock(p.start)}–${clock(p.end)}`}</title>
        </rect>
      ))}
      {agent.timeline.actual.map((a, i) => (
        <rect key={`a${i}`} {...span(a.start, a.end)} y={TRACK + 2} height={TRACK} class={`adh-actual adh-pres-${a.presence}`}>
          <title>{`Actual ${a.presence} ${clock(a.start)}–${clock(a.end)}`}</title>
        </rect>
      ))}
      {agent.timeline.comparison
        .filter((c) => !c.in_adherence)
        .map((c, i) => (
          <rect
            key={`c${i}`}
            {...span(c.start, c.end)}
            y={0}
            height={TRACK * 2 + 2}
            class={c.excused ? "adh-dev adh-dev-excused" : "adh-dev"}
            fill="url(#adh-hatch)"
          >
            <title>{`${SEVERITY_LABEL[c.severity]} ${clock(c.start)}–${clock(c.end)}${c.excused ? " (excused)" : ""}`}</title>
          </rect>
        ))}
      {ticks.map((t) => {
        const x = ((t - start) / (end - start)) * W;
        return (
          <g key={t} class="adh-tick">
            <line x1={x} x2={x} y1={0} y2={TRACK * 2 + 4} />
            <text x={x + 2} y={TRACK * 2 + 18}>
              {clock(new Date(t).toISOString())}
            </text>
          </g>
        );
      })}
    </svg>
  );
}

function ExcuseDialog({
  exception,
  agentName,
  reasons,
  onClose,
  onDone,
}: {
  exception: AdherenceException;
  agentName: string;
  reasons: ReasonCode[];
  onClose: () => void;
  onDone: () => void;
}) {
  const [reason, setReason] = useState<ReasonCode>(reasons[0] ?? "technical_issue");
  const [note, setNote] = useState("");
  const [asAgent, setAsAgent] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const submit = async (e: Event) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      if (asAgent) {
        await rtaApi.requestAdjustment({ agent_id: exception.agent_id, exception_id: exception.id, reason_code: reason, note });
      } else {
        await rtaApi.excuse(exception.id, reason, note);
      }
      onDone();
    } catch (err) {
      setError(err);
      setBusy(false);
    }
  };
  return (
    <Modal title="Excuse exception" id="adh-excuse-title" testId="adh-excuse" onClose={onClose}>
      <form class="adh-form" onSubmit={submit}>
        <p>
          <strong>{agentName}</strong>: {SEVERITY_LABEL[exception.severity]}, {clock(exception.start)}–{clock(exception.end)} (
          {minutes(exception.duration_sec)}). Planned <em>{exception.planned_activity || "no shift"}</em>, actual{" "}
          <em>{exception.actual_presence}</em>.
        </p>
        <label>
          Reason code
          <select value={reason} onChange={(e) => setReason((e.target as HTMLSelectElement).value as ReasonCode)}>
            {reasons.map((r) => (
              <option key={r} value={r}>
                {REASON_LABEL[r] ?? r}
              </option>
            ))}
          </select>
        </label>
        <label>
          Note (journaled)
          <input value={note} maxLength={300} onInput={(e) => setNote((e.target as HTMLInputElement).value)} />
        </label>
        <label class="adh-check">
          <input type="checkbox" checked={asAgent} onChange={() => setAsAgent(!asAgent)} />
          File as the agent's own adjustment request (a supervisor reviews it)
        </label>
        <ErrorNote error={error} />
        <div class="adh-actions">
          <button type="submit" class="button button-primary" disabled={busy}>
            {asAgent ? "Request adjustment" : "Excuse"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function Page() {
  const [pseudo, setPseudo] = useState(false);
  const [hours, setHours] = useState(6);
  const [tick, setTick] = useState(0);
  const [filter, setFilter] = useState<"all" | "out">("all");
  const [excusing, setExcusing] = useState<{ exc: AdherenceException; name: string } | null>(null);
  const snap = useLoad<AdherenceSnapshot>((signal) => rtaApi.snapshot(pseudo, hours, { signal }), [pseudo, hours, tick]);
  const reasons = useLoad((signal) => rtaApi.reasonCodes({ signal }), []);
  const adjustments = useLoad((signal) => rtaApi.adjustments({ signal }), [tick]);
  useEffect(() => {
    const id = setInterval(() => !document.hidden && setTick((n) => n + 1), 20_000);
    return () => clearInterval(id);
  }, []);

  const data = snap.data;
  const start = data ? Date.parse(data.window_start) : 0;
  const end = data ? Date.parse(data.window_end) : 1;
  const agents = useMemo(
    () => (data?.agents ?? []).filter((a) => filter === "all" || a.current_severity !== "in_adherence" || a.exceptions.some((e) => !e.excused)),
    [data, filter],
  );
  const pending = (adjustments.data ?? []).filter((a) => a.status === "pending");
  const nameOf = (id: string) => data?.agents.find((a) => a.agent_id === id)?.name ?? id;

  const review = async (id: string, approve: boolean) => {
    await rtaApi.review(id, approve, approve ? "approved in /adherence" : "rejected in /adherence").catch(() => undefined);
    setTick((n) => n + 1);
  };

  return (
    <div class="adh-shell">
      <PageHead title="Real-time adherence">
        Plan against actual, live from the ACD. Tolerance {data ? `${data.tolerance_sec} s` : "60 s"} before an exception opens.
      </PageHead>

      <div class="adh-toolbar" role="group" aria-label="Adherence view">
        <label class="adh-check">
          <input type="checkbox" checked={pseudo} onChange={() => setPseudo(!pseudo)} data-testid="adh-pseudo" />
          Pseudonymize agents
        </label>
        <span class="adh-mode">{pseudo ? "Pseudonyms (stable, not reversible here)" : "Named (namentlich)"}</span>
        <label>
          Window
          <select value={String(hours)} onChange={(e) => setHours(Number((e.target as HTMLSelectElement).value))}>
            {[2, 4, 6, 8, 12].map((h) => (
              <option key={h} value={String(h)}>
                last {h} h
              </option>
            ))}
          </select>
        </label>
        <label>
          Show
          <select value={filter} onChange={(e) => setFilter((e.target as HTMLSelectElement).value as "all" | "out")}>
            <option value="all">all agents</option>
            <option value="out">with deviations</option>
          </select>
        </label>
        <button type="button" class="button button-small" onClick={() => setTick((n) => n + 1)}>
          Refresh
        </button>
      </div>

      <ErrorNote error={snap.error} />

      {data && (
        <>
          <dl class="adh-kpis">
            <div>
              <dt>Adherence</dt>
              <dd>{pct(data.overall.adherence_pct)}</dd>
            </div>
            <div>
              <dt>Conformance</dt>
              <dd>{pct(data.overall.conformance_pct)}</dd>
            </div>
            <div>
              <dt>Open exceptions</dt>
              <dd>{data.open_exceptions}</dd>
            </div>
            <div>
              <dt>Pending adjustments</dt>
              <dd>{data.pending_adjustments}</dd>
            </div>
          </dl>

          <div class="adh-table-wrap">
            <table class="adh-rollup">
              <caption>By team</caption>
              <thead>
                <tr>
                  <th scope="col">Team</th>
                  <th scope="col">Agents</th>
                  <th scope="col">Adherence</th>
                  <th scope="col">Conformance</th>
                  <th scope="col">Exceptions</th>
                </tr>
              </thead>
              <tbody>
                {data.by_team.map((r) => (
                  <tr key={r.id}>
                    <th scope="row">{r.id}</th>
                    <td>{r.agent_count}</td>
                    <td>{pct(r.metrics.adherence_pct)}</td>
                    <td>{pct(r.metrics.conformance_pct)}</td>
                    <td>
                      {r.exception_count - r.excused_count} open / {r.excused_count} excused
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>

          <svg class="adh-defs" aria-hidden="true" focusable="false" width="0" height="0">
            <defs>
              <pattern id="adh-hatch" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
                <line x1="0" y1="0" x2="0" y2="6" class="adh-hatch-line" />
              </pattern>
            </defs>
          </svg>

          <ul class="adh-legend" aria-label="Legend">
            <li>
              <span class="adh-swatch adh-act-on_queue" /> On queue
            </li>
            <li>
              <span class="adh-swatch adh-act-break" /> Break / meal
            </li>
            <li>
              <span class="adh-swatch adh-act-training" /> Training / meeting
            </li>
            <li>
              <span class="adh-swatch adh-pres-OFFLINE" /> Offline
            </li>
            <li>
              <span class="adh-swatch adh-swatch-dev" /> Out of adherence
            </li>
          </ul>

          <ol class="adh-agents">
            {agents.map((a) => {
              const open = a.exceptions.filter((e) => !e.excused);
              return (
                <li key={a.agent_id} class="adh-agent" data-testid="adh-agent">
                  <div class="adh-agent-head">
                    <strong>{a.name}</strong>
                    <span class="adh-muted">
                      {a.team_id} · {a.planning_group_id}
                    </span>
                    <Chip tone={severityTone(a.current_severity)}>{SEVERITY_LABEL[a.current_severity]}</Chip>
                    <span class="adh-num">Adh. {pct(a.metrics.adherence_pct)}</span>
                    <span class="adh-num">Conf. {pct(a.metrics.conformance_pct)}</span>
                  </div>
                  <Timeline agent={a} start={start} end={end} />
                  {open.length > 0 && (
                    <ul class="adh-exceptions">
                      {open.slice(-4).map((e) => (
                        <li key={e.id}>
                          <span>
                            {SEVERITY_LABEL[e.severity]} {clock(e.start)}–{clock(e.end)} ({minutes(e.duration_sec)})
                          </span>
                          <button
                            type="button"
                            class="button button-small"
                            onClick={() => setExcusing({ exc: e, name: a.name })}
                            aria-label={`Excuse ${SEVERITY_LABEL[e.severity]} of ${a.name} at ${clock(e.start)}`}
                          >
                            Excuse…
                          </button>
                        </li>
                      ))}
                    </ul>
                  )}
                </li>
              );
            })}
          </ol>
        </>
      )}

      <section class="adh-adjust" aria-labelledby="adh-adjust-title">
        <h2 id="adh-adjust-title">Adjustment requests</h2>
        {pending.length === 0 ? (
          <p class="adh-muted">No pending requests.</p>
        ) : (
          <ul>
            {pending.map((r) => (
              <li key={r.id}>
                <span>
                  {nameOf(r.agent_id)}: {REASON_LABEL[r.reason_code] ?? r.reason_code}
                  {r.note ? ` — ${r.note}` : ""}
                </span>
                <button type="button" class="button button-small" onClick={() => review(r.id, true)}>
                  Approve
                </button>
                <button type="button" class="button button-small" onClick={() => review(r.id, false)}>
                  Reject
                </button>
              </li>
            ))}
          </ul>
        )}
      </section>

      {excusing && (
        <ExcuseDialog
          exception={excusing.exc}
          agentName={excusing.name}
          reasons={reasons.data ?? ["technical_issue"]}
          onClose={() => setExcusing(null)}
          onDone={() => {
            setExcusing(null);
            setTick((n) => n + 1);
          }}
        />
      )}
    </div>
  );
}
