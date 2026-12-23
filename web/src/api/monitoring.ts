// The reduced Prometheus summary of wallboard-api (/api/v1/monitoring/status).
// A module of its own: the shell polls it on every page (topbar emergency
// slot, wallboard strip), and importing it from api/crm.ts would pull the
// whole CRM client into the first download.
export interface MonitoringStatus {
  configured: boolean;
  targets: { up: number; down: number };
  alerts: { name: string; severity: string; since: string }[];
}

/** The reduced Prometheus summary of wallboard-api. */
export async function monitoringStatus(signal?: AbortSignal): Promise<MonitoringStatus | null> {
  try {
    const init: RequestInit = { cache: "no-store" };
    if (signal) init.signal = signal;
    const response = await fetch("/api/v1/monitoring/status", init);
    if (!response.ok) return null;
    const body = (await response.json()) as Partial<MonitoringStatus>;
    if (typeof body.configured !== "boolean") return null;
    return {
      configured: body.configured,
      targets: { up: body.targets?.up ?? 0, down: body.targets?.down ?? 0 },
      alerts: Array.isArray(body.alerts) ? body.alerts : [],
    };
  } catch {
    return null;
  }
}
