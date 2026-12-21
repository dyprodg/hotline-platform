// Writes .br and .gz next to every compressible file in dist/. wallboard-api
// picks one by Accept-Encoding, so nothing is compressed at run time. The
// DuckDB engine shrinks from 36 MB to a fraction of that.
import { readdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { dirname, extname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { brotliCompress, constants, gzip } from "node:zlib";

const dist = join(dirname(fileURLToPath(import.meta.url)), "../dist");
const types = new Set([".html", ".js", ".css", ".svg", ".wasm", ".txt"]);

const files = readdirSync(dist, { recursive: true, encoding: "utf8" })
  .map((name) => join(dist, name))
  .filter((file) => types.has(extname(file)) && statSync(file).size > 1024);

await Promise.all(
  files.map(async (file) => {
    const data = readFileSync(file);
    // The highest level takes minutes on the engine for a few percent.
    const quality = data.length > 5_000_000 ? 9 : 11;
    const [br, gz] = await Promise.all([
      promisify(brotliCompress)(data, {
        params: { [constants.BROTLI_PARAM_QUALITY]: quality, [constants.BROTLI_PARAM_SIZE_HINT]: data.length },
      }),
      promisify(gzip)(data, { level: 9 }),
    ]);
    writeFileSync(`${file}.br`, br);
    writeFileSync(`${file}.gz`, gz);
    console.log(`${file.slice(dist.length + 1)}: ${data.length} -> br ${br.length}, gz ${gz.length}`);
  }),
);
