// Numbers, durations and names, formatted the same way on both pages. A
// missing figure (null) is a dash: "no data" must not look like zero.
const NONE = "–";
const LOCALE = "en-CH";

// The hotline's time zone. The figures belong to its day, not the viewer's.
const HOTLINE_ZONE = "Europe/Zurich";

const integer = new Intl.NumberFormat(LOCALE, { maximumFractionDigits: 0 });
const oneDecimal = new Intl.NumberFormat(LOCALE, { minimumFractionDigits: 1, maximumFractionDigits: 1 });
const twoDecimals = new Intl.NumberFormat(LOCALE, { minimumFractionDigits: 2, maximumFractionDigits: 2 });

export type Figure = number | null | undefined;

const missing = (value: Figure): value is null | undefined => value == null || !Number.isFinite(value);

// Browsers and Node disagree on the Swiss group separator; use the typographic one.
export const formatCount = (value: Figure) => (missing(value) ? NONE : integer.format(value).replaceAll("'", "’"));

export const formatPercent = (share: Figure) => (missing(share) ? NONE : `${oneDecimal.format(share * 100)}%`);

export const formatScore = (value: Figure) => (missing(value) ? NONE : twoDecimals.format(value));

/** Milliseconds as "11s", "6m 19s" or "1h 05m". */
export function formatDuration(ms: Figure): string {
  if (missing(ms)) return NONE;
  const seconds = Math.round(ms / 1000);
  const two = (n: number) => String(n).padStart(2, "0");
  if (seconds < 60) return `${seconds}s`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m ${two(seconds % 60)}s`;
  return `${Math.floor(seconds / 3600)}h ${two(Math.floor((seconds % 3600) / 60))}m`;
}

const moment = new Intl.DateTimeFormat(LOCALE, {
  timeZone: HOTLINE_ZONE,
  weekday: "short",
  day: "numeric",
  month: "short",
  year: "numeric",
  hour: "2-digit",
  minute: "2-digit",
  hourCycle: "h23",
});

export const formatMoment = (iso: string | null) =>
  iso && !Number.isNaN(Date.parse(iso)) ? moment.format(new Date(iso)) : NONE;

const dayLong = new Intl.DateTimeFormat(LOCALE, {
  timeZone: "UTC",
  weekday: "long",
  day: "numeric",
  month: "long",
  year: "numeric",
});
const dayShort = new Intl.DateTimeFormat(LOCALE, { timeZone: "UTC", weekday: "short", day: "numeric" });

const dayRange = new Intl.DateTimeFormat(LOCALE, { timeZone: "UTC", day: "numeric", month: "short", year: "numeric" });

/** Two calendar days as a short range, "5–10 Jan 2026". */
export const formatPeriod = (first: string, last: string) =>
  dayRange.formatRange(new Date(`${first}T00:00:00Z`), new Date(`${last}T00:00:00Z`));

/** A calendar day "2026-01-05", which has no time zone. */
export const formatDay = (day: string) => dayLong.format(new Date(`${day}T00:00:00Z`));
export const formatDayShort = (day: string) => dayShort.format(new Date(`${day}T00:00:00Z`));

/** "q-billing" becomes "Billing". */
export function formatName(id: string): string {
  const name = id.replace(/^q-/, "").replaceAll("-", " ");
  return name.charAt(0).toUpperCase() + name.slice(1);
}

const chf = new Intl.NumberFormat(LOCALE, { minimumFractionDigits: 2, maximumFractionDigits: 2 });

/** Rappen as "CHF 120.00"; negative amounts keep their sign. */
export const formatCHF = (rappen: Figure) =>
  missing(rappen) ? NONE : `CHF ${chf.format(rappen / 100).replaceAll("'", "’")}`;
