import { useState } from "preact/hooks";

import { type IncidentPreset, type IncidentResult, wfm, type WFMSnapshot } from "../api/wfm.ts";
import { formatCount } from "../format.ts";
import { Section } from "../ui.tsx";
import { Chip, ErrorNote } from "../workspace/ui.tsx";
import { formatMinutes } from "./gantt.tsx";

export interface MitigationAdvice {
  text: string;
  targetDay?: string;
  targetPG?: string;
}

export function mitigationFor(inc: IncidentPreset): MitigationAdvice {
  if (inc.sick_agents.length > 0) {
    return {
      text: "Re-run the ArG Auto-Optimizer to stagger breaks around missing shifts, or temporarily cross-skill backup agents in the Skills Matrix.",
    };
  }
  const primaryPG = inc.impacts.find((imp) => imp.target_type === "planning_group")?.target_id;
  const primaryDay = inc.days[0];
  const base: MitigationAdvice = {
    text: "Re-run the ArG Auto-Optimizer to absorb the volume spike, inspect the 15-min Staffing Heatmap for peak shortfalls, or widen Bullseye Ring 2/3 overflow.",
  };
  if (primaryDay) base.targetDay = primaryDay;
  if (primaryPG) base.targetPG = primaryPG;
  return base;
}

export interface IncidentsTabProps {
  snapshot: WFMSnapshot;
  onMutated: (note: string) => Promise<void>;
  onOptimize: () => Promise<void>;
  onInspectHeatmap: (day?: string, pgId?: string) => void;
  onOpenSkills: () => void;
}

