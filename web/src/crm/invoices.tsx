// Invoices section: itemized MWST 8.1% totals, Swiss QR-Bill inspection,
// payments (qr_bill | lsv | card | twint), dunning escalation, line-item
// adjustments, manual invoices, and policy-checked credit requests.
import { useState } from "preact/hooks";

import {
  type ChangeRequest,
  crm,
  type CustomerOverview,
  type Invoice,
  type InvoiceLineItem,
  PAYMENT_METHODS,
  type PaymentMethod,
} from "../api/crm.ts";
import { formatCHF } from "../format.ts";
import { Section, TableBox } from "../ui.tsx";
import { chfToRappen, Chip, ErrorNote, humanize, Icon, Modal, toneOf } from "../workspace/ui.tsx";
import { QRBillDialog } from "./qrbill.tsx";

const PAYMENT_LABELS: Record<PaymentMethod, string> = {
  qr_bill: "Swiss QR-Bill",
  lsv: "LSV / Direct Debit",
  card: "Credit / Debit Card",
  twint: "TWINT",
};

const NEXT_DUNNING: Record<string, { stage: string; detail: string }> = {
  open: { stage: "overdue", detail: "Marks invoice overdue (no fee)" },
  overdue: { stage: "reminder_1", detail: "1st reminder (+CHF 20.00 fee, 0% MWST)" },
  reminder_1: { stage: "reminder_2", detail: "2nd reminder (+CHF 35.00 fee, 0% MWST)" },
  reminder_2: { stage: "dunning_suspended", detail: "Suspends customer & devices until paid" },
  dunning_suspended: { stage: "terminated_by_provider", detail: "Schedules provider dunning termination (7 days)" },
};

const EDITABLE_STATUSES = new Set(["open", "overdue", "disputed"]);

