// The snapshot as /api/v1/snapshot and /api/v1/stream send it: protobuf JSON,
// in which 64-bit integers are strings.
export interface Totals {
  offered: number;
  answered: number;
  abandoned: number;
  /** null while there is nothing to divide by. */
  serviceLevel: number | null;
  abandonRate: number | null;
  asaMs: number | null;
  ahtMs: number | null;
}

export interface Queue {
  id: string;
  waiting: number;
  longestWaitMs: number;
  today: Totals;
  interval: Totals;
}

export interface Snapshot {
  asOf: string | null;
  queues: Queue[];
  agents: {
    loggedIn: number;
    idle: number;
    interacting: number;
    offQueue: number;
    onBreak: number;
    meal: number;
    occupancyToday: number | null;
  };
  today: Totals & { firstContactResolution: number | null; csat: number | null };
}

type Json = Record<string, unknown>;

const object = (value: unknown): Json =>
  typeof value === "object" && value !== null && !Array.isArray(value) ? (value as Json) : {};

function number(value: unknown): number {
  const n = typeof value === "string" && value !== "" ? Number(value) : value;
  return typeof n === "number" && Number.isFinite(n) ? n : 0;
}

function totals(value: unknown): Totals {
  const t = object(value);
  const answered = number(t["answered"]);
  const abandoned = number(t["abandoned"]);
  const ended = answered + abandoned > 0;
  return {
    offered: number(t["offered"]),
    answered,
    abandoned,
    serviceLevel: ended ? number(t["serviceLevel"]) : null,
    abandonRate: ended ? number(t["abandonRate"]) : null,
    asaMs: answered > 0 ? number(t["asaMs"]) : null,
    ahtMs: number(t["handled"]) > 0 ? number(t["ahtMs"]) : null,
  };
}

/** Reads a snapshot; throws when the input is not one. */
export function parseSnapshot(text: string): Snapshot {
  const s = object(JSON.parse(text));
  if (!("events" in s) || !Array.isArray(s["queues"])) throw new Error("not a snapshot");
  const agents = object(s["agents"]);
  const today = object(s["today"]);
  const occupancy = number(agents["occupancyToday"]);
  const csat = number(today["csatAverage"]);
  return {
    asOf: typeof s["asOf"] === "string" ? s["asOf"] : null,
    queues: s["queues"].map((value: unknown) => {
      const q = object(value);
      return {
        id: String(q["queueId"] ?? ""),
        waiting: number(q["waiting"]),
        longestWaitMs: number(q["longestWaitMs"]),
        today: totals(q["today"]),
        interval: totals(q["interval"]),
      };
    }),
    agents: {
      loggedIn: number(agents["loggedIn"]),
      idle: number(agents["idle"]),
      interacting: number(agents["interacting"]),
      offQueue: number(agents["offQueue"]),
      onBreak: number(agents["onBreak"]),
      meal: number(agents["meal"]),
      occupancyToday: occupancy > 0 ? occupancy : null,
    },
    today: {
      ...totals(today["allQueues"]),
      firstContactResolution: number(today["contactsClosed"]) > 0 ? number(today["firstContactResolution"]) : null,
      csat: csat > 0 ? csat : null, // scores start at 1
    },
  };
}

/** Sums of the running interval. Ratios cannot be added up across queues. */
export function intervalTotals(queues: Queue[]) {
  const sum = (pick: (t: Totals) => number) => queues.reduce((n, q) => n + pick(q.interval), 0);
  return { offered: sum((t) => t.offered), answered: sum((t) => t.answered), abandoned: sum((t) => t.abandoned) };
}
