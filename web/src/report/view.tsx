import { useCallback, useEffect, useRef, useState } from "preact/hooks";

import {
  formatCount,
  formatDay,
  formatDayShort,
  formatDuration,
  formatName,
  formatPercent,
  formatPeriod,
  formatScore,
} from "../format.ts";
import { Section, Stat, TableBox } from "../ui.tsx";
import { ShareLine, StackedColumns } from "./chart.tsx";
import type { Dataset, Engine, Report } from "./engine.ts";
import { FileError } from "./errors.ts";
import type { Filter } from "./sql.ts";

const SAMPLE_URL = "/data/report.parquet";
const EVERYTHING: Filter = { day: null, queue: null };

interface Loaded extends Dataset {
  source: string;
}

export function ReportPage({ start }: { start: () => Promise<Engine> }) {
  const engine = useRef<Engine | null>(null);
  const [data, setData] = useState<Loaded | null>(null);
  const [report, setReport] = useState<Report | null>(null);
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState("");
  // Only the newest request may change the page.
  const latest = useRef(0);

  const run = useCallback(async (task: (isLatest: () => boolean) => Promise<void>) => {
    const ticket = ++latest.current;
    const isLatest = () => ticket === latest.current;
    setBusy(true);
    setError("");
    try {
      await task(isLatest);
    } catch (e) {
      if (isLatest()) setError(e instanceof FileError ? e.message : "The report could not be loaded. Reload the page to try again.");
    } finally {
      if (isLatest()) setBusy(false);
    }
  }, []);

  const open = useCallback(
    (source: string, read: () => Promise<ArrayBuffer>) =>
      run(async (isLatest) => {
        const buffer = await read();
        engine.current ??= await start();
        if (!isLatest()) return;
        const dataset = await engine.current.load(new Uint8Array(buffer));
        const next = await engine.current.report(EVERYTHING, dataset.days);
        // The table has been replaced, so the page follows in any case.
        setData({ ...dataset, source });
        setReport(next);
      }),
    [run, start],
  );

  const openSample = useCallback(
    () =>
      open("Sample", async () => {
        const response = await fetch(SAMPLE_URL);
        if (!response.ok) throw new FileError("The sample report is not available on this server. Open a file instead.");
        return response.arrayBuffer();
      }),
    [open],
  );

  useEffect(() => void openSample(), [openSample]);

  const select = (filter: Filter) =>
    run(async (isLatest) => {
      if (!engine.current || !data) return;
      const next = await engine.current.report(filter, data.days);
      if (isLatest()) setReport(next);
    });

  const onFile = (event: Event) => {
    const input = event.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    input.value = ""; // choosing the same file again counts as a change
    if (file) void open(file.name, () => file.arrayBuffer());
  };

  const filter = report?.filter ?? EVERYTHING;
  const status = busy ? (data ? "Computing" : "Loading DuckDB, about 8 MB") : "";

  return (
    <>
      <header class="page-head">
        <h1 tabIndex={-1}>Report</h1>
        <div class="page-meta">
          <p data-testid="source">
            {data ? `${data.source}${data.scenario ? `: ${formatName(data.scenario)}` : ""}` : "–"}
          </p>
          <p data-testid="period">{data ? period(data.days) : "–"}</p>
        </div>
        <p class="page-note">
          DuckDB computes every figure in your browser. A file you open stays on your device.
        </p>
      </header>

      <div class="controls">
        <label>
          Day
          <select
            value={filter.day ?? ""}
            disabled={!data}
            onChange={(e) => void select({ ...filter, day: e.currentTarget.value || null })}
          >
            <option value="">All days</option>
            {data?.days.map((day) => (
              <option key={day} value={day}>
                {formatDay(day)}
              </option>
            ))}
          </select>
        </label>
        <label>
          Queue
          <select
            value={filter.queue ?? ""}
            disabled={!data}
            onChange={(e) => void select({ ...filter, queue: e.currentTarget.value || null })}
          >
            <option value="">All queues</option>
            {data?.queues.map((queue) => (
              <option key={queue} value={queue}>
                {formatName(queue)}
              </option>
            ))}
          </select>
        </label>
        <label class="file">
          <input type="file" accept=".parquet" onChange={onFile} data-testid="file" />
          <span>Open a Parquet file</span>
        </label>
        {data && data.source !== "Sample" && (
          <button type="button" onClick={() => void openSample()}>
            Back to the sample
          </button>
        )}
        <p class="controls-status" role="status" data-testid="report-status">
          {status}
        </p>
      </div>
      {error && (
        <p class="error" role="alert">
          {error}
        </p>
      )}

      <Figures report={report} days={data?.days ?? []} busy={busy} />
    </>
  );
}

/** Rows of dashes, so the page keeps its size while the data loads. */
function Placeholder({ rows, columns }: { rows: number; columns: number }) {
  return Array.from({ length: rows }, (_, row) => (
    <tr key={row}>
      {Array.from({ length: columns }, (_, column) => (
        <td key={column}>–</td>
      ))}
    </tr>
  ));
}

function period(days: string[]): string {
  const [first, last] = [days[0], days.at(-1)];
  if (!first || !last) return "No days";
  return formatPeriod(first, last);
}

