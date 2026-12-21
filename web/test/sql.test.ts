// @vitest-environment node
//
// Runs the queries in the real engine on a handful of rows that can be
// checked by hand. The end-to-end test compares a full week with Go.
import { createRequire } from "node:module";

import { createDuckDB, type DuckDBConnection, NODE_RUNTIME, VoidLogger } from "@duckdb/duckdb-wasm/blocking";
import { beforeAll, describe, expect, it } from "vitest";

import {
  byIntent,
  byQueue,
  hotlineTotals,
  missingColumns,
  overTime,
  type Query,
  queueTotals,
  REQUIRED_COLUMNS,
} from "../src/report/sql.ts";

let connection: DuckDBConnection;

type Row = Partial<Record<(typeof REQUIRED_COLUMNS)[number], string | number>>;

const TEXT = ["record", "day", "queue_id", "intent"];
const MONDAY = "2026-01-05";
const TUESDAY = "2026-01-06";

const queue = (day: string, minute: number, id: string, row: Row): Row => ({
  record: "queue",
  day,
  minute,
  queue_id: id,
  sl_target: 0.8,
  sl_threshold_ms: 20_000,
  ...row,
});

const ROWS: Row[] = [
  queue(MONDAY, 600, "q-a", { offered: 10, answered: 8, answered_in_sl: 6, abandoned: 2, short_abandoned: 1, answer_wait_ms: 80_000, handled: 4, talk_ms: 400_000, acw_ms: 40_000 }),
  queue(MONDAY, 645, "q-a", { offered: 2, answered: 2, answered_in_sl: 2, answer_wait_ms: 4000, handled: 2, talk_ms: 100_000, acw_ms: 20_000, transfers: 1 }),
  queue(MONDAY, 660, "q-b", { offered: 5, answered: 5, answered_in_sl: 5, flow_out: 3 }),
  queue(TUESDAY, 600, "q-b", { offered: 1, abandoned: 1, short_abandoned: 1 }),
  { record: "agents", day: MONDAY, minute: 600, idle_us: 1_000_000, interacting_us: 3_000_000 },
  { record: "agents", day: TUESDAY, minute: 600, idle_us: 4_000_000 },
  { record: "outcomes", day: MONDAY, minute: 600, intent: "billing", contacts: 10, repeats: 1, agent_handled: 8, resolved: 6, surveys: 2, csat_sum: 9 },
  { record: "outcomes", day: MONDAY, minute: 600, intent: "moving", contacts: 12, agent_handled: 2, resolved: 2 },
];

function rows({ sql, params }: Query) {
  const statement = connection.prepare(sql);
  try {
    return statement
      .query(...params)
      .toArray()
      .map((row) => row.toJSON());
  } finally {
    statement.close();
  }
}

beforeAll(async () => {
  const require = createRequire(import.meta.url);
  const file = (name: string) => require.resolve(`@duckdb/duckdb-wasm/dist/${name}`);
  const bundle = { mainModule: file("duckdb-eh.wasm"), mainWorker: "" };
  const db = await createDuckDB({ mvp: bundle, eh: bundle }, new VoidLogger(), NODE_RUNTIME);
  await db.instantiate();
  connection = db.connect();
  const columns = REQUIRED_COLUMNS.map((c) => `${c} ${TEXT.includes(c) ? "VARCHAR" : c === "sl_target" ? "DOUBLE" : "BIGINT"}`);
  connection.query(`CREATE TABLE report (${columns.join(", ")})`);
  for (const row of ROWS) {
    const values = REQUIRED_COLUMNS.map((c) => {
      const value = row[c] ?? (TEXT.includes(c) ? "" : 0);
      return typeof value === "string" ? `'${value}'` : value;
    });
    connection.query(`INSERT INTO report VALUES (${values.join(", ")})`);
  }
});

describe("KPI queries", () => {
  it("divide sums, and leave short abandons out of the service level", () => {
    expect(rows(queueTotals({ day: MONDAY, queue: "q-a" }))).toEqual([
      {
        offered: 12,
        answered: 10,
        abandoned: 2,
        transfers: 1,
        overflow: 0,
        serviceLevel: 8 / 11,
        abandonRate: 2 / 12,
        asaMs: 8400,
        ahtMs: 560_000 / 6,
      },
    ]);
  });

  it("add up all days and queues without a filter", () => {
    expect(rows(queueTotals({ day: null, queue: null }))[0]).toMatchObject({ offered: 18, answered: 15, abandoned: 3, overflow: 3 });
  });

  it("return null instead of dividing by zero", () => {
    expect(rows(queueTotals({ day: TUESDAY, queue: "q-b" }))[0]).toMatchObject({
      offered: 1,
      serviceLevel: null,
      abandonRate: 1,
      asaMs: null,
      ahtMs: null,
    });
    expect(rows(queueTotals({ day: "1999-01-01", queue: null }))[0]).toMatchObject({ offered: 0, abandonRate: null });
  });

  it("compute occupancy and outcomes for the hotline, whatever the queue", () => {
    const monday = { occupancy: 0.75, contacts: 22, firstContactResolution: 0.8, repeatShare: 1 / 22, csat: 4.5, surveys: 2 };
    expect(rows(hotlineTotals({ day: MONDAY, queue: null }))).toEqual([monday]);
    expect(rows(hotlineTotals({ day: MONDAY, queue: "q-a" }))).toEqual([monday]);
    expect(rows(hotlineTotals({ day: TUESDAY, queue: null }))[0]).toMatchObject({ occupancy: 0, csat: null });
  });

  it("group by queue, by time and by reason", () => {
    const all = { day: null, queue: null };
    expect(rows(byQueue(all))).toMatchObject([
      { key: "q-a", offered: 12, slTarget: 0.8, slThresholdMs: 20_000 },
      { key: "q-b", offered: 6 },
    ]);
    expect(rows(overTime(all, "day"))).toMatchObject([
      { key: MONDAY, offered: 17 },
      { key: TUESDAY, offered: 1 },
    ]);
    expect(rows(overTime({ day: MONDAY, queue: null }, "hour"))).toMatchObject([
      { key: "10", offered: 12 },
      { key: "11", offered: 5 },
    ]);
    expect(rows(byIntent(all)).map((row) => row["key"])).toEqual(["moving", "billing"]);
  });

  it("bind filter values instead of pasting them into the SQL", () => {
    const hostile = "x' OR '1'='1";
    const query = queueTotals({ day: hostile, queue: hostile });
    expect(query.sql).not.toContain(hostile);
    expect(query.params).toEqual([hostile, hostile]);
    expect(rows(query)[0]).toMatchObject({ offered: 0 });
  });
});

it("names the columns a foreign file lacks", () => {
  expect(missingColumns([...REQUIRED_COLUMNS, "extra"])).toEqual([]);
  expect(missingColumns(REQUIRED_COLUMNS.filter((c) => c !== "day"))).toEqual(["day"]);
});
