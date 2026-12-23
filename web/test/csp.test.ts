// wallboard-api sends style-src 'self': a style attribute or injected HTML
// would be refused by the browser (internal/app/wallboard/static.go). Dynamic
// values go through CSSOM (element.style.setProperty) or SVG attributes.
import { readdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, it } from "vitest";

import { HEIGHT, WIDTH } from "../src/flow/model.ts";

const src = join(process.cwd(), "src");
const files = readdirSync(src, { recursive: true, encoding: "utf8" }).filter((f) => f.endsWith(".tsx"));

it("has no style attribute and no injected HTML in any component", () => {
  expect(files.length).toBeGreaterThan(20);
  const found = files.flatMap((file) =>
    readFileSync(join(src, file), "utf8")
      .split("\n")
      .flatMap((line, i) => (/\bstyle=|dangerouslySetInnerHTML/.test(line) ? [`${file}:${i + 1}`] : [])),
  );
  expect(found).toEqual([]);
});

it("keeps the flow stage at the ratio of the model", () => {
  const css = readFileSync(join(src, "flow/flow.css"), "utf8");
  expect(css).toMatch(new RegExp(`\\.flow-stage \\{[^}]*aspect-ratio: ${WIDTH} / ${HEIGHT};`));
});
