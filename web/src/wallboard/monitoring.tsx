// One line about the platform's own health: Prometheus targets and firing
// alerts, from wallboard-api's reduced summary.
import { useEffect, useState } from "preact/hooks";

import { type MonitoringStatus, monitoringStatus } from "../api/monitoring.ts";
import { formatCount, formatMoment } from "../format.ts";

const EVERY_MS = 30_000;

// One poll for every reader: the strip on the wallboard and the emergency
// slot of the topbar share it; it stops when the last one goes.
let latest: MonitoringStatus | null | undefined;
const readers = new Set<(status: MonitoringStatus | null) => void>();
let timer: ReturnType<typeof setInterval> | undefined;
let abort: AbortController | undefined;

function poll() {
  const signal = (abort = new AbortController()).signal;
  void monitoringStatus(signal).then((status) => {
    if (signal.aborted) return;
    latest = status;
    for (const read of readers) read(status);
  });
}

/** The monitoring summary, refreshed every 30 seconds while enabled. */
export function useMonitoring(enabled = true): MonitoringStatus | null | undefined {
  const [status, setStatus] = useState(latest);
  useEffect(() => {
    if (!enabled) return;
    readers.add(setStatus);
    if (readers.size === 1) {
      poll();
      timer = setInterval(poll, EVERY_MS);
    }
    return () => {
      readers.delete(setStatus);
      if (readers.size > 0) return;
      clearInterval(timer);
      abort?.abort();
    };
  }, [enabled]);
  return enabled ? status : undefined;
}

export function MonitoringStrip() {
  return <MonitoringView status={useMonitoring()} />;
}

export function MonitoringView({ status }: { status: MonitoringStatus | null | undefined }) {
  let tone = "none";
  let text = "checking…";
  if (status === null || status?.configured === false) text = "not connected";
  else if (status) {
    const total = status.targets.up + status.targets.down;
    const firing = status.alerts.length;
    tone = firing > 0 || status.targets.down > 0 ? "alert" : "ok";
    text = `${formatCount(status.targets.up)} of ${formatCount(total)} targets up · ${
      firing === 0 ? "no alerts firing" : `${formatCount(firing)} alert${firing === 1 ? "" : "s"} firing`
    }`;
  }
  return (
    <div class={`monitoring monitoring-${tone}`} data-testid="monitoring">
      <p>
        <span class="monitoring-dot" aria-hidden="true" />
        <span class="monitoring-label">Monitoring</span> {text}
      </p>
      {status?.configured && status.alerts.length > 0 && (
        <ul class="monitoring-alerts" aria-label="Firing alerts">
          {status.alerts.slice(0, 3).map((a) => (
            <li key={a.name + a.since}>
              <strong>{a.name}</strong> {a.severity}, since {formatMoment(a.since)}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
