// One line about the platform's own health: Prometheus targets and firing
// alerts, from wallboard-api's reduced summary.
import { useEffect, useState } from "preact/hooks";

import { type MonitoringStatus, monitoringStatus } from "../api/crm.ts";
import { formatCount, formatMoment } from "../format.ts";

const EVERY_MS = 30_000;

export function MonitoringStrip() {
  const [status, setStatus] = useState<MonitoringStatus | null | undefined>(undefined);
  useEffect(() => {
    const abort = new AbortController();
    const load = () => void monitoringStatus(abort.signal).then((s) => !abort.signal.aborted && setStatus(s));
    load();
    const timer = setInterval(load, EVERY_MS);
    return () => {
      abort.abort();
      clearInterval(timer);
    };
  }, []);
  return <MonitoringView status={status} />;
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
