// /wfm: Genesys Cloud-grade Workforce Management Control Tower for HelvetiaTel AG.
// Imports wfm.css exclusively here so Vite code-splits both JS and CSS out of the shell.
import "./wfm.css";

import { useCallback, useEffect, useRef, useState } from "preact/hooks";

import { wfm, type WFMSnapshot } from "../api/wfm.ts";
import { formatCount } from "../format.ts";
import { ErrorNote, PageHead } from "../workspace/ui.tsx";
import { BullseyeTab } from "./bullseye.tsx";
import { ArGAuditCard, GanttTab } from "./gantt.tsx";
import { HeatmapTab } from "./heatmap.tsx";
import { IncidentsTab } from "./incidents.tsx";
import { SkillsTab } from "./skills.tsx";

type TabID = "heatmap" | "gantt" | "skills" | "bullseye" | "incidents";

const TABS: readonly { id: TabID; label: string }[] = [
  { id: "heatmap", label: "Forecast & Heatmap" },
  { id: "gantt", label: "Shift Plan & ArG" },
  { id: "skills", label: "Skills Matrix" },
  { id: "bullseye", label: "Queues & Bullseye" },
  { id: "incidents", label: "Live Incidents" },
];

const WEEKS = [
  { value: 0, label: "Week 1 (Current · Rotation A)" },
  { value: 1, label: "Week 2 (Rotation B)" },
  { value: 2, label: "Week 3 (Rotation C)" },
  { value: 3, label: "Week 4 (Cycle Repeat)" },
] as const;

const DAYS = [
  { value: "monday", label: "Monday" },
  { value: "tuesday", label: "Tuesday" },
  { value: "wednesday", label: "Wednesday" },
  { value: "thursday", label: "Thursday" },
  { value: "friday", label: "Friday" },
  { value: "saturday", label: "Saturday" },
] as const;

