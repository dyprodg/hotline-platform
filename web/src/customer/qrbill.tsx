// The payment part of a Swiss QR-bill, as a pattern only: the square is a
// deterministic picture of the reference, not a scannable code, and the
// creditor IBAN carries the check digits 00, which every banking app
// refuses. The watermark says it once more: NICHT EINZAHLEN.
import { chfExact, qrGroups, swissDate } from "../shop/format.ts";

export interface Invoice {
  id: string;
  customer_id: string;
  period: string;
  status: string;
  due_date: string;
  amount_rappen: number;
  vat_rappen: number;
  subtotal_rappen: number;
  qr_reference: string;
  creditor_iban?: string;
  dunning_level?: number;
  paid_at?: string;
  line_items?: { description: string; total_rappen: number }[];
}

const N = 25;

/** A 25 × 25 pattern from the reference: finder squares, noise, the Swiss cross. */
export function pattern(seed: string): boolean[][] {
  let h = 2166136261;
  for (const ch of seed) h = Math.imul(h ^ ch.charCodeAt(0), 16777619) >>> 0;
  const next = () => {
    h ^= h << 13;
    h ^= h >>> 17;
    h ^= h << 5;
    return (h >>> 0) / 4294967296;
  };
  const grid = Array.from({ length: N }, () => Array.from({ length: N }, () => next() > 0.52));
  const finder = (x0: number, y0: number) => {
    for (let y = 0; y < 7; y++)
      for (let x = 0; x < 7; x++) {
        const ring = x === 0 || y === 0 || x === 6 || y === 6;
        const core = x >= 2 && x <= 4 && y >= 2 && y <= 4;
        (grid[y0 + y] as boolean[])[x0 + x] = ring || core;
      }
    for (let i = -1; i <= 7; i++)
      for (const [x, y] of [
        [x0 + i, y0 + 7],
        [x0 + 7, y0 + i],
        [x0 + i, y0 - 1],
        [x0 - 1, y0 + i],
      ] as const) {
        const row = grid[y];
        if (row && x >= 0 && x < N) row[x] = false;
      }
  };
  finder(0, 0);
  finder(N - 7, 0);
  finder(0, N - 7);
  for (let y = 9; y <= 15; y++) for (let x = 9; x <= 15; x++) (grid[y] as boolean[])[x] = false;
  return grid;
}

const STATUS: Record<string, string> = {
  open: "offen",
  paid: "bezahlt",
  overdue: "überfällig",
  reminder_1: "1. Mahnung",
  reminder_2: "2. Mahnung",
  dunning_suspended: "gesperrt (Mahnung)",
  credited: "gutgeschrieben",
};

export const invoiceStatus = (s: string) => STATUS[s] ?? s;

export const isOpen = (inv: Invoice) => inv.status !== "paid" && inv.status !== "credited";

export function QRBill({ invoice, payer }: { invoice: Invoice; payer: string }) {
  const grid = pattern(invoice.qr_reference || invoice.id);
  return (
    <figure class="cp-qr" data-testid="qr-bill">
      <p class="cp-watermark" aria-hidden="true">
        MUSTER · NICHT EINZAHLEN
      </p>
      <div class="cp-qr-receipt">
        <p class="cp-qr-title">Empfangsschein</p>
        <p class="cp-qr-k">Konto / Zahlbar an</p>
        <p>
          {invoice.creditor_iban ?? "CH00 0070 0110 0061 1600 2"}
          <br />
          HelvetiaTel AG (fiktiv)
        </p>
        <p class="cp-qr-k">Referenz</p>
        <p class="cp-mono">{qrGroups(invoice.qr_reference)}</p>
        <p class="cp-qr-k">Zahlbar durch</p>
        <p>{payer}</p>
        <p class="cp-qr-k">Währung · Betrag</p>
        <p class="cp-mono">CHF {chfExact(invoice.amount_rappen).replace("CHF ", "")}</p>
      </div>
      <div class="cp-qr-part">
        <p class="cp-qr-title">Zahlteil</p>
        <svg class="cp-qr-code" viewBox={`0 0 ${N} ${N}`} role="img" aria-label="Muster eines QR-Codes, nicht scanbar">
          <rect width={N} height={N} class="cp-qr-bg" />
          {grid.flatMap((row, y) => row.map((on, x) => (on ? <rect key={`${x}-${y}`} x={x} y={y} width="1" height="1" /> : null)))}
          <rect x="10" y="10" width="5" height="5" class="cp-qr-flag" />
          <path d="M12.1 10.8h0.8v1.3h1.3v0.8h-1.3v1.3h-0.8v-1.3h-1.3v-0.8h1.3z" class="cp-qr-cross" />
        </svg>
        <p class="cp-fine">Muster-QR, nicht scanbar. IBAN mit Prüfziffer 00: keine Bank nimmt sie an.</p>
      </div>
      <div class="cp-qr-info">
        <p class="cp-qr-k">Rechnung</p>
        <p>
          {invoice.id} · {invoice.period}
        </p>
        <p class="cp-qr-k">Fällig</p>
        <p>{swissDate(invoice.due_date)}</p>
        <p class="cp-qr-k">Betrag inkl. MWST</p>
        <p class="cp-mono">
          {chfExact(invoice.amount_rappen)} (MWST {chfExact(invoice.vat_rappen)})
        </p>
        <p class="cp-qr-k">Zusätzliche Informationen</p>
        <p>DEMO – KEINE ZAHLUNG</p>
      </div>
    </figure>
  );
}
