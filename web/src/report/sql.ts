// The key figures as SQL over the table that hotline-sim exports (see
// internal/export in the Go code). The definitions mirror internal/kpi: sum
// the counters of the selected rows, then divide. The end-to-end tests compare
// the results with the figures Go computes.
//
// Values chosen by the user are always bound as parameters.

export interface Filter {
  day: string | null;
  queue: string | null;
}

export interface Query {
  sql: string;
  params: string[];
}

/** Columns the page needs; anything else is ignored. */
export const REQUIRED_COLUMNS = [
  "record",
  "day",
  "minute",
  "queue_id",
  "intent",
  "sl_target",
  "sl_threshold_ms",
  "offered",
  "answered",
  "answered_in_sl",
  "abandoned",
  "short_abandoned",
  "flow_out",
  "transfers",
  "handled",
  "answer_wait_ms",
  "talk_ms",
  "acw_ms",
  "idle_us",
  "interacting_us",
  "contacts",
  "repeats",
  "agent_handled",
  "resolved",
  "surveys",
  "csat_sum",
] as const;

type Column = (typeof REQUIRED_COLUMNS)[number];

// DOUBLE holds every sum exactly (they stay below 2^53) and reaches
// JavaScript as a plain number. An empty selection adds up to zero.
const sum = (...columns: Column[]) => `coalesce(sum(${columns.join(" + ")}), 0)::DOUBLE`;
// NULL, not zero, when there is nothing to divide by.
const ratio = (a: string, b: string) => `${a} / nullif(${b}, 0)`;

const ENDED = sum("answered", "abandoned");

const QUEUE_FIGURES = `
  ${sum("offered")} AS offered,
  ${sum("answered")} AS answered,
  ${sum("abandoned")} AS abandoned,
  ${sum("transfers")} AS transfers,
  ${sum("flow_out")} AS overflow,
  ${ratio(sum("answered_in_sl"), `(${ENDED} - ${sum("short_abandoned")})`)} AS "serviceLevel",
  ${ratio(sum("abandoned"), ENDED)} AS "abandonRate",
  ${ratio(sum("answer_wait_ms"), sum("answered"))} AS "asaMs",
  ${ratio(sum("talk_ms", "acw_ms"), sum("handled"))} AS "ahtMs"`;

const OUTCOME_FIGURES = `
  ${sum("contacts")} AS contacts,
  ${ratio(sum("resolved"), sum("agent_handled"))} AS "firstContactResolution",
  ${ratio(sum("repeats"), sum("contacts"))} AS "repeatShare",
  ${ratio(sum("csat_sum"), sum("surveys"))} AS csat,
  ${sum("surveys")} AS surveys`;

function where(record: "queue" | "outcomes" | null, filter: Partial<Filter>): { clause: string; params: string[] } {
  const conditions: string[] = [];
  const params: string[] = [];
  if (record) conditions.push(`record = '${record}'`);
  if (filter.day) {
    conditions.push("day = ?");
    params.push(filter.day);
  }
  if (filter.queue) {
    conditions.push("queue_id = ?");
    params.push(filter.queue);
  }
  return { clause: conditions.length > 0 ? `WHERE ${conditions.join(" AND ")}` : "", params };
}

export function queueTotals(filter: Filter): Query {
  const { clause, params } = where("queue", filter);
  return { sql: `SELECT ${QUEUE_FIGURES} FROM report ${clause}`, params };
}

/** Occupancy, resolution and satisfaction. They have no queue, see Go. */
export function hotlineTotals({ day }: Filter): Query {
  const { clause, params } = where(null, { day });
  return {
    sql: `SELECT ${ratio(sum("interacting_us"), sum("idle_us", "interacting_us"))} AS occupancy, ${OUTCOME_FIGURES}
      FROM report ${clause}`,
    params,
  };
}

export function byQueue(filter: Filter): Query {
  const { clause, params } = where("queue", filter);
  return {
    sql: `SELECT queue_id AS key, max(sl_target) AS "slTarget", max(sl_threshold_ms)::DOUBLE AS "slThresholdMs", ${QUEUE_FIGURES}
      FROM report ${clause} GROUP BY queue_id ORDER BY queue_id`,
    params,
  };
}

/** One row per local hour within a day, otherwise one per day. */
export function overTime(filter: Filter, unit: "hour" | "day"): Query {
  const { clause, params } = where("queue", filter);
  const key = unit === "hour" ? "lpad((minute // 60)::VARCHAR, 2, '0')" : "day";
  return { sql: `SELECT ${key} AS key, ${QUEUE_FIGURES} FROM report ${clause} GROUP BY 1 ORDER BY 1`, params };
}

export function byIntent({ day }: Filter): Query {
  const { clause, params } = where("outcomes", { day });
  return {
    sql: `SELECT intent AS key, ${OUTCOME_FIGURES} FROM report ${clause} GROUP BY intent ORDER BY contacts DESC, intent`,
    params,
  };
}

export const DAYS = "SELECT DISTINCT day AS key FROM report WHERE record = 'queue' ORDER BY day";
export const QUEUES = "SELECT DISTINCT queue_id AS key FROM report WHERE record = 'queue' ORDER BY queue_id";

/** Names the required columns a file lacks. */
export function missingColumns(present: string[]): string[] {
  return REQUIRED_COLUMNS.filter((column) => !present.includes(column));
}
