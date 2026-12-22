import { useMemo, useState } from "preact/hooks";

import {
  type Activity,
  type ActivityKind,
  type AgentWeek,
  type ArGReport,
  type Shift,
  wfm,
  type WFMSnapshot,
} from "../api/wfm.ts";
import { Section, TableBox } from "../ui.tsx";
import { Chip, ErrorNote } from "../workspace/ui.tsx";

const GRID_START = 7 * 60; // 07:00
const GRID_SPAN = 12 * 60; // 12 hours -> 720 min
const HOURS = [7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18];

const ACTIVITY_LABELS: Record<ActivityKind, string> = {
  on_queue: "On Queue Shift",
  break: "Paid Break (15m)",
  lunch: "Lunch (45m)",
  written: "Written Backoffice",
  training: "Training",
  meeting: "Meeting",
  sick: "Sick / Absence",
  vacation: "Vacation",
};

const ACTIVITY_ORDER: readonly ActivityKind[] = [
  "on_queue",
  "break",
  "lunch",
  "written",
  "training",
  "meeting",
  "sick",
  "vacation",
];

const ARG_RULE_TITLES: Record<string, string> = {
  min_daily_rest_11h: "11h Daily Rest (ArG Art. 15a)",
  max_weekly_hours_42h: "≤ 42h Weekly Cap (ArG Art. 9)",
  mandatory_breaks: "Mandatory Breaks (ArG Art. 15)",
  saturday_rotation: "1-in-3 Saturday Rotation",
};

export function formatMinutes(totalMin: number): string {
  const h = Math.floor(totalMin / 60);
  const m = totalMin % 60;
  return `${String(h).padStart(2, "0")}:${String(m).padStart(2, "0")}`;
}

export interface GanttTabProps {
  snapshot: WFMSnapshot;
  selectedDay: string;
  onMutated: (note: string) => Promise<void>;
}

