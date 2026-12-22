import { useEffect, useMemo, useState } from "preact/hooks";

import {
  type HeatmapCell,
  type IntervalStaffing,
  type PlanningGroup,
  type PlanningGroupPatch,
  wfm,
  type WFMSnapshot,
} from "../api/wfm.ts";
import { formatCount } from "../format.ts";
import { Section, TableBox } from "../ui.tsx";
import { Chip, ErrorNote } from "../workspace/ui.tsx";

const DAY_LABELS: Record<string, string> = {
  monday: "Monday",
  tuesday: "Tuesday",
  wednesday: "Wednesday",
  thursday: "Thursday",
  friday: "Friday",
  saturday: "Saturday",
};

const STATUS_LABEL: Record<string, string> = {
  understaffed: "Understaffed",
  optimal: "Optimal",
  overstaffed: "Overstaffed",
};

const STATUS_SYMBOL: Record<string, string> = {
  understaffed: "▼",
  optimal: "✓",
  overstaffed: "▲",
};

const STATUS_TONE = (status: string) =>
  status === "understaffed" ? "bad" : status === "optimal" ? "good" : ("neutral" as const);

const formatDelta = (n: number) => (n > 0 ? `+${n}` : String(n));

export interface HeatmapTabProps {
  snapshot: WFMSnapshot;
  selectedPG: string;
  onSelectPG: (pgId: string) => void;
  selectedDay: string;
  onSelectDay: (day: string) => void;
  onMutated: (note: string) => Promise<void>;
}

