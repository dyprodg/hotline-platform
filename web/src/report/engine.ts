// DuckDB in the browser. Everything runs on the visitor's machine: a chosen
// file is never uploaded.
//
// This is the single-threaded build with WebAssembly exceptions ("eh"), which
// every current browser supports. The threaded build would need
// SharedArrayBuffer and thus cross-origin isolation headers, for no gain on a
// table of a few thousand rows.
import { AsyncDuckDB, type AsyncDuckDBConnection, VoidLogger } from "@duckdb/duckdb-wasm";
import workerUrl from "@duckdb/duckdb-wasm/dist/duckdb-browser-eh.worker.js?url";
import wasmUrl from "@duckdb/duckdb-wasm/dist/duckdb-eh.wasm?url";

import { FileError } from "./errors.ts";
import {
  byIntent,
  byQueue,
  DAYS,
  type Filter,
  hotlineTotals,
  missingColumns,
  overTime,
  type Query,
  QUEUES,
  queueTotals,
} from "./sql.ts";

export interface QueueFigures {
  offered: number;
  answered: number;
  abandoned: number;
  transfers: number;
  overflow: number;
  serviceLevel: number | null;
  abandonRate: number | null;
  asaMs: number | null;
  ahtMs: number | null;
}

export interface OutcomeFigures {
  contacts: number;
  firstContactResolution: number | null;
  repeatShare: number | null;
  csat: number | null;
  surveys: number;
}

export interface Report {
  filter: Filter;
  unit: "hour" | "day";
  totals: QueueFigures & OutcomeFigures & { occupancy: number | null };
  queues: (QueueFigures & { key: string; slTarget: number; slThresholdMs: number })[];
  time: (QueueFigures & { key: string })[];
  intents: (OutcomeFigures & { key: string })[];
}

export interface Dataset {
  scenario: string | null;
  days: string[];
  queues: string[];
}

export interface Engine {
  /** Replaces the table. If the file is no report, the old table stays. */
  load(data: Uint8Array): Promise<Dataset>;
  report(filter: Filter, days: string[]): Promise<Report>;
}


const MAX_BYTES = 100 * 1024 * 1024;

export async function startEngine(): Promise<Engine> {
  const db = new AsyncDuckDB(new VoidLogger(), new Worker(workerUrl));
  await db.instantiate(wasmUrl);
  const connection = await db.connect();
  // Without this DuckDB would load its Parquet reader from the internet.
  await connection.query(`SET custom_extension_repository = '${location.origin}/duckdb'`);
  await connection.query(`LOAD parquet`);
  return new DuckDBEngine(db, connection);
}

class DuckDBEngine implements Engine {
  readonly #db: AsyncDuckDB;
  readonly #connection: AsyncDuckDBConnection;
  #files = 0;

  constructor(db: AsyncDuckDB, connection: AsyncDuckDBConnection) {
    this.#db = db;
    this.#connection = connection;
  }

  async load(data: Uint8Array): Promise<Dataset> {
    if (data.length > MAX_BYTES) throw new FileError("The file is larger than 100 MB.");
    if (new TextDecoder().decode(data.subarray(0, 4)) !== "PAR1") throw new FileError("This is not a Parquet file.");

    const file = `report-${++this.#files}.parquet`;
    await this.#db.registerFileBuffer(file, data);
    try {
      const columns = await this.#rows<{ column_name: string }>({
        sql: `DESCRIBE SELECT * FROM read_parquet('${file}')`,
        params: [],
      });
      const missing = missingColumns(columns.map((c) => c.column_name));
      if (missing.length > 0) {
        throw new FileError(`This is not a report from hotline-sim. Missing columns: ${missing.join(", ")}.`);
      }
      await this.#connection.query(`CREATE OR REPLACE TABLE report AS SELECT * FROM read_parquet('${file}')`);
      const meta = await this.#rows<{ value: string }>({
        sql: `SELECT decode(value) AS value FROM parquet_kv_metadata('${file}') WHERE decode(key) = 'hotline.scenario'`,
        params: [],
      });
      return {
        scenario: meta[0]?.value ?? null,
        days: await this.#keys(DAYS),
        queues: await this.#keys(QUEUES),
      };
    } catch (error) {
      if (error instanceof FileError) throw error;
      throw new FileError("The file is damaged or cannot be read.", { cause: error });
    } finally {
      await this.#db.dropFile(file);
    }
  }

  async report(filter: Filter, days: string[]): Promise<Report> {
    const unit = filter.day || days.length < 2 ? "hour" : "day";
    const [queue] = await this.#rows<QueueFigures>(queueTotals(filter));
    const [hotline] = await this.#rows<OutcomeFigures & { occupancy: number | null }>(hotlineTotals(filter));
    if (!queue || !hotline) throw new Error("a total without a row");
    return {
      filter,
      unit,
      totals: { ...queue, ...hotline },
      queues: await this.#rows(byQueue(filter)),
      time: await this.#rows(overTime(filter, unit)),
      intents: await this.#rows(byIntent(filter)),
    };
  }

  async #keys(sql: string): Promise<string[]> {
    return (await this.#rows<{ key: string }>({ sql, params: [] })).map((row) => row.key);
  }

  async #rows<T>({ sql, params }: Query): Promise<T[]> {
    const statement = await this.#connection.prepare(sql);
    try {
      return (await statement.query(...params)).toArray().map((row) => row.toJSON() as T);
    } finally {
      await statement.close();
    }
  }
}