export function GanttTab({ snapshot, selectedDay, onMutated }: GanttTabProps) {
  const [teamFilter, setTeamFilter] = useState("");
  const [planFilter, setPlanFilter] = useState("");
  const [search, setSearch] = useState("");
  const [openAgentId, setOpenAgentId] = useState<string | null>(null);

  const teamNames = useMemo(() => {
    const m = new Map<string, string>();
    for (const t of snapshot.teams) m.set(t.id, t.name);
    return m;
  }, [snapshot.teams]);

  const planNames = useMemo(() => {
    const m = new Map<string, string>();
    for (const p of snapshot.work_plans) m.set(p.id, p.name);
    return m;
  }, [snapshot.work_plans]);

  const filteredAgents = useMemo(() => {
    const q = search.trim().toLowerCase();
    return snapshot.schedule.agents.filter((a) => {
      if (teamFilter && a.team_id !== teamFilter) return false;
      if (planFilter && a.work_plan_id !== planFilter) return false;
      if (q && !a.name.toLowerCase().includes(q) && !a.agent_id.toLowerCase().includes(q)) return false;
      return true;
    });
  }, [snapshot.schedule.agents, teamFilter, planFilter, search]);

  return (
    <div data-testid="wfm-gantt-tab">
      <Section
        id="wfm-gantt-heading"
        title={`56-agent shift plan & intraday Gantt · ${selectedDay.charAt(0).toUpperCase() + selectedDay.slice(1)}`}
        aside="Click any agent to open the intraday absence and training/meeting block drawer"
      >
        <div class="wfm-filter-bar">
          <div class="wfm-field">
            <label for="wfm-gantt-search">Search agent</label>
            <input
              id="wfm-gantt-search"
              type="search"
              placeholder="Name or ID…"
              value={search}
              onInput={(e) => setSearch((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div class="wfm-field">
            <label for="wfm-gantt-team">Team</label>
            <select
              id="wfm-gantt-team"
              value={teamFilter}
              onChange={(e) => setTeamFilter((e.currentTarget as HTMLSelectElement).value)}
            >
              <option value="">All teams ({snapshot.teams.length})</option>
              {snapshot.teams.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name} ({t.site})
                </option>
              ))}
            </select>
          </div>
          <div class="wfm-field">
            <label for="wfm-gantt-plan">Work plan</label>
            <select
              id="wfm-gantt-plan"
              value={planFilter}
              onChange={(e) => setPlanFilter((e.currentTarget as HTMLSelectElement).value)}
            >
              <option value="">All work plans ({snapshot.work_plans.length})</option>
              {snapshot.work_plans.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </div>
          <p class="wfm-filter-count" role="status">
            Showing {filteredAgents.length} of {snapshot.schedule.agents.length} agents
          </p>
        </div>

        <ul class="wfm-legend" aria-label="Shift activity legend">
          {ACTIVITY_ORDER.map((kind) => (
            <li key={kind}>
              <span class={`wfm-swatch wfm-swatch-act-${kind}`} aria-hidden="true" />
              <span>{ACTIVITY_LABELS[kind]}</span>
            </li>
          ))}
        </ul>

        <div class="wfm-gantt-wrap" role="region" aria-label="Agent shift timeline 07:00 to 19:00" tabIndex={0}>
          <div class="wfm-gantt-head" aria-hidden="true">
            <span>Agent · Rotation · Weekly paid hours</span>
            <div class="wfm-gantt-hours">
              {HOURS.map((h) => (
                <span key={h}>{String(h).padStart(2, "0")}:00</span>
              ))}
            </div>
          </div>
          {filteredAgents.map((agent) => {
            const shift = agent.shifts.find((s) => s.day === selectedDay);
            const expanded = openAgentId === agent.agent_id;
            return (
              <div key={agent.agent_id} class="wfm-gantt-row" data-testid={`gantt-row-${agent.agent_id}`}>
                <button
                  type="button"
                  class="wfm-gantt-agent"
                  aria-expanded={expanded}
                  onClick={() => setOpenAgentId(expanded ? null : agent.agent_id)}
                >
                  <span class="wfm-gantt-name">{agent.name}</span>
                  <span class="wfm-gantt-sub">
                    <span>{teamNames.get(agent.team_id) ?? agent.team_id}</span>
                    <span>·</span>
                    <span>{agent.paid_hours.toFixed(2)}h</span>
                  </span>
                  <span class="wfm-gantt-sub">
                    <span class="wfm-rot-tag">{agent.rotation_label || `W${agent.rotation_week + 1}`}</span>
                    {agent.saturday_allowed && <span class="wfm-rot-tag wfm-rot-sat">Sat Turnus</span>}
                    {shift?.kind === "half_day" && <span class="wfm-rot-tag">Half day</span>}
                    {shift?.absence && <span class="wfm-rot-tag over">{shift.absence}</span>}
                  </span>
                </button>
                <div class="wfm-gantt-track">
                  {shift ? (
                    <ShiftTrack agentName={agent.name} shift={shift} />
                  ) : (
                    <span class="wfm-gantt-off">Day off (not scheduled on {selectedDay})</span>
                  )}
                </div>
                {expanded && (
                  <IntradayDrawer
                    agent={agent}
                    shift={shift}
                    planName={planNames.get(agent.work_plan_id) ?? agent.work_plan_id}
                    selectedDay={selectedDay}
                    onMutated={onMutated}
                    onClose={() => setOpenAgentId(null)}
                  />
                )}
              </div>
            );
          })}
          {filteredAgents.length === 0 && (
            <p class="empty note" role="status">
              No agents match the current filter.
            </p>
          )}
        </div>
      </Section>

      <ArGAuditCard report={snapshot.arg} />
    </div>
  );
}

function ShiftTrack({ agentName, shift }: { agentName: string; shift: Shift }) {
  const summary = shift.absence
    ? `${agentName}: absent (${shift.absence}) ${shift.start}–${shift.end}`
    : `${agentName}: ${shift.start}–${shift.end}, ${shift.activities.length} blocks`;
  return (
    <svg class="wfm-gantt-svg" viewBox={`0 0 ${GRID_SPAN} 28`} preserveAspectRatio="none" role="img" aria-label={summary}>
      {HOURS.map((h) => {
        const x = (h - 7) * 60;
        return <line key={h} class="wfm-gantt-gridline" x1={x} y1={0} x2={x} y2={28} />;
      })}
      {shift.activities.map((act: Activity, i: number) => {
        const x = Math.max(0, act.start_min - GRID_START);
        const w = Math.max(2, act.end_min - act.start_min);
        return (
          <rect
            key={`${act.kind}-${act.start_min}-${i}`}
            class={`wfm-act-${act.kind}`}
            x={x}
            y={4}
            width={w}
            height={20}
            rx={1}
          >
            <title>
              {ACTIVITY_LABELS[act.kind]}: {act.start}–{act.end}
              {act.note ? ` (${act.note})` : ""}
            </title>
          </rect>
        );
      })}
    </svg>
  );
}

function IntradayDrawer({
  agent,
  shift,
  planName,
  selectedDay,
  onMutated,
  onClose,
}: {
  agent: AgentWeek;
  shift: Shift | undefined;
  planName: string;
  selectedDay: string;
  onMutated: (note: string) => Promise<void>;
  onClose: () => void;
}) {
  const [absKind, setAbsKind] = useState<"sick" | "vacation" | "training" | "meeting">("sick");
  const [absReason, setAbsReason] = useState("Reported intraday");
  const [blkKind, setBlkKind] = useState<"training" | "meeting" | "break" | "written" | "on_queue">("training");

  const slotOptions = useMemo(() => {
    const start = shift ? shift.start_min : 8 * 60;
    const end = shift ? shift.end_min : 17 * 60;
    const opts: number[] = [];
    for (let m = start; m <= end; m += 15) opts.push(m);
    return opts;
  }, [shift]);

  const defaultStart = slotOptions[Math.min(4, Math.max(0, slotOptions.length - 3))] ?? 9 * 60;
  const defaultEnd = Math.min(defaultStart + 60, slotOptions[slotOptions.length - 1] ?? 17 * 60);

  const [startMin, setStartMin] = useState(defaultStart);
  const [endMin, setEndMin] = useState(defaultEnd);
  const [note, setNote] = useState("Coaching session");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const submitAbsence = async (event: Event) => {
    event.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await wfm.markAbsence({
        agent_id: agent.agent_id,
        day: selectedDay,
        kind: absKind,
        reason: absReason.trim(),
      });
      await onMutated(`Marked ${agent.name} as ${absKind} on ${selectedDay}. Heatmap & SL% recalculated.`);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  const submitBlock = async (event: Event) => {
    event.preventDefault();
    if (endMin <= startMin) return;
    setBusy(true);
    setError(null);
    try {
      await wfm.addIntradayBlock({
        agent_id: agent.agent_id,
        day: selectedDay,
        start_min: startMin,
        end_min: endMin,
        kind: blkKind,
        note: note.trim(),
      });
      await onMutated(
        `Added ${blkKind} block (${formatMinutes(startMin)}–${formatMinutes(endMin)}) for ${agent.name} on ${selectedDay}.`,
      );
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  const baseId = `drawer-${agent.agent_id}`;
  return (
    <div class="wfm-drawer" data-testid={`intraday-drawer-${agent.agent_id}`}>
      <div class="wfm-hm-detail-head">
        <div>
          <h3>
            Intraday actions · {agent.name} (<code>{agent.agent_id}</code>)
          </h3>
          <p class="muted">
            {planName} · {agent.paid_hours.toFixed(2)}h / {(agent.contract_min / 60).toFixed(1)}h contract · Rest before week{" "}
            {(agent.rest_before_week_min / 60).toFixed(1)}h
          </p>
        </div>
        <button type="button" class="button button-small" onClick={onClose}>
          Close drawer
        </button>
      </div>

      {shift && (
        <ul class="wfm-act-list" aria-label={`Scheduled blocks for ${agent.name}`}>
          {shift.activities.map((a, i) => (
            <li key={`${a.kind}-${a.start_min}-${i}`}>
              <span class={`wfm-swatch wfm-swatch-act-${a.kind}`} aria-hidden="true" />
              <span>
                {a.start}–{a.end} {ACTIVITY_LABELS[a.kind]}
                {a.note ? ` · ${a.note}` : ""}
              </span>
            </li>
          ))}
        </ul>
      )}

      {!shift ? (
        <p class="note muted">This agent has no scheduled shift on {selectedDay}; intraday overrides require a shift.</p>
      ) : (
        <div class="wfm-drawer-grid">
          <form class="wfm-drawer-card" onSubmit={(e) => void submitAbsence(e)}>
            <h4>Mark whole-day absence</h4>
            <div class="form-grid">
              <div>
                <label for={`${baseId}-abs-kind`}>Absence kind</label>
                <select
                  id={`${baseId}-abs-kind`}
                  value={absKind}
                  onChange={(e) =>
                    setAbsKind((e.currentTarget as HTMLSelectElement).value as "sick" | "vacation" | "training" | "meeting")
                  }
                >
                  <option value="sick">Sick</option>
                  <option value="vacation">Vacation</option>
                  <option value="training">Full-day Training</option>
                  <option value="meeting">Full-day Meeting</option>
                </select>
              </div>
              <div class="grow">
                <label for={`${baseId}-abs-reason`}>Reason</label>
                <input
                  id={`${baseId}-abs-reason`}
                  type="text"
                  value={absReason}
                  onInput={(e) => setAbsReason((e.currentTarget as HTMLInputElement).value)}
                />
              </div>
              <div>
                <button type="submit" class="button button-primary" disabled={busy}>
                  Apply absence
                </button>
              </div>
            </div>
          </form>

          <form class="wfm-drawer-card" onSubmit={(e) => void submitBlock(e)}>
            <h4>Add intraday training / meeting block</h4>
            <div class="form-grid">
              <div>
                <label for={`${baseId}-blk-kind`}>Activity</label>
                <select
                  id={`${baseId}-blk-kind`}
                  value={blkKind}
                  onChange={(e) =>
                    setBlkKind(
                      (e.currentTarget as HTMLSelectElement).value as "training" | "meeting" | "break" | "written" | "on_queue",
                    )
                  }
                >
                  <option value="training">Training</option>
                  <option value="meeting">Meeting</option>
                  <option value="written">Written backoffice</option>
                  <option value="break">Extra break</option>
                  <option value="on_queue">Return to queue</option>
                </select>
              </div>
              <div>
                <label for={`${baseId}-blk-start`}>Start</label>
                <select
                  id={`${baseId}-blk-start`}
                  value={startMin}
                  onChange={(e) => setStartMin(Number((e.currentTarget as HTMLSelectElement).value))}
                >
                  {slotOptions.slice(0, -1).map((m) => (
                    <option key={m} value={m}>
                      {formatMinutes(m)}
                    </option>
                  ))}
                </select>
              </div>
              <div>
                <label for={`${baseId}-blk-end`}>End</label>
                <select
                  id={`${baseId}-blk-end`}
                  value={endMin}
                  onChange={(e) => setEndMin(Number((e.currentTarget as HTMLSelectElement).value))}
                >
                  {slotOptions.slice(1).map((m) => (
                    <option key={m} value={m}>
                      {formatMinutes(m)}
                    </option>
                  ))}
                </select>
              </div>
              <div class="grow">
                <label for={`${baseId}-blk-note`}>Note</label>
                <input
                  id={`${baseId}-blk-note`}
                  type="text"
                  value={note}
                  onInput={(e) => setNote((e.currentTarget as HTMLInputElement).value)}
                />
              </div>
              <div>
                <button type="submit" class="button button-primary" disabled={busy || endMin <= startMin || Boolean(shift.absence)}>
                  Add block
                </button>
              </div>
            </div>
          </form>
        </div>
      )}
      <ErrorNote error={error} />
    </div>
  );
}

export function ArGAuditCard({ report, idPrefix = "gantt" }: { report: ArGReport; idPrefix?: string }) {
  const titleId = `wfm-arg-title-${idPrefix}`;
  return (
    <section class="wfm-arg-card" id={`wfm-arg-audit-${idPrefix}`} aria-labelledby={titleId} data-testid={`arg-audit-${idPrefix}`}>
      <div class="wfm-hm-detail-head">
        <div>
          <h2 id={titleId}>Swiss ArG Labour Law Compliance Audit</h2>
          <p class="muted">
            Week {report.week_offset + 1} · {report.checked} statutory checks executed across all 56 agents
          </p>
        </div>
        <Chip tone={report.compliant ? "good" : "bad"}>
          {report.compliant ? "0 violations · ArG compliant" : `${report.violations.length} violations found`}
        </Chip>
      </div>
      <div class="wfm-arg-rules">
        {report.rules.map((rule) => (
          <article key={rule.rule} class="wfm-arg-rule">
            <div class="wfm-arg-rule-head">
              <h3>{ARG_RULE_TITLES[rule.rule] ?? rule.rule}</h3>
              <Chip tone={rule.violations === 0 ? "good" : "bad"}>
                {rule.violations === 0 ? "Pass" : `${rule.violations} fail`}
              </Chip>
            </div>
            <p class="muted">{rule.description}</p>
            <p class="wfm-kpi-sub">
              <strong>{rule.checked}</strong> checks · <strong>{rule.violations}</strong> violations
            </p>
          </article>
        ))}
      </div>
      {report.violations.length > 0 && (
        <TableBox label="Swiss ArG compliance violations">
          <table>
            <caption class="visually-hidden">Detected Swiss labour law violations</caption>
            <thead>
              <tr>
                <th scope="col">Rule</th>
                <th scope="col">Agent</th>
                <th scope="col">Day</th>
                <th scope="col">Detail</th>
              </tr>
            </thead>
            <tbody>
              {report.violations.map((v, i) => (
                <tr key={`${v.rule}-${v.agent_id}-${i}`}>
                  <th scope="row">{v.rule}</th>
                  <td>{v.agent_name}</td>
                  <td>{v.day || "Week"}</td>
                  <td>{v.detail}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableBox>
      )}
    </section>
  );
}