export function HeatmapTab({
  snapshot,
  selectedPG,
  onSelectPG,
  selectedDay,
  onSelectDay,
  onMutated,
}: HeatmapTabProps) {
  const pg: PlanningGroup | undefined =
    snapshot.planning_groups.find((g) => g.id === selectedPG) ?? snapshot.planning_groups[0];
  const pgId = pg?.id ?? "";

  const intervals = useMemo(
    () => snapshot.schedule.intervals.filter((iv) => iv.planning_group_id === pgId && iv.day === selectedDay),
    [snapshot.schedule.intervals, pgId, selectedDay],
  );

  const [activeIndex, setActiveIndex] = useState(0);
  useEffect(() => {
    setActiveIndex(0);
  }, [pgId, selectedDay, snapshot.week_offset]);

  const activeInterval: IntervalStaffing | undefined = intervals[activeIndex] ?? intervals[0];

  // Editable planning group settings synced whenever selected PG changes.
  const [shrinkage, setShrinkage] = useState(String(pg?.shrinkage_pct ?? 25));
  const [slPct, setSlPct] = useState(String(pg?.service_level_pct ?? 80));
  const [slSec, setSlSec] = useState(String(pg?.service_level_sec ?? 20));
  const [maxOcc, setMaxOcc] = useState(String(pg?.max_occupancy_pct ?? 88));
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<unknown>(null);

  useEffect(() => {
    if (!pg) return;
    setShrinkage(String(pg.shrinkage_pct));
    setSlPct(String(pg.service_level_pct));
    setSlSec(String(pg.service_level_sec));
    setMaxOcc(String(pg.max_occupancy_pct));
    setSaveError(null);
  }, [pg?.id, pg?.shrinkage_pct, pg?.service_level_pct, pg?.service_level_sec, pg?.max_occupancy_pct]);

  const shrinkNum = Number(shrinkage);
  const slPctNum = Number(slPct);
  const slSecNum = Math.trunc(Number(slSec));
  const maxOccNum = Number(maxOcc);
  const formValid =
    Number.isFinite(shrinkNum) &&
    shrinkNum >= 0 &&
    shrinkNum <= 90 &&
    Number.isFinite(slPctNum) &&
    slPctNum > 0 &&
    slPctNum <= 100 &&
    Number.isFinite(slSecNum) &&
    slSecNum > 0 &&
    Number.isFinite(maxOccNum) &&
    maxOccNum > 0 &&
    maxOccNum <= 100;

  const savePG = async (event: Event) => {
    event.preventDefault();
    if (!pg || !formValid) return;
    setSaving(true);
    setSaveError(null);
    const patch: PlanningGroupPatch = {
      shrinkage_pct: shrinkNum,
      service_level_pct: slPctNum,
      service_level_sec: slSecNum,
      max_occupancy_pct: maxOccNum,
    };
    try {
      await wfm.updatePlanningGroup(pg.id, patch);
      await onMutated(`Updated ${pg.name}: shrinkage ${shrinkNum}%, SL target ${slPctNum}%/${slSecNum}s.`);
    } catch (err) {
      setSaveError(err);
    } finally {
      setSaving(false);
    }
  };

  const weekRows = useMemo(
    () => snapshot.heatmap.filter((row) => row.planning_group_id === pgId),
    [snapshot.heatmap, pgId],
  );

  return (
    <div data-testid="wfm-heatmap-tab">
      <Section
        id="wfm-pg-heading"
        title="Planning groups & Erlang-C parameters"
        aside="Select a planning group to inspect 15-minute staffing and tune shrinkage or SL targets"
      >
        <div class="wfm-pg-strip" role="group" aria-label="Planning groups">
          {snapshot.planning_groups.map((g) => {
            const sum = snapshot.kpi.planning_groups.find((s) => s.planning_group_id === g.id);
            return (
              <button
                key={g.id}
                type="button"
                class="wfm-pg-btn"
                aria-pressed={g.id === pgId}
                onClick={() => onSelectPG(g.id)}
                data-testid={`pg-btn-${g.id}`}
              >
                <span class="wfm-pg-title">{g.name}</span>
                <span class="wfm-pg-meta">
                  <code>{g.id}</code> · {g.virtual_queues.length} VQ{g.virtual_queues.length === 1 ? "" : "s"}
                </span>
                {sum && (
                  <span class="wfm-pg-meta">
                    SL {sum.predicted_sl_pct.toFixed(1)}% · ASA {Math.round(sum.predicted_asa_sec)}s · Deficit{" "}
                    {sum.deficit_agent_hours.toFixed(1)}h
                  </span>
                )}
              </button>
            );
          })}
        </div>

        {pg && (
          <form class="form-grid" onSubmit={(e) => void savePG(e)} data-testid="pg-params-form">
            <div>
              <label for="wfm-pg-shrink">Shrinkage (%)</label>
              <input
                id="wfm-pg-shrink"
                type="number"
                min={0}
                max={90}
                step={0.5}
                value={shrinkage}
                onInput={(e) => setShrinkage((e.currentTarget as HTMLInputElement).value)}
              />
            </div>
            <div>
              <label for="wfm-pg-sl-pct">SL target (%)</label>
              <input
                id="wfm-pg-sl-pct"
                type="number"
                min={1}
                max={100}
                step={1}
                value={slPct}
                onInput={(e) => setSlPct((e.currentTarget as HTMLInputElement).value)}
              />
            </div>
            <div>
              <label for="wfm-pg-sl-sec">SL threshold (s)</label>
              <input
                id="wfm-pg-sl-sec"
                type="number"
                min={1}
                max={86400}
                step={1}
                value={slSec}
                onInput={(e) => setSlSec((e.currentTarget as HTMLInputElement).value)}
              />
            </div>
            <div>
              <label for="wfm-pg-occ">Max occupancy (%)</label>
              <input
                id="wfm-pg-occ"
                type="number"
                min={1}
                max={100}
                step={1}
                value={maxOcc}
                onInput={(e) => setMaxOcc((e.currentTarget as HTMLInputElement).value)}
              />
            </div>
            <div>
              <button type="submit" class="button button-primary" disabled={saving || !formValid}>
                {saving ? "Saving…" : `Update ${pg.name}`}
              </button>
            </div>
          </form>
        )}
        <ErrorNote error={saveError} />
      </Section>

      <Section
        id="wfm-heatmap-heading"
        title={`15-minute staffing heatmap · ${pg?.name ?? ""} · ${DAY_LABELS[selectedDay] ?? selectedDay}`}
        aside={`${intervals.length} quarter-hour intervals · click or focus any cell to inspect Erlang-C figures`}
      >
        <ul class="wfm-legend" aria-label="Staffing status legend">
          <li>
            <span class="wfm-swatch wfm-swatch-under" aria-hidden="true" />
            <span>▼ Understaffed (net delta &lt; 0)</span>
          </li>
          <li>
            <span class="wfm-swatch wfm-swatch-opt" aria-hidden="true" />
            <span>✓ Optimal coverage</span>
          </li>
          <li>
            <span class="wfm-swatch wfm-swatch-over" aria-hidden="true" />
            <span>▲ Overstaffed (surplus capacity)</span>
          </li>
        </ul>

        <div class="wfm-hm-grid" role="group" aria-label="15-minute staffing intervals" data-testid="heatmap-grid">
          {intervals.map((iv, idx) => (
            <button
              key={iv.time}
              type="button"
              class={`wfm-hm-cell is-${iv.status}`}
              aria-pressed={idx === activeIndex}
              aria-label={`${iv.time} ${STATUS_LABEL[iv.status] ?? iv.status}, delta ${formatDelta(iv.net_delta)}, ${iv.scheduled_on_queue} scheduled of ${iv.required_net} net required`}
              onClick={() => setActiveIndex(idx)}
              onMouseEnter={() => setActiveIndex(idx)}
              onFocus={() => setActiveIndex(idx)}
            >
              <span class="wfm-hm-time">{iv.time}</span>
              <span class="wfm-hm-delta">
                {STATUS_SYMBOL[iv.status] ?? ""} {formatDelta(iv.net_delta)}
              </span>
              <span class="wfm-hm-ratio">
                {iv.scheduled_on_queue}/{iv.required_net}
              </span>
            </button>
          ))}
        </div>

        {activeInterval && (
          <div class="wfm-hm-detail" aria-live="polite" data-testid="heatmap-detail">
            <div class="wfm-hm-detail-head">
              <h3>
                Interval {activeInterval.time} · {DAY_LABELS[activeInterval.day] ?? activeInterval.day} · {pg?.name}
              </h3>
              <Chip tone={STATUS_TONE(activeInterval.status)}>
                {STATUS_LABEL[activeInterval.status] ?? activeInterval.status} ({formatDelta(activeInterval.net_delta)})
              </Chip>
            </div>
            <dl class="wfm-detail-grid">
              <div>
                <dt>Offered calls</dt>
                <dd>{activeInterval.offered.toFixed(1)}</dd>
              </div>
              <div>
                <dt>AHT</dt>
                <dd>{Math.round(activeInterval.aht_sec)}s</dd>
              </div>
              <div>
                <dt>Erlang-C net req.</dt>
                <dd>{activeInterval.required_net}</dd>
              </div>
              <div>
                <dt>Gross req. (shrink)</dt>
                <dd>{activeInterval.required_gross}</dd>
              </div>
              <div>
                <dt>Scheduled on-queue</dt>
                <dd>{activeInterval.scheduled_on_queue}</dd>
              </div>
              <div>
                <dt>Net delta</dt>
                <dd class={activeInterval.net_delta < 0 ? "over" : ""}>{formatDelta(activeInterval.net_delta)}</dd>
              </div>
              <div>
                <dt>Predicted SL</dt>
                <dd>{activeInterval.predicted_sl_pct.toFixed(1)}%</dd>
              </div>
              <div>
                <dt>Predicted ASA</dt>
                <dd>{Math.round(activeInterval.predicted_asa_sec)}s</dd>
              </div>
              <div>
                <dt>Occupancy</dt>
                <dd>{activeInterval.occupancy_pct.toFixed(1)}%</dd>
              </div>
            </dl>
          </div>
        )}

        <h3>Full week overview ({pg?.name ?? ""})</h3>
        <div class="wfm-week-strip" role="group" aria-label="Weekly staffing overview by day">
          {weekRows.map((row) => {
            const under = row.cells.filter((c) => c.status === "understaffed").length;
            const totalOffered = row.cells.reduce((sum, c) => sum + c.offered, 0);
            return (
              <button
                key={row.day}
                type="button"
                class="wfm-week-row"
                aria-pressed={row.day === selectedDay}
                onClick={() => onSelectDay(row.day)}
              >
                <strong>{DAY_LABELS[row.day] ?? row.day}</strong>
                <WeekStripBar cells={row.cells} day={row.day} />
                <span class="muted">
                  {formatCount(Math.round(totalOffered))} calls · {under} understaffed
                </span>
              </button>
            );
          })}
        </div>

        <TableBox label="Quarter-hour Erlang-C staffing breakdown">
          <table data-testid="heatmap-table">
            <caption class="visually-hidden">
              Exact 15-minute Erlang-C forecast and staffing figures for {pg?.name} on {DAY_LABELS[selectedDay] ?? selectedDay}
            </caption>
            <thead>
              <tr>
                <th scope="col">Time</th>
                <th scope="col">Offered</th>
                <th scope="col">AHT (s)</th>
                <th scope="col">Net req.</th>
                <th scope="col">Gross req.</th>
                <th scope="col">Scheduled</th>
                <th scope="col">Delta</th>
                <th scope="col">Pred. SL</th>
                <th scope="col">Pred. ASA</th>
                <th scope="col">Occ.</th>
                <th scope="col">Status</th>
              </tr>
            </thead>
            <tbody>
              {intervals.map((iv, idx) => (
                <tr key={iv.time} class={idx === activeIndex ? "selected" : undefined}>
                  <th scope="row">{iv.time}</th>
                  <td>{iv.offered.toFixed(1)}</td>
                  <td>{Math.round(iv.aht_sec)}</td>
                  <td>{iv.required_net}</td>
                  <td>{iv.required_gross}</td>
                  <td>{iv.scheduled_on_queue}</td>
                  <td class={iv.net_delta < 0 ? "over" : undefined}>{formatDelta(iv.net_delta)}</td>
                  <td>{iv.predicted_sl_pct.toFixed(1)}%</td>
                  <td>{Math.round(iv.predicted_asa_sec)}s</td>
                  <td>{iv.occupancy_pct.toFixed(1)}%</td>
                  <td>
                    <Chip tone={STATUS_TONE(iv.status)}>{STATUS_LABEL[iv.status] ?? iv.status}</Chip>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableBox>
      </Section>
    </div>
  );
}

function WeekStripBar({ cells, day }: { cells: HeatmapCell[]; day: string }) {
  const width = Math.max(cells.length, 1) * 10;
  const under = cells.filter((c) => c.status === "understaffed").length;
  const opt = cells.filter((c) => c.status === "optimal").length;
  return (
    <svg
      class="wfm-week-svg"
      viewBox={`0 0 ${width} 14`}
      preserveAspectRatio="none"
      role="img"
      aria-label={`${DAY_LABELS[day] ?? day}: ${under} understaffed, ${opt} optimal of ${cells.length} intervals`}
    >
      {cells.map((cell, i) => (
        <rect
          key={cell.time}
          x={i * 10 + 0.5}
          y={1}
          width={9}
          height={12}
          fill={
            cell.status === "understaffed"
              ? "var(--wfm-under-border)"
              : cell.status === "optimal"
                ? "var(--wfm-opt-border)"
                : "var(--wfm-over-border)"
          }
        >
          <title>
            {cell.time}: {formatDelta(cell.net_delta)} ({cell.scheduled}/{cell.required_net})
          </title>
        </rect>
      ))}
    </svg>
  );
}