export function InvoicesSection({
  overview,
  lifecycleDate,
  onRequest,
  onChanged,
}: {
  overview: CustomerOverview;
  lifecycleDate?: string | undefined;
  onRequest: (r: ChangeRequest) => void;
  onChanged: () => void;
}) {
  // Preserved inline credit request flow (covered by workspace.spec.ts & workspace.test.tsx).
  const [creditInvoice, setCreditInvoice] = useState<string | null>(null);
  const [amount, setAmount] = useState("20.00");
  const [reason, setReason] = useState("");

  // v3 billing dialogs.
  const [qrInvoice, setQrInvoice] = useState<Invoice | null>(null);
  const [payInvoice, setPayInvoice] = useState<Invoice | null>(null);
  const [dunInvoice, setDunInvoice] = useState<Invoice | null>(null);
  const [itemInvoice, setItemInvoice] = useState<Invoice | null>(null);
  const [creating, setCreating] = useState(false);

  const chosen = overview.invoices.find((i) => i.id === creditInvoice);
  const rappen = Math.round(Number(amount) * 100);
  const valid = chosen && Number.isFinite(rappen) && rappen > 0 && reason.trim().length >= 5;

  return (
    <Section
      id="invoices"
      title="Invoices"
      aside={
        <span class="section-aside-row">
          <span>Prices incl. 8.1% MWST</span>
          <button
            type="button"
            class="button button-small"
            data-testid="new-invoice-btn"
            onClick={() => setCreating(true)}
          >
            <Icon name="plus" size={14} /> New manual invoice
          </button>
        </span>
      }
    >
      <TableBox label="Invoices table">
        <table data-testid="invoices-table">
          <caption class="visually-hidden">Invoices of {overview.customer.name}</caption>
          <thead>
            <tr>
              <th scope="col">Invoice</th>
              <th scope="col">Period</th>
              <th scope="col">Due</th>
              <th scope="col">Subtotal</th>
              <th scope="col">MWST 8.1%</th>
              <th scope="col">Total</th>
              <th scope="col">Dunning</th>
              <th scope="col">Status</th>
              <th scope="col">
                <span class="visually-hidden">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {overview.invoices.map((i) => {
              const subtotal = i.subtotal_rappen ?? Math.max(0, i.amount_rappen - (i.vat_rappen ?? 0));
              const canPay = i.status !== "paid" && i.status !== "credited";
              const nextDun = NEXT_DUNNING[i.status];
              const canAddItem = EDITABLE_STATUSES.has(i.status);
              return (
                <tr key={i.id} data-testid={`invoice-${i.id}`}>
                  <th scope="row">{i.id}</th>
                  <td>{i.period}</td>
                  <td>{i.due_date}</td>
                  <td>{formatCHF(subtotal)}</td>
                  <td>{formatCHF(i.vat_rappen ?? 0)}</td>
                  <td>{formatCHF(i.amount_rappen)}</td>
                  <td>
                    L{i.dunning_level ?? 0}
                    {(i.dunning_fee_rappen ?? 0) > 0 ? <span class="muted"> (+{formatCHF(i.dunning_fee_rappen)})</span> : null}
                  </td>
                  <td>
                    <Chip tone={toneOf(i.status)}>{humanize(i.status)}</Chip>
                    {i.payment_method ? <span class="muted block">{PAYMENT_LABELS[i.payment_method]}</span> : null}
                  </td>
                  <td>
                    <div class="row-actions">
                      <button type="button" class="button button-small" onClick={() => setQrInvoice(i)}>
                        QR-Bill <span class="visually-hidden">for invoice {i.id}</span>
                      </button>
                      {canPay && (
                        <button type="button" class="button button-small" onClick={() => setPayInvoice(i)}>
                          Pay <span class="visually-hidden">invoice {i.id}</span>
                        </button>
                      )}
                      {nextDun && (
                        <button type="button" class="button button-small" onClick={() => setDunInvoice(i)}>
                          Dun <span class="visually-hidden">invoice {i.id}</span>
                        </button>
                      )}
                      {canAddItem && (
                        <button type="button" class="button button-small" onClick={() => setItemInvoice(i)}>
                          + Item <span class="visually-hidden">on invoice {i.id}</span>
                        </button>
                      )}
                      <button type="button" class="button button-small" onClick={() => setCreditInvoice(i.id)}>
                        Request credit <span class="visually-hidden">on invoice {i.id}</span>
                      </button>
                    </div>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </TableBox>
      {chosen && (
        <form
          class="form-grid credit"
          aria-label={`Credit on invoice ${chosen.id}`}
          onSubmit={(event) => {
            event.preventDefault();
            if (!valid) return;
            onRequest({
              customer_id: overview.customer.id,
              kind: "credit",
              amount_rappen: rappen,
              target: chosen.id,
              reason: reason.trim(),
            });
          }}
        >
          <div>
            <label for="credit-amount">Credit in CHF</label>
            <input
              id="credit-amount"
              inputMode="decimal"
              value={amount}
              onInput={(e) => setAmount((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div class="grow">
            <label for="credit-reason">Reason (required)</label>
            <input id="credit-reason" value={reason} onInput={(e) => setReason((e.currentTarget as HTMLInputElement).value)} />
          </div>
          <div>
            <button type="submit" class="button button-primary" disabled={!valid}>
              Request credit of {Number.isFinite(rappen) ? formatCHF(rappen) : "–"}
            </button>
          </div>
        </form>
      )}
      {qrInvoice && <QRBillDialog invoice={qrInvoice} customer={overview.customer} onClose={() => setQrInvoice(null)} />}
      {payInvoice && (
        <PayInvoiceDialog
          customerId={overview.customer.id}
          invoice={payInvoice}
          onClose={(changed) => {
            setPayInvoice(null);
            if (changed) onChanged();
          }}
        />
      )}
      {dunInvoice && (
        <DunInvoiceDialog
          customerId={overview.customer.id}
          invoice={dunInvoice}
          onClose={(changed) => {
            setDunInvoice(null);
            if (changed) onChanged();
          }}
        />
      )}
      {itemInvoice && (
        <AddLineItemDialog
          customerId={overview.customer.id}
          invoice={itemInvoice}
          onClose={(changed) => {
            setItemInvoice(null);
            if (changed) onChanged();
          }}
        />
      )}
      {creating && (
        <NewInvoiceDialog
          customerId={overview.customer.id}
          lifecycleDate={lifecycleDate}
          onClose={(changed) => {
            setCreating(false);
            if (changed) onChanged();
          }}
        />
      )}
    </Section>
  );
}

function PayInvoiceDialog({
  customerId,
  invoice,
  onClose,
}: {
  customerId: string;
  invoice: Invoice;
  onClose: (changed: boolean) => void;
}) {
  const [method, setMethod] = useState<PaymentMethod>("qr_bill");
  const [reference, setReference] = useState(invoice.qr_reference ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const submit = async (e: Event) => {
    e.preventDefault();
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      await crm.payInvoice(customerId, invoice.id, {
        method,
        ...(reference.trim() ? { reference: reference.trim() } : {}),
      });
      onClose(true);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal title={`Record payment · ${invoice.id}`} id="pay-invoice-title" testId="pay-invoice-dialog" onClose={() => onClose(false)}>
      <form class="modal-form" onSubmit={(e) => void submit(e)}>
        <p class="muted">
          Amount due: <strong>{formatCHF(invoice.amount_rappen)}</strong>. Settling all dunning invoices automatically
          reactivates a dunning-suspended customer and their devices.
        </p>
        <div class="field">
          <label for="pay-method">Payment method</label>
          <select id="pay-method" value={method} onChange={(e) => setMethod((e.currentTarget as HTMLSelectElement).value as PaymentMethod)}>
            {PAYMENT_METHODS.map((m) => (
              <option key={m} value={m}>
                {PAYMENT_LABELS[m]}
              </option>
            ))}
          </select>
        </div>
        <div class="field">
          <label for="pay-ref">Payment reference (optional)</label>
          <input id="pay-ref" value={reference} onInput={(e) => setReference((e.currentTarget as HTMLInputElement).value)} />
        </div>
        <ErrorNote error={error} />
        <div class="actions">
          <button type="submit" class="button button-primary" disabled={busy}>
            {busy ? "Recording…" : `Record ${formatCHF(invoice.amount_rappen)} payment`}
          </button>
          <button type="button" class="button" onClick={() => onClose(false)}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function DunInvoiceDialog({
  customerId,
  invoice,
  onClose,
}: {
  customerId: string;
  invoice: Invoice;
  onClose: (changed: boolean) => void;
}) {
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const next = NEXT_DUNNING[invoice.status];

  const submit = async (e: Event) => {
    e.preventDefault();
    if (busy || !next) return;
    setBusy(true);
    setError(null);
    try {
      await crm.dunInvoice(customerId, invoice.id, reason.trim());
      onClose(true);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal title={`Escalate dunning · ${invoice.id}`} id="dun-invoice-title" testId="dun-invoice-dialog" onClose={() => onClose(false)}>
      <form class="modal-form" onSubmit={(e) => void submit(e)}>
        <p>
          Current stage: <Chip tone={toneOf(invoice.status)}>{humanize(invoice.status)}</Chip> → Next stage:{" "}
          <strong>{next ? humanize(next.stage) : "None"}</strong>
        </p>
        {next && <p class="note note-warn">{next.detail}</p>}
        <div class="field">
          <label for="dun-reason">Back-office note (optional)</label>
          <input
            id="dun-reason"
            value={reason}
            placeholder="e.g. Payment still outstanding after due date"
            onInput={(e) => setReason((e.currentTarget as HTMLInputElement).value)}
          />
        </div>
        <ErrorNote error={error} />
        <div class="actions">
          <button type="submit" class="button button-primary" disabled={busy || !next}>
            {busy ? "Escalating…" : `Escalate to ${next ? humanize(next.stage) : "–"}`}
          </button>
          <button type="button" class="button" onClick={() => onClose(false)}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

function AddLineItemDialog({
  customerId,
  invoice,
  onClose,
}: {
  customerId: string;
  invoice: Invoice;
  onClose: (changed: boolean) => void;
}) {
  const [description, setDescription] = useState("");
  const [quantity, setQuantity] = useState("1");
  const [unitChf, setUnitChf] = useState("15.00");
  const [vatBps, setVatBps] = useState("810");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const qty = Math.trunc(Number(quantity));
  const unitRappen = chfToRappen(unitChf);
  const valid = description.trim().length >= 2 && Number.isFinite(qty) && qty >= 1 && Number.isFinite(unitRappen) && unitRappen !== 0;

  const submit = async (e: Event) => {
    e.preventDefault();
    if (!valid || busy) return;
    setBusy(true);
    setError(null);
    try {
      await crm.addInvoiceItem(customerId, invoice.id, {
        description: description.trim(),
        quantity: qty,
        unit_rappen: unitRappen,
        vat_rate_bps: Number(vatBps),
      });
      onClose(true);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal title={`Add line item · ${invoice.id}`} id="add-item-title" testId="add-item-dialog" onClose={() => onClose(false)}>
      <form class="modal-form" onSubmit={(e) => void submit(e)}>
        <p class="muted">Use a positive CHF amount for an extra charge or a negative amount (e.g. -15.00) for a credit adjustment.</p>
        <div class="field">
          <label for="li-desc">Description</label>
          <input id="li-desc" required value={description} placeholder="e.g. Express SIM delivery" onInput={(e) => setDescription((e.currentTarget as HTMLInputElement).value)} />
        </div>
        <div class="field-grid">
          <div class="field">
            <label for="li-qty">Quantity</label>
            <input id="li-qty" inputMode="numeric" value={quantity} onInput={(e) => setQuantity((e.currentTarget as HTMLInputElement).value)} />
          </div>
          <div class="field">
            <label for="li-unit">Unit price, CHF (incl. MWST)</label>
            <input id="li-unit" inputMode="decimal" value={unitChf} onInput={(e) => setUnitChf((e.currentTarget as HTMLInputElement).value)} />
          </div>
          <div class="field">
            <label for="li-vat">MWST rate</label>
            <select id="li-vat" value={vatBps} onChange={(e) => setVatBps((e.currentTarget as HTMLSelectElement).value)}>
              <option value="810">8.1% (Standard)</option>
              <option value="260">2.6% (Reduced)</option>
              <option value="0">0.0% (Exempt / Fee)</option>
            </select>
          </div>
        </div>
        <ErrorNote error={error} />
        <div class="actions">
          <button type="submit" class="button button-primary" disabled={busy || !valid}>
            {busy ? "Adding…" : `Add line item (${Number.isFinite(qty * unitRappen) ? formatCHF(qty * unitRappen) : "–"})`}
          </button>
          <button type="button" class="button" onClick={() => onClose(false)}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

interface DraftItem {
  id: number;
  description: string;
  quantity: string;
  unitChf: string;
  vatBps: string;
}

function NewInvoiceDialog({
  customerId,
  lifecycleDate,
  onClose,
}: {
  customerId: string;
  lifecycleDate?: string | undefined;
  onClose: (changed: boolean) => void;
}) {
  const defaultPeriod = (lifecycleDate ?? "2026-12-21").slice(0, 7);
  const [period, setPeriod] = useState(defaultPeriod);
  const [dueDate, setDueDate] = useState("2027-01-20");
  const [items, setItems] = useState<DraftItem[]>([
    { id: 1, description: "Technician installation fee", quantity: "1", unitChf: "99.00", vatBps: "810" },
  ]);
  const [nextId, setNextId] = useState(2);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const parsed: InvoiceLineItem[] = items.map((it) => ({
    description: it.description.trim(),
    quantity: Math.trunc(Number(it.quantity)),
    unit_rappen: chfToRappen(it.unitChf),
    vat_rate_bps: Number(it.vatBps),
  }));
  const total = parsed.reduce((sum, it) => sum + (Number.isFinite(it.quantity * it.unit_rappen) ? it.quantity * it.unit_rappen : 0), 0);
  const itemsValid =
    parsed.length > 0 &&
    parsed.every((it) => it.description.length >= 2 && Number.isFinite(it.quantity) && it.quantity >= 1 && Number.isFinite(it.unit_rappen) && it.unit_rappen !== 0);
  const valid = /^\d{4}-\d{2}$/.test(period.trim()) && /^\d{4}-\d{2}-\d{2}$/.test(dueDate.trim()) && itemsValid && total > 0;

  const updateItem = (id: number, patch: Partial<DraftItem>) =>
    setItems((list) => list.map((it) => (it.id === id ? { ...it, ...patch } : it)));

  const submit = async (e: Event) => {
    e.preventDefault();
    if (!valid || busy) return;
    setBusy(true);
    setError(null);
    try {
      await crm.createInvoice(customerId, {
        period: period.trim(),
        due_date: dueDate.trim(),
        line_items: parsed,
      });
      onClose(true);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal title={`New manual invoice · ${customerId}`} id="new-invoice-title" testId="new-invoice-dialog" wide onClose={() => onClose(false)}>
      <form class="modal-form" onSubmit={(e) => void submit(e)}>
        <div class="field-grid">
          <div class="field">
            <label for="ni-period">Billing period (YYYY-MM)</label>
            <input id="ni-period" required value={period} onInput={(e) => setPeriod((e.currentTarget as HTMLInputElement).value)} />
          </div>
          <div class="field">
            <label for="ni-due">Due date (YYYY-MM-DD)</label>
            <input id="ni-due" required value={dueDate} onInput={(e) => setDueDate((e.currentTarget as HTMLInputElement).value)} />
          </div>
        </div>
        {items.map((it, idx) => (
          <div key={it.id} class="item-row">
            <div class="field">
              <label for={`ni-desc-${it.id}`}>Position {idx + 1} description</label>
              <input
                id={`ni-desc-${it.id}`}
                value={it.description}
                onInput={(e) => updateItem(it.id, { description: (e.currentTarget as HTMLInputElement).value })}
              />
            </div>
            <div class="field">
              <label for={`ni-qty-${it.id}`}>Qty</label>
              <input
                id={`ni-qty-${it.id}`}
                inputMode="numeric"
                value={it.quantity}
                onInput={(e) => updateItem(it.id, { quantity: (e.currentTarget as HTMLInputElement).value })}
              />
            </div>
            <div class="field">
              <label for={`ni-unit-${it.id}`}>Unit CHF</label>
              <input
                id={`ni-unit-${it.id}`}
                inputMode="decimal"
                value={it.unitChf}
                onInput={(e) => updateItem(it.id, { unitChf: (e.currentTarget as HTMLInputElement).value })}
              />
            </div>
            <div class="field">
              <label for={`ni-vat-${it.id}`}>MWST</label>
              <select
                id={`ni-vat-${it.id}`}
                value={it.vatBps}
                onChange={(e) => updateItem(it.id, { vatBps: (e.currentTarget as HTMLSelectElement).value })}
              >
                <option value="810">8.1%</option>
                <option value="260">2.6%</option>
                <option value="0">0.0%</option>
              </select>
            </div>
            <button
              type="button"
              class="button button-small"
              disabled={items.length <= 1}
              aria-label={`Remove position ${idx + 1}`}
              onClick={() => setItems((list) => list.filter((row) => row.id !== it.id))}
            >
              Remove
            </button>
          </div>
        ))}
        <div>
          <button
            type="button"
            class="button button-small"
            onClick={() => {
              setItems((list) => [...list, { id: nextId, description: "", quantity: "1", unitChf: "20.00", vatBps: "810" }]);
              setNextId((n) => n + 1);
            }}
          >
            + Add another position
          </button>
        </div>
        <p class="muted">
          Invoice total: <strong>{formatCHF(total)}</strong> (incl. Swiss MWST) · QR reference & IBAN generated automatically.
        </p>
        <ErrorNote error={error} />
        <div class="actions">
          <button type="submit" class="button button-primary" disabled={busy || !valid}>
            {busy ? "Creating…" : "Create manual invoice"}
          </button>
          <button type="button" class="button" onClick={() => onClose(false)}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
