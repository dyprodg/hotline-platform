// When a figure of the wallboard is on target, worth watching or in breach.
// Pure functions, shared by the tiles, the queue rows and the tests. The
// service-level target is the Erlang model's (80 % in 20 s); the rest are
// common contact-centre limits. A tone never stands alone on screen: it
// comes with a glyph and a word.
import type { Figure } from "../format.ts";
import { TARGET_LEVEL, TARGET_SECONDS } from "./erlang.ts";

export type Tone = "ok" | "warn" | "breach";

const known = (value: Figure): value is number => value != null && Number.isFinite(value);

/** Higher is better: on target from `ok`, a warning from `warn`. */
const high =
  (ok: number, warn: number) =>
  (value: Figure): Tone | undefined =>
    known(value) ? (value >= ok ? "ok" : value >= warn ? "warn" : "breach") : undefined;

/** Lower is better: on target up to `ok`, a warning up to `warn`. */
const low =
  (ok: number, warn: number) =>
  (value: Figure): Tone | undefined =>
    known(value) ? (value <= ok ? "ok" : value <= warn ? "warn" : "breach") : undefined;

export const TONE = {
  serviceLevel: high(TARGET_LEVEL, TARGET_LEVEL - 0.1),
  abandonRate: low(0.05, 0.08),
  waitMs: low(TARGET_SECONDS * 1000, 3 * TARGET_SECONDS * 1000),
  occupancy: low(0.85, 0.92),
  fcr: high(0.75, 0.65),
  csat: high(4, 3.5),
};

export const GLYPH: Record<Tone, string> = { ok: "●", warn: "▲", breach: "■" };
export const TONE_TEXT: Record<Tone, string> = { ok: "on target", warn: "watch", breach: "breach" };

const RANK: Record<Tone, number> = { breach: 0, warn: 1, ok: 2 };

/** The worse of several tones; unknown ones do not count. */
export function worst(...tones: (Tone | undefined)[]): Tone | undefined {
  return tones.reduce<Tone | undefined>((a, b) => (!a ? b : !b ? a : RANK[b] < RANK[a] ? b : a), undefined);
}

/** Sort key: breach first, unknown last. */
export const rank = (tone: Tone | undefined) => (tone ? RANK[tone] : 3);

/** Waiting contacts as one of four heat steps, none for an empty queue. */
export const heat = (waiting: number) => (waiting <= 0 ? undefined : waiting < 2 ? 1 : waiting < 4 ? 2 : waiting < 7 ? 3 : 4);
