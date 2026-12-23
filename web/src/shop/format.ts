// Swiss price typography: "CHF 1’234.50", round amounts as "CHF 49.–".
// Money is in Rappen (1 CHF = 100 Rappen).
const group = (n: number) => String(n).replace(/\B(?=(\d{3})+(?!\d))/g, "’");

/** A price; round francs end in ".–". */
export function chf(rappen: number): string {
  const sign = rappen < 0 ? "−" : "";
  const abs = Math.abs(Math.round(rappen));
  const cents = abs % 100;
  return `${sign}CHF ${group(Math.floor(abs / 100))}.${cents === 0 ? "–" : String(cents).padStart(2, "0")}`;
}

/** A price with both decimals, for VAT and invoices: "CHF 9.89". */
export function chfExact(rappen: number): string {
  const sign = rappen < 0 ? "−" : "";
  const abs = Math.abs(Math.round(rappen));
  return `${sign}CHF ${group(Math.floor(abs / 100))}.${String(abs % 100).padStart(2, "0")}`;
}

/** Basis points as a Swiss percentage: 810 → "8.1 %". */
export const vatRate = (bps: number) => `${(bps / 100).toFixed(1).replace(/\.0$/, "")} %`;

/** A QR reference in groups of five from the right, as printed on a QR-bill. */
export function qrGroups(ref: string): string {
  const head = ref.length % 5;
  const parts = head ? [ref.slice(0, head)] : [];
  for (let i = head; i < ref.length; i += 5) parts.push(ref.slice(i, i + 5));
  return parts.join(" ");
}

/** A date as "23.12.2026". */
export function swissDate(iso: string): string {
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(iso);
  return m ? `${m[3]}.${m[2]}.${m[1]}` : iso;
}
