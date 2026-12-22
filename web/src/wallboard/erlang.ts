// Erlang C, the same formulas as internal/kpi/erlang.go (golden values in
// test/erlang.test.ts come from the Go code). Used for "what AI deflection
// buys you": how service level, speed of answer and needed agents move when
// the level-1 voice AI resolves a share of the contacts.
import type { Snapshot } from "./snapshot.ts";

/** Probability that a contact waits, for a erlangs on n agents. */
export function erlangC(a: number, n: number): number {
  if (n <= 0 || a <= 0) return 1;
  if (a >= n) return 1;
  let b = 1;
  for (let k = 1; k <= n; k++) b = (a * b) / (k + a * b);
  return (n * b) / (n - a * (1 - b));
}

/** Share answered within t seconds, for traffic a, n agents, handle time aht seconds. */
export function serviceLevel(a: number, n: number, ahtSec: number, tSec: number): number {
  if (n <= a) return 0;
  return 1 - erlangC(a, n) * Math.exp((-(n - a) * tSec) / ahtSec);
}

/** Average speed of answer in seconds; Infinity when overloaded. */
export function averageSpeedOfAnswer(a: number, n: number, ahtSec: number): number {
  if (a <= 0) return 0;
  if (n <= a) return Infinity;
  return (erlangC(a, n) * ahtSec) / (n - a);
}

/** Smallest number of agents that reaches the target, as RequiredAgents in Go. */
export function requiredAgents(perHour: number, ahtSec: number, target: number, tSec: number): number {
  const a = (perHour * ahtSec) / 3600;
  if (a <= 0) return 0;
  for (let n = Math.ceil(a); n < Math.trunc(a) + 1000; n++) {
    if (serviceLevel(a, n, ahtSec, tSec) >= target) return n;
  }
  return -1;
}

export const TARGET_LEVEL = 0.8;
export const TARGET_SECONDS = 20;
const DEFAULT_AHT_SEC = 300;
const QUARTER_HOUR_SEC = 900;
/** The first minutes of an interval say little about its rate. */
const MIN_ELAPSED_SEC = 300;

export interface Load {
  /** Contacts per hour, from the running quarter hour. */
  perHour: number;
  ahtSec: number;
  /** Agents with a customer or free. */
  agents: number;
}

/** The current load, from the running quarter hour of a snapshot. */
export function currentLoad(snapshot: Snapshot): Load | null {
  const offered = snapshot.queues.reduce((n, q) => n + q.interval.offered, 0);
  const agents = snapshot.agents.interacting + snapshot.agents.idle;
  if (!snapshot.asOf || offered <= 0 || agents <= 0) return null;
  const at = Date.parse(snapshot.asOf) / 1000;
  if (!Number.isFinite(at)) return null;
  const elapsed = Math.max(at % QUARTER_HOUR_SEC, MIN_ELAPSED_SEC);
  const ahtMs = snapshot.today.ahtMs;
  return {
    perHour: (offered * 3600) / elapsed,
    ahtSec: ahtMs && ahtMs > 0 ? ahtMs / 1000 : DEFAULT_AHT_SEC,
    agents,
  };
}

export interface Projection {
  serviceLevel: number;
  asaSec: number;
  required: number;
}

/** What the hotline looks like when the AI resolves a share of the load. */
export function project(load: Load, deflection: number): Projection {
  const perHour = load.perHour * (1 - Math.min(Math.max(deflection, 0), 1));
  const a = (perHour * load.ahtSec) / 3600;
  return {
    serviceLevel: a <= 0 ? 1 : serviceLevel(a, load.agents, load.ahtSec, TARGET_SECONDS),
    asaSec: averageSpeedOfAnswer(a, load.agents, load.ahtSec),
    required: requiredAgents(perHour, load.ahtSec, TARGET_LEVEL, TARGET_SECONDS),
  };
}
