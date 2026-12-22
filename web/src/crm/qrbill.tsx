// Printable Swiss QR-Bill Dialog (8.1% MWST, 27-digit QR reference, synthetic
// Creditor IBAN, and pure-SVG stylized Swiss-Cross QR mark — zero dependencies).
import { CREDITOR_IBAN, type Customer, type Invoice } from "../api/crm.ts";
import { formatCHF } from "../format.ts";
import { TableBox } from "../ui.tsx";
import { Chip, humanize, Modal, toneOf } from "../workspace/ui.tsx";

/** Formats a 27-digit Swiss QR reference as "XX XXXXX XXXXX XXXXX XXXXX XXXXX". */
export function formatQRReference(ref: string | undefined): string {
  const digits = (ref ?? "").replace(/\D/g, "");
  if (digits.length !== 27) return ref || "–";
  return `${digits.slice(0, 2)} ${digits.slice(2, 7)} ${digits.slice(7, 12)} ${digits.slice(12, 17)} ${digits.slice(17, 22)} ${digits.slice(22, 27)}`;
}

/** Deterministic 29×29 matrix for the stylized Swiss QR-Code emblem. */
export function buildQRMatrix(seed: string): boolean[][] {
  const size = 29;
  const grid: boolean[][] = Array.from({ length: size }, () => Array<boolean>(size).fill(false));

  const set = (r: number, c: number, v: boolean) => {
    const row = grid[r];
    if (row && c >= 0 && c < size) row[c] = v;
  };

  // Three standard 7×7 finder patterns.
  const finder = (top: number, left: number) => {
    for (let r = 0; r < 7; r++) {
      for (let c = 0; c < 7; c++) {
        const edge = r === 0 || r === 6 || c === 0 || c === 6;
        const inner = r >= 2 && r <= 4 && c >= 2 && c <= 4;
        set(top + r, left + c, edge || inner);
      }
    }
  };
  finder(0, 0);
  finder(0, size - 7);
  finder(size - 7, 0);

  // Timing lines.
  for (let i = 8; i < size - 8; i++) {
    set(6, i, i % 2 === 0);
    set(i, 6, i % 2 === 0);
  }

  // Alignment pattern near bottom-right.
  for (let r = 20; r <= 24; r++) {
    for (let c = 20; c <= 24; c++) {
      set(r, c, r === 20 || r === 24 || c === 20 || c === 24 || (r === 22 && c === 22));
    }
  }

  // Deterministic LCG seeded from reference + IBAN + amount.
  let h = 2166136261;
  for (let i = 0; i < seed.length; i++) {
    h ^= seed.charCodeAt(i);
    h = Math.imul(h, 16777619);
  }
  const nextBit = () => {
    h = (Math.imul(h, 1664525) + 1013904223) >>> 0;
    return ((h >>> 24) & 1) === 1;
  };

  const inReserved = (r: number, c: number) =>
    (r < 8 && c < 8) ||
    (r < 8 && c >= size - 8) ||
    (r >= size - 8 && c < 8) ||
    r === 6 ||
    c === 6 ||
    (r >= 20 && r <= 24 && c >= 20 && c <= 24) ||
    (r >= 11 && r <= 17 && c >= 11 && c <= 17); // Swiss Cross center clearance

  for (let r = 0; r < size; r++) {
    for (let c = 0; c < size; c++) {
      if (!inReserved(r, c)) set(r, c, nextBit());
    }
  }
  return grid;
}