export function IncidentsTab({
  snapshot,
  onMutated,
  onOptimize,
  onInspectHeatmap,
  onOpenSkills,
}: IncidentsTabProps) {
  const [busyId, setBusyId] = useState<string | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [deltas, setDeltas] = useState<Record<string, IncidentResult>>({});

  const toggle = async (inc: IncidentPreset) => {
    const next = !inc.active;
    setBusyId(inc.id);
    setError(null);
    try {
      const res = await wfm.toggleIncident(inc.id, next);
      setDeltas((prev) => ({ ...prev, [inc.id]: res }));
      const slDiff = res.after.predicted_sl_pct - res.before.predicted_sl_pct;
      await onMutated(
        `${inc.name} ${next ? "activated" : "deactivated"} · SL ${res.before.predicted_sl_pct.toFixed(1)}% → ${res.after.predicted_sl_pct.toFixed(1)}% (${slDiff >= 0 ? "+" : ""}${slDiff.toFixed(1)} pp).`,
      );
    } catch (err) {
      setError(err);
    } finally {
      setBusyId(null);
    }
  };

  return (
    <div data-testid="wfm-incidents-tab">
      <Section
        id="wfm-incidents-heading"
        title="Live chaos & operational incident injector"
        aside={`${snapshot.kpi.active_incidents.length} of ${snapshot.incidents.length} presets active · toggling recalculates Erlang-C staffing and publishes a live event to /flow`}
      >
        <ErrorNote error={error} />

        <div class="wfm-inc-grid">
          {snapshot.incidents.map((inc) => {
            const delta = deltas[inc.id];
            const advice = mitigationFor(inc);
            const windowText =
              inc.start_min > 0 || inc.end_min > 0
                ? `${formatMinutes(inc.start_min)}–${formatMinutes(inc.end_min)}`
                : "All day";
            const daysText =
              inc.days.length > 0
                ? inc.days.map((d) => d.charAt(0).toUpperCase() + d.slice(1)).join(", ")
                : "Full week (Mon–Sat)";

            const slDelta = delta ? delta.after.predicted_sl_pct - delta.before.predicted_sl_pct : 0;
            const defDelta = delta ? delta.after.deficit_agent_hours - delta.before.deficit_agent_hours : 0;
            const offeredDelta = delta ? delta.after.offered - delta.before.offered : 0;

            return (
              <article
                key={inc.id}
                class={`wfm-inc-card${inc.active ? " is-active" : ""}`}
                data-testid={`incident-card-${inc.id}`}
              >
                <div class="wfm-inc-head">
                  <div>
                    <h3>{inc.name}</h3>
                    <p class="muted">
                      {daysText} · {windowText}
                    </p>
                  </div>
                  <button
                    type="button"
                    role="switch"
                    aria-checked={inc.active}
                    aria-label={`Toggle ${inc.name}`}
                    class="wfm-switch"
                    disabled={busyId === inc.id}
                    data-testid={`incident-toggle-${inc.id}`}
                    onClick={() => void toggle(inc)}
                  >
                    <span class="wfm-switch-dot" aria-hidden="true" />
                    <span>{inc.active ? "ACTIVE" : "OFF"}</span>
                  </button>
                </div>

                <p>{inc.description}</p>

                <div>
                  {inc.impacts.map((imp, idx) => (
                    <span key={`${imp.target_id}-${idx}`} class="tag">
                      +{imp.volume_pct}% {imp.target_id}
                    </span>
                  ))}
                  {inc.sick_agents.length > 0 && (
                    <span class="tag">{inc.sick_agents.length} agents sick (all teams)</span>
                  )}
                  <Chip tone={inc.active ? "bad" : "neutral"}>{inc.active ? "Injecting shock" : "Standby"}</Chip>
                </div>

                {delta && (
                  <div class="wfm-delta-box" data-testid={`incident-delta-${inc.id}`}>
                    <div class="wfm-delta-row">
                      <span>Service Level delta</span>
                      <strong class={slDelta < 0 ? "over" : ""}>
                        {delta.before.predicted_sl_pct.toFixed(1)}% → {delta.after.predicted_sl_pct.toFixed(1)}% (
                        {slDelta >= 0 ? "+" : ""}
                        {slDelta.toFixed(1)} pp)
                      </strong>
                    </div>
                    <div class="wfm-delta-row">
                      <span>Staffing deficit hours</span>
                      <strong class={defDelta > 0 ? "over" : ""}>
                        {delta.before.deficit_agent_hours.toFixed(1)}h → {delta.after.deficit_agent_hours.toFixed(1)}h (
                        {defDelta >= 0 ? "+" : ""}
                        {defDelta.toFixed(1)}h)
                      </strong>
                    </div>
                    <div class="wfm-delta-row">
                      <span>Peak agent deficit</span>
                      <strong>
                        -{delta.before.peak_deficit} → -{delta.after.peak_deficit} agents
                      </strong>
                    </div>
                    {Math.abs(offeredDelta) >= 1 && (
                      <div class="wfm-delta-row">
                        <span>Weekly offered contacts</span>
                        <strong>
                          {offeredDelta >= 0 ? "+" : ""}
                          {formatCount(Math.round(offeredDelta))}
                        </strong>
                      </div>
                    )}
                    {delta.after.agents_absent !== delta.before.agents_absent && (
                      <div class="wfm-delta-row">
                        <span>Absent agent-days</span>
                        <strong>
                          {delta.before.agents_absent} → {delta.after.agents_absent}
                        </strong>
                      </div>
                    )}
                  </div>
                )}

                <div class="wfm-mitigation">
                  <strong>Recommended mitigation:</strong> {advice.text}
                </div>

                <div class="actions">
                  <button type="button" class="button button-small" onClick={() => void onOptimize()}>
                    Re-run Auto-Optimize
                  </button>
                  <button
                    type="button"
                    class="button button-small"
                    onClick={() => onInspectHeatmap(advice.targetDay, advice.targetPG)}
                  >
                    Inspect Heatmap
                  </button>
                  <button type="button" class="button button-small" onClick={onOpenSkills}>
                    Re-skill Agents
                  </button>
                </div>
              </article>
            );
          })}
        </div>
      </Section>
    </div>
  );
}
