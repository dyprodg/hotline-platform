// Client of the public deploy board (wallboard-api, deploy.go): the
// snapshot at /api/v1/deploy/status and the event stream at
// /api/v1/deploy/stream. The server only ever sends allowlisted fields; this
// module checks them again, so a broken or unexpected message can never put
// anything else on screen. Shared by /deploy and the storefront toast.

export const PHASES = ["idle", "building", "signing", "syncing", "rolling_out", "live", "failed"] as const;
export type Phase = (typeof PHASES)[number];

export const SERVICES = ["simulator", "event-gateway", "kpi-service", "wallboard-api", "crm-service"] as const;
export type Service = (typeof SERVICES)[number];

export const SERVICE_STATES = ["pending", "updating", "ready", "failed"] as const;
export type ServiceState = (typeof SERVICE_STATES)[number];

export interface DeployRun {
  phase: Phase;
  short_sha: string;
  title: string;
  services: Partial<Record<Service, ServiceState>>;
  started_at: string;
  updated_at: string;
  duration_s: number;
}

export interface DeployStatus extends DeployRun {
  history: DeployRun[];
}

export const STATUS_URL = "/api/v1/deploy/status";
export const STREAM_URL = "/api/v1/deploy/stream";

const SHA = /^[0-9a-f]{7,12}$/;
const ISO = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/;

const pick = <T extends string>(list: readonly T[], v: unknown): T | null => (list.includes(v as T) ? (v as T) : null);
const text = (v: unknown, re?: RegExp): string => (typeof v === "string" && (!re || re.test(v)) ? v : "");

export const isActive = (p: Phase): boolean => p === "building" || p === "signing" || p === "syncing" || p === "rolling_out";

function parseRun(raw: unknown): DeployRun | null {
  if (!raw || typeof raw !== "object") return null;
  const r = raw as Record<string, unknown>;
  const phase = pick(PHASES, r["phase"]);
  if (!phase) return null;
  const services: DeployRun["services"] = {};
  const rs = r["services"];
  if (rs && typeof rs === "object") {
    for (const s of SERVICES) {
      const v = pick(SERVICE_STATES, (rs as Record<string, unknown>)[s]);
      if (v) services[s] = v;
    }
  }
  const d = r["duration_s"];
  return {
    phase,
    short_sha: text(r["short_sha"], SHA),
    title: text(r["title"]).replace(/[\u0000-\u001f\u007f-\u009f]/g, "").slice(0, 80),
    services,
    started_at: text(r["started_at"], ISO),
    updated_at: text(r["updated_at"], ISO),
    duration_s: typeof d === "number" && Number.isFinite(d) && d >= 0 ? Math.floor(d) : 0,
  };
}

/** Parses one snapshot; null when it is not a deploy status at all. */
export function parseStatus(raw: unknown): DeployStatus | null {
  const run = parseRun(raw);
  if (!run) return null;
  const h = (raw as Record<string, unknown>)["history"];
  const history = Array.isArray(h) ? h.slice(0, 10).map(parseRun).filter((x): x is DeployRun => x !== null) : [];
  return { ...run, history };
}

/** mm:ss, or h:mm:ss after an hour. */
export function clock(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  const two = (n: number) => String(n).padStart(2, "0");
  const h = Math.floor(s / 3600);
  return h > 0 ? `${h}:${two(Math.floor(s / 60) % 60)}:${two(s % 60)}` : `${two(Math.floor(s / 60))}:${two(s % 60)}`;
}

/**
 * Follows the board until the returned function is called: loads the
 * snapshot, then the event stream; every error closes the stream and tries
 * again with backoff (1 s to 30 s). Without EventSource it polls.
 */
export function watchDeploy(onStatus: (s: DeployStatus) => void, onLink?: (up: boolean) => void): () => void {
  let source: EventSource | null = null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let failures = 0;
  let stopped = false;

  const retry = () => {
    source?.close();
    source = null;
    onLink?.(false);
    failures++;
    clearTimeout(timer);
    if (!stopped) timer = setTimeout(open, Math.min(1000 * 2 ** (failures - 1), 30_000));
  };

  const take = (raw: unknown) => {
    const s = parseStatus(raw);
    if (!s) return;
    failures = 0;
    onLink?.(true);
    onStatus(s);
  };

  async function open() {
    try {
      const r = await fetch(STATUS_URL, { cache: "no-store" });
      if (!r.ok) throw new Error(String(r.status));
      if (stopped) return;
      take(await r.json());
    } catch {
      retry();
      return;
    }
    if (stopped) return;
    if (typeof EventSource === "undefined") {
      timer = setTimeout(open, 10_000);
      return;
    }
    source = new EventSource(STREAM_URL);
    source.onerror = retry;
    source.addEventListener("deploy", (ev) => {
      try {
        take(JSON.parse((ev as MessageEvent<string>).data));
      } catch {
        // A broken message is skipped; the next one replaces it.
      }
    });
  }

  void open();
  return () => {
    stopped = true;
    clearTimeout(timer);
    source?.close();
  };
}
