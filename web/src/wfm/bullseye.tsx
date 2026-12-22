import { useEffect, useMemo, useState } from "preact/hooks";

import {
  type BullseyeRing,
  type RoutingSimRequest,
  type RoutingSimResult,
  type VirtualQueue,
  type VirtualQueuePatch,
  wfm,
  type WFMSnapshot,
} from "../api/wfm.ts";
import { formatCount } from "../format.ts";
import { Section } from "../ui.tsx";
import { Chip, ErrorNote } from "../workspace/ui.tsx";

const TIMES = (() => {
  const out: string[] = [];
  for (let m = 7 * 60; m < 19 * 60; m += 15) {
    out.push(`${String(Math.floor(m / 60)).padStart(2, "0")}:${String(m % 60).padStart(2, "0")}`);
  }
  return out;
})();

const DAY_LABELS: Record<string, string> = {
  monday: "Monday",
  tuesday: "Tuesday",
  wednesday: "Wednesday",
  thursday: "Thursday",
  friday: "Friday",
  saturday: "Saturday",
};

export interface BullseyeTabProps {
  snapshot: WFMSnapshot;
  selectedDay: string;
  onMutated: (note: string) => Promise<void>;
}

export function BullseyeTab({ snapshot, selectedDay, onMutated }: BullseyeTabProps) {
  const [editingVQ, setEditingVQ] = useState<string | null>(null);

  // Simulator controls
  const [simVQ, setSimVQ] = useState(snapshot.virtual_queues[0]?.id ?? "VQ_FIBER_TECH_DE");
  const [simDay, setSimDay] = useState(selectedDay);
  const [simTime, setSimTime] = useState("09:30");
  const [busyPct, setBusyPct] = useState(40);
  const [extraSkill, setExtraSkill] = useState("");
  const [simLoading, setSimLoading] = useState(false);
  const [simError, setSimError] = useState<unknown>(null);
  const [simResult, setSimResult] = useState<RoutingSimResult | null>(null);

  useEffect(() => {
    setSimDay(selectedDay);
  }, [selectedDay]);

  const skillNames = useMemo(() => {
    const m = new Map<string, string>();
    for (const s of snapshot.skills) m.set(s.id, s.name);
    return m;
  }, [snapshot.skills]);

  const runSimulation = async (event: Event) => {
    event.preventDefault();
    setSimLoading(true);
    setSimError(null);
    const req: RoutingSimRequest = {
      vq_id: simVQ,
      day: simDay,
      time: simTime,
      week_offset: snapshot.week_offset,
      busy_rate: busyPct / 100,
    };
    if (extraSkill) req.extra_skills = [extraSkill];
    try {
      setSimResult(await wfm.simulateRouting(req));
    } catch (err) {
      setSimError(err);
    } finally {
      setSimLoading(false);
    }
  };

  return (
    <div data-testid="wfm-bullseye-tab">
      <Section
        id="wfm-sim-heading"
        title="Live Bullseye 3-ring routing simulator"
        aside="Simulate a single contact at any time of the week against the active schedule, absences and skills"
      >
        <div class="wfm-sim-box">
          <form class="form-grid" onSubmit={(e) => void runSimulation(e)} data-testid="routing-sim-form">
            <div>
              <label for="sim-vq">Virtual queue</label>
              <select
                id="sim-vq"
                value={simVQ}
                onChange={(e) => setSimVQ((e.currentTarget as HTMLSelectElement).value)}
              >
                {snapshot.virtual_queues.map((q) => (
                  <option key={q.id} value={q.id}>
                    {q.name} ({q.id})
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label for="sim-day">Day</label>
              <select
                id="sim-day"
                value={simDay}
                onChange={(e) => setSimDay((e.currentTarget as HTMLSelectElement).value)}
              >
                {snapshot.days.map((d) => (
                  <option key={d} value={d}>
                    {DAY_LABELS[d] ?? d}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label for="sim-time">Time</label>
              <select
                id="sim-time"
                value={simTime}
                onChange={(e) => setSimTime((e.currentTarget as HTMLSelectElement).value)}
              >
                {TIMES.map((t) => (
                  <option key={t} value={t}>
                    {t}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label for="sim-busy">Busy rate ({busyPct}%)</label>
              <div class="wfm-range-wrap">
                <input
                  id="sim-busy"
                  type="range"
                  min={0}
                  max={95}
                  step={5}
                  value={busyPct}
                  onInput={(e) => setBusyPct(Number((e.currentTarget as HTMLInputElement).value))}
                />
              </div>
            </div>
            <div>
              <label for="sim-extra">Extra skill (optional)</label>
              <select
                id="sim-extra"
                value={extraSkill}
                onChange={(e) => setExtraSkill((e.currentTarget as HTMLSelectElement).value)}
              >
                <option value="">None</option>
                {snapshot.skills.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name} ({s.id})
                  </option>
                ))}
              </select>
            </div>
            <div>
              <button type="submit" class="button button-primary" disabled={simLoading}>
                {simLoading ? "Simulating…" : "Simulate Contact Routing"}
              </button>
            </div>
          </form>

          <ErrorNote error={simError} />

          {simResult && (
            <div class="wfm-sim-result" aria-live="polite" data-testid="routing-sim-result">
              <div class={`wfm-sim-outcome${simResult.routed ? "" : " is-unrouted"}`}>
                <div>
                  <strong>{simResult.routed ? "Contact Routed" : "Not Routed"}</strong>
                  <p>{simResult.reason}</p>
                </div>
                <div>
                  {simResult.selected_agent && (
                    <p>
                      Winner: <strong>{simResult.selected_agent.name}</strong> ({simResult.selected_agent.team_id}) · Score{" "}
                      <strong>{simResult.selected_agent.score}</strong> · Wait{" "}
                      <strong>{simResult.estimated_wait_sec}s</strong>
                    </p>
                  )}
                  <p class="wfm-kpi-sub">
                    Pool at {simResult.request.time}: {simResult.on_queue_agents} on-queue ({simResult.busy_agents} busy,{" "}
                    {Math.max(0, simResult.on_queue_agents - simResult.busy_agents)} idle)
                    {simResult.overflowed_to_vq ? ` · Overflowed to ${simResult.overflowed_to_vq}` : ""}
                  </p>
                </div>
              </div>

              {simResult.selected_agent && simResult.selected_agent.skills.length > 0 && (
                <p class="note">
                  Winning agent proficiencies:{" "}
                  {simResult.selected_agent.skills.map((sk) => (
                    <span key={sk.skill_id} class="tag">
                      {skillNames.get(sk.skill_id) ?? sk.skill_id} · L{sk.proficiency}
                    </span>
                  ))}
                </p>
              )}

              <ol class="wfm-trace-steps" aria-label="Step-by-step Bullseye ring trace">
                {simResult.rings.map((step, i) => {
                  const busyMatched = Math.max(0, step.matched_agents - step.idle_agents);
                  return (
                    <li
                      key={`${step.vq_id}-${step.ring}-${i}`}
                      class={`wfm-trace-step${step.selected ? " is-selected" : ""}${step.overflow ? " is-overflow" : ""}`}
                    >
                      <div class="wfm-arg-rule-head">
                        <strong>
                          Ring {step.ring}
                          {step.overflow ? ` · Overflow (${step.vq_id})` : ""}
                        </strong>
                        <Chip tone={step.selected ? "good" : step.overflow ? "warn" : "neutral"}>
                          {step.selected ? "Selected" : "Skipped"}
                        </Chip>
                      </div>
                      <p class="muted">
                        Window {step.from_sec}s–{step.to_sec > 0 ? `${step.to_sec}s` : "∞"} · Min prof. {step.min_proficiency}
                      </p>
                      <p class="wfm-kpi-sub">
                        Skills: {step.required_skills.map((id) => skillNames.get(id) ?? id).join(", ")}
                      </p>
                      <p class="wfm-kpi-sub">
                        Eligible: <strong>{step.matched_agents}</strong> ({step.idle_agents} idle · {busyMatched} busy) · Wait +
                        {step.wait_added_sec}s
                      </p>
                      {step.skipped_reason && <p class="muted">{step.skipped_reason}</p>}
                    </li>
                  );
                })}
              </ol>
            </div>
          )}
        </div>
      </Section>

      <Section
        id="wfm-vq-heading"
        title={`Virtual queues & 3-ring Bullseye configurator (${snapshot.virtual_queues.length} queues)`}
        aside="Edit SLA target, priority, AHT, ring proficiency or Ring 3 overflow queue inline"
      >
        <div class="wfm-vq-grid">
          {snapshot.virtual_queues.map((vq) => (
            <VQCard
              key={vq.id}
              vq={vq}
              allVQs={snapshot.virtual_queues}
              skillNames={skillNames}
              editing={editingVQ === vq.id}
              onToggleEdit={() => setEditingVQ(editingVQ === vq.id ? null : vq.id)}
              onMutated={onMutated}
            />
          ))}
        </div>
      </Section>
    </div>
  );
}

function VQCard({
  vq,
  allVQs,
  skillNames,
  editing,
  onToggleEdit,
  onMutated,
}: {
  vq: VirtualQueue;
  allVQs: VirtualQueue[];
  skillNames: Map<string, string>;
  editing: boolean;
  onToggleEdit: () => void;
  onMutated: (note: string) => Promise<void>;
}) {
  const [slPct, setSlPct] = useState(String(vq.service_level_pct));
  const [slSec, setSlSec] = useState(String(vq.service_level_sec));
  const [priority, setPriority] = useState(String(vq.priority));
  const [aht, setAht] = useState(String(vq.aht_sec));
  const [r1Min, setR1Min] = useState(String(vq.rings[0]?.min_proficiency ?? 4));
  const [r2Min, setR2Min] = useState(String(vq.rings[1]?.min_proficiency ?? 2));
  const [r3Overflow, setR3Overflow] = useState(vq.rings[vq.rings.length - 1]?.overflow_vq ?? "");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>(null);

  useEffect(() => {
    setSlPct(String(vq.service_level_pct));
    setSlSec(String(vq.service_level_sec));
    setPriority(String(vq.priority));
    setAht(String(vq.aht_sec));
    setR1Min(String(vq.rings[0]?.min_proficiency ?? 4));
    setR2Min(String(vq.rings[1]?.min_proficiency ?? 2));
    setR3Overflow(vq.rings[vq.rings.length - 1]?.overflow_vq ?? "");
  }, [vq]);

  const save = async (event: Event) => {
    event.preventDefault();
    setSaving(true);
    setError(null);
    const updatedRings: BullseyeRing[] = vq.rings.map((ring, idx) => {
      const next: BullseyeRing = {
        ring: ring.ring,
        from_sec: ring.from_sec,
        to_sec: ring.to_sec,
        min_proficiency:
          idx === 0 ? Math.trunc(Number(r1Min)) : idx === 1 ? Math.trunc(Number(r2Min)) : ring.min_proficiency,
        required_skills: [...ring.required_skills],
      };
      if (idx === vq.rings.length - 1 && r3Overflow) next.overflow_vq = r3Overflow;
      return next;
    });
    const patch: VirtualQueuePatch = {
      service_level_pct: Number(slPct),
      service_level_sec: Math.trunc(Number(slSec)),
      priority: Math.trunc(Number(priority)),
      aht_sec: Math.trunc(Number(aht)),
      rings: updatedRings,
    };
    try {
      await wfm.updateVirtualQueue(vq.id, patch);
      onToggleEdit();
      await onMutated(`Updated virtual queue ${vq.name} (${patch.service_level_pct}%/${patch.service_level_sec}s, P${patch.priority}).`);
    } catch (err) {
      setError(err);
    } finally {
      setSaving(false);
    }
  };

  const base = `vq-${vq.id}`;
  return (
    <article class="wfm-vq-card" data-testid={`vq-card-${vq.id}`}>
      <div class="wfm-vq-top">
        <div>
          <h3>{vq.name}</h3>
          <p class="muted">
            <code>{vq.id}</code> · {vq.planning_group_id}
          </p>
        </div>
        <button type="button" class="button button-small" aria-expanded={editing} onClick={onToggleEdit}>
          {editing ? "Cancel" : `Edit ${vq.id}`}
        </button>
      </div>

      <div>
        <span class="tag">
          SLA {vq.service_level_pct}% / {vq.service_level_sec >= 3600 ? `${vq.service_level_sec / 3600}h` : `${vq.service_level_sec}s`}
        </span>
        <span class="tag">Priority P{vq.priority}</span>
        <span class="tag">AHT {vq.aht_sec}s</span>
        <span class="tag">{formatCount(Math.round(vq.daily_volume))}/day</span>
        {vq.channels.map((ch) => (
          <span key={ch} class="tag">
            {ch}
          </span>
        ))}
      </div>

      <div class="wfm-vq-diagram">
        <BullseyeDiagram vqName={vq.name} rings={vq.rings} />
        <ol class="wfm-ring-list">
          {vq.rings.map((ring) => (
            <li key={ring.ring}>
              <span class="wfm-ring-badge">R{ring.ring}</span>
              <span>
                {ring.from_sec}–{ring.to_sec > 0 ? `${ring.to_sec}s` : "∞"} · L{ring.min_proficiency}+ ·{" "}
                {ring.required_skills.map((s) => skillNames.get(s) ?? s).join(" + ")}
                {ring.overflow_vq ? ` → ${ring.overflow_vq}` : ""}
              </span>
            </li>
          ))}
        </ol>
      </div>

      {editing && (
        <form class="form-grid" onSubmit={(e) => void save(e)} data-testid={`vq-form-${vq.id}`}>
          <div>
            <label for={`${base}-slpct`}>SL target (%)</label>
            <input
              id={`${base}-slpct`}
              type="number"
              min={1}
              max={100}
              value={slPct}
              onInput={(e) => setSlPct((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div>
            <label for={`${base}-slsec`}>SL threshold (s)</label>
            <input
              id={`${base}-slsec`}
              type="number"
              min={1}
              value={slSec}
              onInput={(e) => setSlSec((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div>
            <label for={`${base}-prio`}>Priority (1–10)</label>
            <input
              id={`${base}-prio`}
              type="number"
              min={1}
              max={10}
              value={priority}
              onInput={(e) => setPriority((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div>
            <label for={`${base}-aht`}>AHT (s)</label>
            <input
              id={`${base}-aht`}
              type="number"
              min={30}
              max={14400}
              value={aht}
              onInput={(e) => setAht((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div>
            <label for={`${base}-r1`}>Ring 1 min prof.</label>
            <input
              id={`${base}-r1`}
              type="number"
              min={1}
              max={5}
              value={r1Min}
              onInput={(e) => setR1Min((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div>
            <label for={`${base}-r2`}>Ring 2 min prof.</label>
            <input
              id={`${base}-r2`}
              type="number"
              min={1}
              max={5}
              value={r2Min}
              onInput={(e) => setR2Min((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div>
            <label for={`${base}-ovf`}>Ring 3 overflow VQ</label>
            <select
              id={`${base}-ovf`}
              value={r3Overflow}
              onChange={(e) => setR3Overflow((e.currentTarget as HTMLSelectElement).value)}
            >
              <option value="">No overflow</option>
              {allVQs
                .filter((other) => other.id !== vq.id)
                .map((other) => (
                  <option key={other.id} value={other.id}>
                    {other.id}
                  </option>
                ))}
            </select>
          </div>
          <div>
            <button type="submit" class="button button-primary" disabled={saving}>
              {saving ? "Saving…" : "Save queue"}
            </button>
          </div>
        </form>
      )}
      <ErrorNote error={error} />
    </article>
  );
}

function BullseyeDiagram({ vqName, rings }: { vqName: string; rings: BullseyeRing[] }) {
  const last = rings[rings.length - 1];
  const label = `3-ring bullseye for ${vqName}: Ring 1 min level ${rings[0]?.min_proficiency ?? 4}, Ring 2 min level ${rings[1]?.min_proficiency ?? 2}, Ring 3 ${last?.overflow_vq ? `overflow to ${last.overflow_vq}` : "no overflow"}`;
  return (
    <svg class="wfm-bullseye-svg" viewBox="0 0 88 88" role="img" aria-label={label}>
      <circle cx="44" cy="44" r="40" fill="var(--wfm-over-bg)" stroke="var(--line-strong)" strokeWidth="1.5" />
      <circle cx="44" cy="44" r="27" fill="var(--wfm-info-bg)" stroke="var(--answered)" strokeWidth="1.5" />
      <circle cx="44" cy="44" r="14" fill="var(--ink)" stroke="var(--accent)" strokeWidth="2.5" />
      <text x="44" y="48" textAnchor="middle" fill="var(--page)" fontSize="11" fontWeight="700">
        R1
      </text>
      <text x="44" y="25" textAnchor="middle" fill="var(--wfm-info-ink)" fontSize="9" fontWeight="700">
        R2
      </text>
      <text x="44" y="12" textAnchor="middle" fill="var(--wfm-over-ink)" fontSize="9" fontWeight="700">
        R3
      </text>
    </svg>
  );
}
