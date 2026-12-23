// Contrast of the design tokens, in both themes: text pairs at 4.5:1, marks
// (glyphs, lines, focus) at 3:1 (WCAG 2.2 AA). Reads tokens.css itself and
// converts OKLCH to sRGB, without a dependency.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

const css = readFileSync(join(process.cwd(), "src/tokens.css"), "utf8");

type Rgb = [number, number, number]; // linear sRGB, 0..1

function oklch(l: number, c: number, h: number): Rgb {
  const a = c * Math.cos((h * Math.PI) / 180);
  const b = c * Math.sin((h * Math.PI) / 180);
  const lc = (l + 0.3963377774 * a + 0.2158037573 * b) ** 3;
  const mc = (l - 0.1055613458 * a - 0.0638541728 * b) ** 3;
  const sc = (l - 0.0894841775 * a - 1.291485548 * b) ** 3;
  const clamp = (v: number) => Math.min(1, Math.max(0, v));
  return [
    clamp(4.0767416621 * lc - 3.3077115913 * mc + 0.2309699292 * sc),
    clamp(-1.2684380046 * lc + 2.6097574011 * mc - 0.3413193965 * sc),
    clamp(-0.0041960863 * lc - 0.7034186147 * mc + 1.707614701 * sc),
  ];
}

function hex(text: string): Rgb {
  const n = Number.parseInt(text.slice(1), 16);
  const lin = (v: number) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4);
  return [lin(((n >> 16) & 255) / 255), lin(((n >> 8) & 255) / 255), lin((n & 255) / 255)];
}

function color(text: string): Rgb {
  if (text.startsWith("#")) return hex(text);
  const m = /^oklch\(([\d.]+)%\s+([\d.]+)\s+([\d.]+)\)$/.exec(text);
  if (!m) throw new Error(`cannot read ${text}`);
  return oklch(Number(m[1]) / 100, Number(m[2]), Number(m[3]));
}

/** The token's light and dark colour, following var() aliases. */
function token(name: string): { light: Rgb; dark: Rgb } {
  const m = new RegExp(`\\s--${name}:\\s*([^;]+);`).exec(css);
  if (!m) throw new Error(`no token --${name}`);
  const value = (m[1] ?? "").trim();
  const alias = /^var\(--([\w-]+)\)$/.exec(value);
  if (alias) return token(alias[1] ?? "");
  const pair = /^light-dark\((.+?\)|#\w+),\s*(.+)\)$/.exec(value);
  if (!pair) throw new Error(`--${name} is not a light-dark() pair: ${value}`);
  return { light: color((pair[1] ?? "").trim()), dark: color((pair[2] ?? "").trim()) };
}

const luminance = ([r, g, b]: Rgb) => 0.2126 * r + 0.7152 * g + 0.0722 * b;
function contrast(a: Rgb, b: Rgb): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number];
  return (hi + 0.05) / (lo + 0.05);
}

const SURFACES = ["bg-0", "bg-1", "bg-2", "bg-3"];
const TEXT = ["ink-1", "ink-2", "ink-3", "c-ok", "c-warn-ink", "c-breach-ink", "c-info", "c-ai", "c-sim", "accent-ink"];
const MARKS = ["c-ok", "c-warn", "c-breach", "c-info", "c-r1", "c-r2", "c-ai", "c-human", "c-voice", "c-chat", "c-email", "c-portal", "c-sim"];

describe.each(["light", "dark"] as const)("%s theme", (theme) => {
  for (const surface of SURFACES) {
    it(`keeps text at 4.5:1 on --${surface}`, () => {
      const ground = token(surface)[theme];
      const low = TEXT.map((t) => [t, contrast(token(t)[theme], ground)] as const).filter(([, r]) => r < 4.5);
      expect(low).toEqual([]);
    });
  }

  it("keeps marks at 3:1 on panels", () => {
    const ground = token("bg-2")[theme];
    const low = MARKS.map((t) => [t, contrast(token(t)[theme], ground)] as const).filter(([, r]) => r < 3);
    expect(low).toEqual([]);
  });

  it("steps the surfaces apart in the dark", () => {
    if (theme === "light") return;
    const steps = ["bg-inset", "bg-0", "bg-1", "bg-2", "bg-3", "bg-4"].map((t) => luminance(token(t).dark));
    for (let i = 1; i < steps.length; i++) expect(steps[i]).toBeGreaterThan(steps[i - 1] ?? 1);
  });
});
