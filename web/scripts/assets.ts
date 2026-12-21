// Prepares the files the build does not get from npm:
//
//   public/data/report.parquet   an ordinary week, exported by hotline-sim
//   public/duckdb/...            the Parquet extension of DuckDB-WASM
//   e2e/fixtures/                Go's own figures for the tests (--fixtures)
//
// HOTLINE_SIM names a built hotline-sim; without it the script uses `go run`.
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const web = join(dirname(fileURLToPath(import.meta.url)), "..");
const repo = join(web, "..");

// DuckDB-WASM does not contain its Parquet reader and would fetch it from
// extensions.duckdb.org in the visitor's browser. It is served from here
// instead. The version is the engine inside @duckdb/duckdb-wasm: change both
// together. DuckDB checks the signature of the file as well.
const EXTENSION = "v1.5.4/wasm_eh/parquet.duckdb_extension.wasm";
const EXTENSION_SHA256 = "4845705bbd69fc9ad52878d96a505c73cae4a6c509822079cc2413e5eb437f95";

const sha256 = (data: Uint8Array) => createHash("sha256").update(data).digest("hex");

async function extension() {
  const file = join(web, "public/duckdb", EXTENSION);
  if (existsSync(file) && sha256(readFileSync(file)) === EXTENSION_SHA256) return;
  const url = `https://extensions.duckdb.org/${EXTENSION}`;
  const response = await fetch(url);
  if (!response.ok) throw new Error(`${url}: HTTP ${response.status}`);
  const data = new Uint8Array(await response.arrayBuffer());
  if (sha256(data) !== EXTENSION_SHA256) throw new Error(`${url}: checksum ${sha256(data)}, expected ${EXTENSION_SHA256}`);
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, data);
}

function simulate(scenario: string, ...outputs: string[]) {
  const args = ["run", "-scenario", `scenarios/${scenario}.yaml`, "-out", "/dev/null", "-report=false", ...outputs];
  const binary = process.env["HOTLINE_SIM"];
  const [command, prefix] = binary ? [binary, []] : ["go", ["run", "./cmd/hotline-sim"]];
  execFileSync(command, [...prefix, ...args], { cwd: repo, stdio: "inherit" });
}

if (process.argv.includes("--fixtures")) {
  const dir = join(web, "e2e/fixtures");
  mkdirSync(dir, { recursive: true });
  simulate("normal-week", "-kpis", join(dir, "normal-week.json"));
  simulate("outage", "-kpis", join(dir, "outage.json"), "-parquet", join(dir, "outage.parquet"));
} else {
  mkdirSync(join(web, "public/data"), { recursive: true });
  simulate("normal-week", "-parquet", join(web, "public/data/report.parquet"));
  await extension();
}