export function Page() {
  const [week, setWeek] = useState(0);
  const [day, setDay] = useState("monday");
  const [tab, setTab] = useState<TabID>("heatmap");
  const [selectedPG, setSelectedPG] = useState("PG_TECH_VOICE");
  const [showArGDrawer, setShowArGDrawer] = useState(false);

  const [snapshot, setSnapshot] = useState<WFMSnapshot | null>(null);
  const [loading, setLoading] = useState(true);
  const [busyAction, setBusyAction] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [statusNote, setStatusNote] = useState("");

  const tabRefs = useRef<(HTMLButtonElement | null)[]>([]);

  const fetchSnapshot = useCallback(async (w: number, d: string, signal?: AbortSignal) => {
    const opts = signal ? { signal } : undefined;
    const data = await wfm.snapshot(w, d, opts);
    setSnapshot(data);
    setError(null);
    return data;
  }, []);

  useEffect(() => {
    const abort = new AbortController();
    setLoading(true);
    fetchSnapshot(week, day, abort.signal)
      .catch((err: unknown) => {
        if (!abort.signal.aborted) setError(err);
      })
      .finally(() => {
        if (!abort.signal.aborted) setLoading(false);
      });
    return () => abort.abort();
  }, [week, day, fetchSnapshot]);

  const handleMutated = useCallback(
    async (note: string) => {
      setStatusNote(note);
      await fetchSnapshot(week, day);
    },
    [week, day, fetchSnapshot],
  );

  const handleOptimize = useCallback(async () => {
    setBusyAction(true);
    setError(null);
    try {
      const sched = await wfm.generateSchedule(week, true);
      await fetchSnapshot(week, day);
      setStatusNote(
        `ArG solver optimized Week ${week + 1}: predicted SL ${sched.summary.predicted_sl_pct.toFixed(1)}%, deficit ${sched.summary.deficit_agent_hours.toFixed(1)}h, ${sched.arg.violations.length} ArG violations.`,
      );
    } catch (err) {
      setError(err);
    } finally {
      setBusyAction(false);
    }
  }, [week, day, fetchSnapshot]);

  const handleReset = useCallback(async () => {
    setBusyAction(true);
    setError(null);
    try {
      await wfm.reset();
      setWeek(0);
      setDay("monday");
      setSelectedPG("PG_TECH_VOICE");
      setShowArGDrawer(false);
      const fresh = await wfm.snapshot(0, "monday");
      setSnapshot(fresh);
      setStatusNote("WFM reset to HelvetiaTel AG seeded defaults.");
    } catch (err) {
      setError(err);
    } finally {
      setBusyAction(false);
    }
  }, []);

  const onTabKeyDown = (event: KeyboardEvent, index: number) => {
    let next = index;
    if (event.key === "ArrowRight") next = (index + 1) % TABS.length;
    else if (event.key === "ArrowLeft") next = (index - 1 + TABS.length) % TABS.length;
    else if (event.key === "Home") next = 0;
    else if (event.key === "End") next = TABS.length - 1;
    else return;
    event.preventDefault();
    const target = TABS[next];
    if (target) {
      setTab(target.id);
      tabRefs.current[next]?.focus();
    }
  };

  const kpi = snapshot?.kpi;
  const arg = snapshot?.arg;
  const activeIncidentCount = kpi?.active_incidents.length ?? 0;

  return (
    <div class="wfm" data-testid="wfm-page">
      <PageHead title="Workforce management">
        <p>
          Four-layer Genesys-style control tower for HelvetiaTel AG: 14 skills, 8 virtual queues with 3-ring bullseye
          routing, 4 planning groups, 56 agents across 5 Swiss sites, audited under Swiss ArG labour law.
        </p>
      </PageHead>

      <section class="wfm-toolbar" aria-label="Workforce management controls">
        <div class="wfm-toolbar-group">
          <div class="wfm-field">
            <label for="wfm-week">Rotation week</label>
            <select
              id="wfm-week"
              value={week}
              onChange={(e) => setWeek(Number((e.currentTarget as HTMLSelectElement).value))}
            >
              {WEEKS.map((w) => (
                <option key={w.value} value={w.value}>
                  {w.label}
                </option>
              ))}
            </select>
          </div>
          <div class="wfm-field">
            <label for="wfm-day">Day</label>
            <select
              id="wfm-day"
              value={day}
              onChange={(e) => setDay((e.currentTarget as HTMLSelectElement).value)}
            >
              {DAYS.map((d) => (
                <option key={d.value} value={d.value}>
                  {d.label}
                </option>
              ))}
            </select>
          </div>
          <div class="wfm-badges">
            <button
              type="button"
              class={`wfm-pill ${activeIncidentCount > 0 ? "wfm-pill-bad" : "wfm-pill-neutral"}`}
              data-testid="wfm-incidents-badge"
              onClick={() => setTab("incidents")}
            >
              {activeIncidentCount === 0
                ? "0 active incidents"
                : `${activeIncidentCount} active incident${activeIncidentCount === 1 ? "" : "s"}`}
            </button>
            <button
              type="button"
              class={`wfm-pill ${arg?.compliant !== false ? "wfm-pill-good" : "wfm-pill-bad"}`}
              aria-expanded={showArGDrawer}
              data-testid="wfm-arg-badge"
              onClick={() => setShowArGDrawer((open) => !open)}
            >
              {arg
                ? arg.compliant
                  ? "0 violations · ArG compliant"
                  : `${arg.violations.length} ArG violations`
                : "ArG audit…"}
            </button>
          </div>
        </div>

        <div class="wfm-toolbar-group">
          <button
            type="button"
            class="button button-primary"
            disabled={busyAction || !snapshot}
            data-testid="wfm-optimize-btn"
            onClick={() => void handleOptimize()}
          >
            {busyAction ? "Running solver…" : "Auto-Optimize Schedule (ArG Solver)"}
          </button>
          <button
            type="button"
            class="button"
            disabled={busyAction}
            data-testid="wfm-reset-btn"
            onClick={() => void handleReset()}
          >
            Reset WFM
          </button>
        </div>
      </section>

      <p class="wfm-status-line" role="status" aria-live="polite" data-testid="wfm-status">
        {loading && !snapshot ? "Loading workforce model…" : statusNote}
      </p>

      <ErrorNote error={error} />

      {showArGDrawer && arg && (
        <div class={`wfm-arg-banner${arg.compliant ? "" : " has-violations"}`} data-testid="wfm-arg-drawer">
          <ArGAuditCard report={arg} idPrefix="drawer" />
        </div>
      )}

      {kpi && (
        <dl class="wfm-kpis" aria-label="Weekly workforce KPIs" data-testid="wfm-kpis">
          <div class="wfm-kpi">
            <dt>Predicted Service Level</dt>
            <dd>
              <span
                class={`wfm-kpi-val${kpi.predicted_sl_pct < 80 ? " is-alert" : " is-good"}`}
                data-testid="kpi-sl"
              >
                {kpi.predicted_sl_pct.toFixed(1)}%
              </span>
              <span class="wfm-kpi-sub">
                {kpi.optimal_intervals} optimal · {kpi.understaffed_intervals} under
              </span>
            </dd>
          </div>
          <div class="wfm-kpi">
            <dt>Average Speed of Answer</dt>
            <dd>
              <span class="wfm-kpi-val" data-testid="kpi-asa">
                {Math.round(kpi.predicted_asa_sec)}s
              </span>
              <span class="wfm-kpi-sub">Occupancy {kpi.occupancy_pct.toFixed(1)}%</span>
            </dd>
          </div>
          <div class="wfm-kpi">
            <dt>Offered Contacts</dt>
            <dd>
              <span class="wfm-kpi-val" data-testid="kpi-offered">
                {formatCount(Math.round(kpi.offered))}
              </span>
              <span class="wfm-kpi-sub">Week {week + 1} · Mon–Sat total</span>
            </dd>
          </div>
          <div class="wfm-kpi">
            <dt>Scheduled On-Queue</dt>
            <dd>
              <span class="wfm-kpi-val" data-testid="kpi-onqueue">
                {kpi.on_queue_hours.toFixed(1)}h
              </span>
              <span class="wfm-kpi-sub">
                {kpi.agents_scheduled} FTE · {kpi.paid_hours.toFixed(0)}h paid · {kpi.shrinkage_pct.toFixed(1)}% shrink
              </span>
            </dd>
          </div>
          <div class="wfm-kpi">
            <dt>Net Deficit Hours</dt>
            <dd>
              <span
                class={`wfm-kpi-val${kpi.deficit_agent_hours > 0 ? " is-alert" : " is-good"}`}
                data-testid="kpi-deficit"
              >
                {kpi.deficit_agent_hours.toFixed(1)}h
              </span>
              <span class="wfm-kpi-sub">
                Peak -{kpi.peak_deficit} agents{kpi.peak_deficit_at ? ` at ${kpi.peak_deficit_at}` : ""}
              </span>
            </dd>
          </div>
          <div class="wfm-kpi">
            <dt>Active Incidents</dt>
            <dd>
              <span
                class={`wfm-kpi-val${activeIncidentCount > 0 ? " is-alert" : ""}`}
                data-testid="kpi-incidents"
              >
                {activeIncidentCount}
              </span>
              <span class="wfm-kpi-sub">{kpi.agents_absent} absent agent-days</span>
            </dd>
          </div>
        </dl>
      )}

      <div class="wfm-tabs" role="tablist" aria-label="Workforce management views">
        {TABS.map((t, idx) => {
          const active = tab === t.id;
          return (
            <button
              key={t.id}
              ref={(el) => {
                tabRefs.current[idx] = el;
              }}
              type="button"
              role="tab"
              id={`wfm-tab-${t.id}`}
              aria-selected={active}
              aria-controls={`wfm-panel-${t.id}`}
              tabIndex={active ? 0 : -1}
              class="wfm-tab"
              onClick={() => setTab(t.id)}
              onKeyDown={(e) => onTabKeyDown(e, idx)}
            >
              <span>{t.label}</span>
              {t.id === "incidents" && activeIncidentCount > 0 && (
                <span class="wfm-tab-count" aria-label={`${activeIncidentCount} active`}>
                  {activeIncidentCount}
                </span>
              )}
            </button>
          );
        })}
      </div>

      {snapshot && (
        <div role="tabpanel" id={`wfm-panel-${tab}`} aria-labelledby={`wfm-tab-${tab}`} tabIndex={0}>
          {tab === "heatmap" && (
            <HeatmapTab
              snapshot={snapshot}
              selectedPG={selectedPG}
              onSelectPG={setSelectedPG}
              selectedDay={day}
              onSelectDay={setDay}
              onMutated={handleMutated}
            />
          )}
          {tab === "gantt" && <GanttTab snapshot={snapshot} selectedDay={day} onMutated={handleMutated} />}
          {tab === "skills" && <SkillsTab snapshot={snapshot} onMutated={handleMutated} />}
          {tab === "bullseye" && <BullseyeTab snapshot={snapshot} selectedDay={day} onMutated={handleMutated} />}
          {tab === "incidents" && (
            <IncidentsTab
              snapshot={snapshot}
              onMutated={handleMutated}
              onOptimize={handleOptimize}
              onInspectHeatmap={(targetDay, targetPG) => {
                if (targetDay) setDay(targetDay);
                if (targetPG) setSelectedPG(targetPG);
                setTab("heatmap");
              }}
              onOpenSkills={() => setTab("skills")}
            />
          )}
        </div>
      )}
    </div>
  );
}
