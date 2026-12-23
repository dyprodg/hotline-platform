// Fails the build when the shell (script and stylesheet) or the flow chunk
// outgrows its budget (gzip, as served). Every other page is a chunk of its
// own and loads on demand; the shell is what every visitor pays for on the
// first page.
import { readdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { gzipSync } from "node:zlib";

const dist = join(dirname(fileURLToPath(import.meta.url)), "../dist");
const assets = join(dist, "assets");

const BUDGETS: { name: string; match: (file: string) => boolean; max: number }[] = [];

const html = readFileSync(join(dist, "index.html"), "utf8");
const entry = /<script type="module"[^>]*src="\/assets\/([^"]+\.js)"/.exec(html)?.[1];
if (!entry) throw new Error("no entry script in dist/index.html");
const styles = /<link rel="stylesheet"[^>]*href="\/assets\/([^"]+\.css)"/.exec(html)?.[1];
if (!styles) throw new Error("no entry stylesheet in dist/index.html");
BUDGETS.push({ name: "shell", match: (f) => f === entry, max: 18_000 });
// Tokens, frame and wallboard; every other page brings its own stylesheet.
BUDGETS.push({ name: "shell css", match: (f) => f === styles, max: 9_000 });
BUDGETS.push({ name: "flow", match: (f) => /^flow-[\w-]+\.js$/.test(f), max: 8_000 });

let failed = false;
const files = readdirSync(assets);
for (const budget of BUDGETS) {
  const file = files.find(budget.match);
  if (!file) {
    console.error(`budget ${budget.name}: no chunk found`);
    failed = true;
    continue;
  }
  const size = gzipSync(readFileSync(join(assets, file)), { level: 9 }).length;
  const ok = size <= budget.max;
  console.log(`budget ${budget.name}: ${file} ${size} B gz of ${budget.max} B ${ok ? "ok" : "OVER"}`);
  failed ||= !ok;
}
if (failed) process.exit(1);