function Figures({ report, days, busy }: { report: Report | null; days: string[]; busy: boolean }) {
  const t = report?.totals;
  const wholeHotline = report?.filter.queue ? "whole hotline" : undefined;
  const hourly = report?.unit === "hour";
  const labels = report?.time.map((row) => (hourly ? `${row.key}:00` : formatDayShort(row.key))) ?? [];
  const unit = hourly ? "Hour" : "Day";
  const per = hourly ? "per hour" : "per day";
  return (
    <div class={busy && report ? "stale" : ""} aria-busy={busy} data-testid="report">
      <Section id="figures" title="Key figures" aside={report?.filter.day ? formatDay(report.filter.day) : undefined}>
        <dl class="stats">
          <Stat label="Service level" value={formatPercent(t?.serviceLevel)} id="service-level" />
          <Stat label="Abandon rate" value={formatPercent(t?.abandonRate)} id="abandon-rate" />
          <Stat label="Speed of answer" value={formatDuration(t?.asaMs)} id="asa" />
          <Stat label="Handle time" value={formatDuration(t?.ahtMs)} id="aht" />
          <Stat label="Occupancy" value={formatPercent(t?.occupancy)} note={wholeHotline} id="occupancy" />
          <Stat label="Solved at first contact" value={formatPercent(t?.firstContactResolution)} note={wholeHotline} id="fcr" />
          <Stat label="Satisfaction, 1 to 5" value={formatScore(t?.csat)} note={wholeHotline} id="csat" />
          <Stat label="Contacts offered" value={formatCount(t?.offered)} id="offered" />
        </dl>
      </Section>

      <div class="charts">
        <StackedColumns
          id="contacts-chart"
          title={`Contacts ${per}`}
          unit={unit}
          labels={labels}
          format={formatCount}
          series={[
            { name: "Answered", mark: "answered", values: report?.time.map((row) => row.answered) ?? [] },
            { name: "Abandoned", mark: "abandoned", values: report?.time.map((row) => row.abandoned) ?? [] },
          ]}
        />
        <ShareLine
          id="level-chart"
          title={`Service level ${per}`}
          unit={unit}
          labels={labels}
          format={formatPercent}
          series={[{ name: "Service level", mark: "level", values: report?.time.map((row) => row.serviceLevel) ?? [] }]}
        />
      </div>

      <Section id="queues" title="Queues">
        <TableBox label="Queue table">
          <table data-testid="queues">
            <thead>
              <tr>
                <th scope="col">Queue</th>
                <th scope="col">Offered</th>
                <th scope="col">Answered</th>
                <th scope="col">Service level</th>
                <th scope="col">Target</th>
                <th scope="col">Abandoned</th>
                <th scope="col">Speed of answer</th>
                <th scope="col">Handle time</th>
                <th scope="col">Transfers</th>
                <th scope="col">Overflow</th>
              </tr>
            </thead>
            <tbody>
              {!report && <Placeholder rows={6} columns={10} />}
              {report?.queues.map((q) => {
                const missed = q.serviceLevel !== null && q.serviceLevel < q.slTarget;
                return (
                  <tr key={q.key} data-queue={q.key}>
                    <th scope="row">{formatName(q.key)}</th>
                    <td>{formatCount(q.offered)}</td>
                    <td>{formatCount(q.answered)}</td>
                    <td class={missed ? "is-missed" : ""}>
                      {formatPercent(q.serviceLevel)}
                      {missed && <span class="visually-hidden"> below target</span>}
                    </td>
                    <td>
                      {formatCount(q.slTarget * 100)}% in {formatDuration(q.slThresholdMs)}
                    </td>
                    <td>{formatPercent(q.abandonRate)}</td>
                    <td>{formatDuration(q.asaMs)}</td>
                    <td>{formatDuration(q.ahtMs)}</td>
                    <td>{formatCount(q.transfers)}</td>
                    <td>{formatCount(q.overflow)}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableBox>
      </Section>

      <Section
        id="reasons"
        title="Reasons for contact"
        aside={wholeHotline && "Whole hotline: a reason can pass through several queues."}
      >
        <TableBox label="Reason table">
          <table data-testid="reasons">
            <thead>
              <tr>
                <th scope="col">Reason</th>
                <th scope="col">Contacts</th>
                <th scope="col">Solved at first contact</th>
                <th scope="col">Repeat contacts</th>
                <th scope="col">Satisfaction</th>
                <th scope="col">Surveys</th>
              </tr>
            </thead>
            <tbody>
              {!report && <Placeholder rows={6} columns={6} />}
              {report?.intents.map((row) => (
                <tr key={row.key}>
                  <th scope="row">{formatName(row.key)}</th>
                  <td>{formatCount(row.contacts)}</td>
                  <td>{formatPercent(row.firstContactResolution)}</td>
                  <td>{formatPercent(row.repeatShare)}</td>
                  <td>{formatScore(row.csat)}</td>
                  <td>{formatCount(row.surveys)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableBox>
      </Section>
      {report && days.length === 0 && <p class="page-note">The file holds no contacts.</p>}
    </div>
  );
}