function SwissQRMark({ seed }: { seed: string }) {
  const matrix = buildQRMatrix(seed);
  const rects: { x: number; y: number }[] = [];
  for (let r = 0; r < matrix.length; r++) {
    const row = matrix[r];
    if (!row) continue;
    for (let c = 0; c < row.length; c++) {
      if (row[c]) rects.push({ x: c + 2, y: r + 2 });
    }
  }
  return (
    <svg
      class="qrbill-qr"
      viewBox="0 0 33 33"
      role="img"
      aria-label="Stylized Swiss QR-Bill payment code with Swiss cross"
      data-testid="qrbill-svg"
    >
      <rect x="0" y="0" width="33" height="33" fill="#ffffff" />
      {rects.map((p) => (
        <rect key={`${p.x}-${p.y}`} x={p.x} y={p.y} width="1" height="1" fill="#14171a" />
      ))}
      {/* Official Swiss-Cross center emblem (white halo + black box + white cross) */}
      <rect x="13" y="13" width="7" height="7" fill="#ffffff" />
      <rect x="13.8" y="13.8" width="5.4" height="5.4" fill="#14171a" />
      <rect x="15.8" y="14.7" width="1.4" height="3.6" fill="#ffffff" />
      <rect x="14.7" y="15.8" width="3.6" height="1.4" fill="#ffffff" />
    </svg>
  );
}

const vatLabel = (bps: number | undefined) => {
  if (!bps) return "0.0%";
  return `${(bps / 100).toFixed(1)}%`;
};

const plainAmount = (rappen: number) =>
  new Intl.NumberFormat("en-CH", { minimumFractionDigits: 2, maximumFractionDigits: 2 })
    .format(rappen / 100)
    .replaceAll("'", " ");

export function QRBillDialog({ invoice, customer, onClose }: { invoice: Invoice; customer: Customer; onClose: () => void }) {
  const iban = invoice.creditor_iban || CREDITOR_IBAN;
  const formattedRef = formatQRReference(invoice.qr_reference);
  const items = invoice.line_items ?? [];
  const subtotal = invoice.subtotal_rappen ?? Math.max(0, invoice.amount_rappen - (invoice.vat_rappen ?? 0));
  const vat = invoice.vat_rappen ?? 0;
  const seed = `${iban}|${invoice.qr_reference ?? invoice.id}|${invoice.amount_rappen}`;

  return (
    <Modal title={`Swiss QR-Bill · ${invoice.id}`} id="qrbill-title" testId="qrbill-dialog" wide onClose={onClose}>
      <div class="qrbill-sheet">
        <div class="section-aside-row">
          <Chip tone={toneOf(invoice.status)}>{humanize(invoice.status)}</Chip>
          <span class="muted">
            Period {invoice.period} · Due {invoice.due_date}
            {invoice.payment_method ? ` · Paid via ${invoice.payment_method.toUpperCase()}` : ""}
          </span>
        </div>

        <TableBox label="Invoice line items">
          <table>
            <caption>Itemised bill — HelvetiaTel AG (prices include Swiss MWST)</caption>
            <thead>
              <tr>
                <th scope="col">Description</th>
                <th scope="col">Qty</th>
                <th scope="col">Unit</th>
                <th scope="col">MWST</th>
                <th scope="col">Amount</th>
              </tr>
            </thead>
            <tbody>
              {items.length > 0 ? (
                items.map((it, idx) => (
                  <tr key={`${it.description}-${idx}`}>
                    <th scope="row">{it.description}</th>
                    <td>{it.quantity}</td>
                    <td>{formatCHF(it.unit_rappen)}</td>
                    <td>{vatLabel(it.vat_rate_bps)}</td>
                    <td>{formatCHF(it.total_rappen ?? it.quantity * it.unit_rappen)}</td>
                  </tr>
                ))
              ) : (
                <tr>
                  <th scope="row">Monthly subscription charges ({invoice.period})</th>
                  <td>1</td>
                  <td>{formatCHF(invoice.amount_rappen)}</td>
                  <td>8.1%</td>
                  <td>{formatCHF(invoice.amount_rappen)}</td>
                </tr>
              )}
              <tr>
                <th scope="row" colSpan={4}>
                  Subtotal (excl. MWST)
                </th>
                <td>{formatCHF(subtotal)}</td>
              </tr>
              <tr>
                <th scope="row" colSpan={4}>
                  Swiss MWST (8.1%)
                </th>
                <td>{formatCHF(vat)}</td>
              </tr>
              {(invoice.dunning_fee_rappen ?? 0) > 0 && (
                <tr>
                  <th scope="row" colSpan={4}>
                    Included reminder fees (0% MWST)
                  </th>
                  <td>{formatCHF(invoice.dunning_fee_rappen)}</td>
                </tr>
              )}
              <tr class="total">
                <th scope="row" colSpan={4}>
                  Total payable (incl. MWST)
                </th>
                <td>{formatCHF(invoice.amount_rappen)}</td>
              </tr>
            </tbody>
          </table>
        </TableBox>

        <section class="qrbill-slip" aria-label="Swiss QR-Bill payment slip" data-testid="qrbill-slip">
          <div class="qrbill-receipt">
            <div>
              <h3 class="qrbill-title">Receipt / Empfangsschein</h3>
              <p class="qrbill-label">Account / Payable to</p>
              <p class="qrbill-val">{iban}</p>
              <p class="qrbill-val">HelvetiaTel AG (synthetic)</p>
              <p class="qrbill-val">Musterstrasse 1, 8000 Zürich</p>

              <p class="qrbill-label">Reference</p>
              <p class="qrbill-val" data-testid="qrbill-ref">
                {formattedRef}
              </p>

              <p class="qrbill-label">Payable by</p>
              <p class="qrbill-val">{customer.name}</p>
              {customer.street && <p class="qrbill-val">{customer.street}</p>}
              <p class="qrbill-val">
                {customer.postal_code ? `${customer.postal_code} ` : ""}
                {customer.city}
              </p>
            </div>
            <div class="qrbill-amount-row">
              <div>
                <p class="qrbill-label">Currency</p>
                <p class="qrbill-val">CHF</p>
              </div>
              <div>
                <p class="qrbill-label">Amount</p>
                <p class="qrbill-val">{plainAmount(invoice.amount_rappen)}</p>
              </div>
            </div>
          </div>

          <div class="qrbill-payment">
            <div>
              <h3 class="qrbill-title">Payment part / Zahlteil</h3>
              <SwissQRMark seed={seed} />
              <div class="qrbill-amount-row">
                <div>
                  <p class="qrbill-label">Currency</p>
                  <p class="qrbill-val">CHF</p>
                </div>
                <div>
                  <p class="qrbill-label">Amount</p>
                  <p class="qrbill-val">{plainAmount(invoice.amount_rappen)}</p>
                </div>
              </div>
            </div>
            <div>
              <p class="qrbill-label">Account / Payable to</p>
              <p class="qrbill-val" data-testid="qrbill-iban">
                {iban}
              </p>
              <p class="qrbill-val">HelvetiaTel AG (synthetic)</p>
              <p class="qrbill-val">Musterstrasse 1, 8000 Zürich</p>

              <p class="qrbill-label">Reference</p>
              <p class="qrbill-val">{formattedRef}</p>

              <p class="qrbill-label">Additional information</p>
              <p class="qrbill-val">
                Invoice {invoice.id} · Period {invoice.period} · MWST 8.1% incl.
              </p>

              <p class="qrbill-label">Payable by</p>
              <p class="qrbill-val">{customer.name}</p>
              {customer.street && <p class="qrbill-val">{customer.street}</p>}
              <p class="qrbill-val">
                {customer.postal_code ? `${customer.postal_code} ` : ""}
                {customer.city}
              </p>
              <p class="qrbill-note">Synthetic demo slip — IBAN check digits 00 are intentionally invalid.</p>
            </div>
          </div>
        </section>

        <div class="actions qrbill-actions">
          <button type="button" class="button button-primary" onClick={() => window.print()}>
            Print QR-Bill
          </button>
          <button type="button" class="button" onClick={onClose}>
            Close
          </button>
        </div>
      </div>
    </Modal>
  );
}
