// Contracts table with full Contract Lifecycle controls:
// Cancel (ordinary / extraordinary / provider) & Retention Offer Save.
import { useState } from "preact/hooks";

import {
  CANCELLATION_MODES,
  type CancellationMode,
  type Contract,
  crm,
  type CustomerOverview,
} from "../api/crm.ts";
import { formatCHF } from "../format.ts";
import { Section, TableBox } from "../ui.tsx";
import { Chip, ErrorNote, humanize, Modal, toneOf, useLoad } from "../workspace/ui.tsx";

const MODE_LABELS: Record<CancellationMode, string> = {
  ordinary: "Ordinary cancellation (end of month after notice / min term)",
  extraordinary: "Extraordinary cancellation (14 days, possible ETF up to CHF 400)",
  provider_dunning: "Provider cancellation · Dunning (7 days, L2 / Supervisor)",
  provider_fraud: "Provider cancellation · Fraud (immediate, L2 / Supervisor)",
};

export function ContractsSection({ overview, onChanged }: { overview: CustomerOverview; onChanged: () => void }) {
  const [cancelling, setCancelling] = useState<Contract | null>(null);
  const [retaining, setRetaining] = useState<Contract | null>(null);
  const b = overview.bundle;

  return (
    <Section
      id="contracts"
      title="Contracts"
      aside={b ? `${b.name}: ${formatCHF(b.monthly_rappen)}/mo, saves ${formatCHF(b.discount_rappen)}/mo` : "No Kombi bundle"}
    >
      <TableBox label="Contracts table">
        <table data-testid="contracts-table">
          <caption class="visually-hidden">Contracts of {overview.customer.name}</caption>
          <thead>
            <tr>
              <th scope="col">Product</th>
              <th scope="col">Kind</th>
              <th scope="col">Status</th>
              <th scope="col">Minimum term ends</th>
              <th scope="col">Bundle</th>
              <th scope="col">Per month</th>
              <th scope="col">
                <span class="visually-hidden">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {overview.contracts.map((k) => {
              const underNotice = k.status === "pending_cancellation" || k.status === "ending";
              return (
                <tr key={k.id} data-testid={`contract-${k.id}`}>
                  <th scope="row">
                    {k.product} <span class="muted">{k.id}</span>
                    <div class="contract-meta">
                      {k.retention_discount_percent ? (
                        <span class="tag">
                          −{k.retention_discount_percent}% retention{k.retention_until ? ` until ${k.retention_until}` : ""}
                        </span>
                      ) : null}
                      {k.special_cancellation_until ? (
                        <span class="tag">Fee-free cancel until {k.special_cancellation_until}</span>
                      ) : null}
                      {underNotice && k.effective_date ? (
                        <span>
                          Ends {k.effective_date}
                          {k.cancelled_by ? ` (${k.cancelled_by})` : ""}
                          {k.early_termination_fee_rappen ? ` · ETF ${formatCHF(k.early_termination_fee_rappen)}` : ""}
                        </span>
                      ) : null}
                      {k.status === "terminated" && k.effective_date ? <span>Terminated {k.effective_date}</span> : null}
                    </div>
                  </th>
                  <td>{humanize(k.kind)}</td>
                  <td>
                    <Chip tone={toneOf(k.status)}>{humanize(k.status)}</Chip>
                  </td>
                  <td>{k.min_term_end}</td>
                  <td>{b?.components.includes(k.id) ? b.name : "–"}</td>
                  <td>{formatCHF(k.monthly_rappen)}</td>
                  <td>
                    <div class="row-actions">
                      {k.status === "active" && (
                        <button type="button" class="button button-small" onClick={() => setCancelling(k)}>
                          Cancel <span class="visually-hidden">contract {k.id}</span>
                        </button>
                      )}
                      {underNotice && k.cancelled_by !== "provider" && (
                        <button type="button" class="button button-primary button-small" onClick={() => setRetaining(k)}>
                          Retention save <span class="visually-hidden">for contract {k.id}</span>
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </TableBox>
      {cancelling && (
        <CancelContractDialog
          customerId={overview.customer.id}
          contract={cancelling}
          onClose={(changed) => {
            setCancelling(null);
            if (changed) onChanged();
          }}
        />
      )}
      {retaining && (
        <RetainContractDialog
          customerId={overview.customer.id}
          contract={retaining}
          onClose={(changed) => {
            setRetaining(null);
            if (changed) onChanged();
          }}
        />
      )}
    </Section>
  );
}

function CancelContractDialog({
  customerId,
  contract,
  onClose,
}: {
  customerId: string;
  contract: Contract;
  onClose: (changed: boolean) => void;
}) {
  const [mode, setMode] = useState<CancellationMode>("ordinary");
  const [reason, setReason] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [saved, setSaved] = useState<Contract | null>(null);

  const submit = async (e: Event) => {
    e.preventDefault();
    if (busy || reason.trim().length < 3) return;
    setBusy(true);
    setError(null);
    try {
      setSaved(await crm.cancelContract(customerId, contract.id, { mode, reason: reason.trim() }));
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      title={`Cancel ${contract.product} (${contract.id})`}
      id="cancel-contract-title"
      testId="cancel-contract-dialog"
      onClose={() => onClose(Boolean(saved))}
    >
      {saved ? (
        <div class="modal-form">
          <div class="receipt" role="status" data-testid="cancel-receipt">
            <p>
              <Chip tone="warn">Pending cancellation</Chip> {saved.product} ({saved.id}) scheduled to end on{" "}
              <strong>{saved.effective_date}</strong>.
            </p>
            <dl class="facts">
              <div>
                <dt>Effective date</dt>
                <dd>{saved.effective_date}</dd>
              </div>
              <div>
                <dt>Cancelled by</dt>
                <dd>{saved.cancelled_by ? humanize(saved.cancelled_by) : "Customer"}</dd>
              </div>
              <div>
                <dt>Early termination fee</dt>
                <dd>{formatCHF(saved.early_termination_fee_rappen ?? 0)}</dd>
              </div>
            </dl>
          </div>
          <div class="actions">
            <button type="button" class="button button-primary" onClick={() => onClose(true)}>
              Done
            </button>
          </div>
        </div>
      ) : (
        <form class="modal-form" onSubmit={(e) => void submit(e)}>
          <p class="muted">
            Current monthly price {formatCHF(contract.monthly_rappen)} · Minimum term ends {contract.min_term_end}
            {contract.notice_days ? ` · Notice ${contract.notice_days} days` : ""}.
          </p>
          {contract.special_cancellation_until && (
            <p class="note note-warn">
              Active price announcement grants fee-free special cancellation until <strong>{contract.special_cancellation_until}</strong>.
            </p>
          )}
          <div class="field">
            <label for="cancel-mode">Cancellation mode</label>
            <select id="cancel-mode" value={mode} onChange={(e) => setMode((e.currentTarget as HTMLSelectElement).value as CancellationMode)}>
              {CANCELLATION_MODES.map((m) => (
                <option key={m} value={m}>
                  {MODE_LABELS[m]}
                </option>
              ))}
            </select>
          </div>
          <div class="field">
            <label for="cancel-reason">Reason (required)</label>
            <textarea
              id="cancel-reason"
              rows={3}
              required
              value={reason}
              placeholder="e.g. Customer moving abroad / competitor offer"
              onInput={(e) => setReason((e.currentTarget as HTMLTextAreaElement).value)}
            />
          </div>
          <ErrorNote error={error} />
          <div class="actions">
            <button type="submit" class="button button-primary" disabled={busy || reason.trim().length < 3}>
              {busy ? "Scheduling…" : "Schedule cancellation"}
            </button>
            <button type="button" class="button" onClick={() => onClose(false)}>
              Back
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}

function RetainContractDialog({
  customerId,
  contract,
  onClose,
}: {
  customerId: string;
  contract: Contract;
  onClose: (changed: boolean) => void;
}) {
  const catalog = useLoad((signal) => crm.catalog({ signal }), []);
  const offers = (catalog.data?.retention_offers ?? []).filter((o) => o.active);
  const [offerCode, setOfferCode] = useState("");
  const [reason, setReason] = useState("Customer agreed to stay with retention offer.");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [saved, setSaved] = useState<Contract | null>(null);

  const chosen = offerCode || offers[0]?.code || "";

  const submit = async (e: Event) => {
    e.preventDefault();
    if (!chosen || busy || reason.trim().length < 3) return;
    setBusy(true);
    setError(null);
    try {
      setSaved(await crm.retainContract(customerId, contract.id, { offer_code: chosen, reason: reason.trim() }));
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      title={`Apply retention offer · ${contract.product} (${contract.id})`}
      id="retain-contract-title"
      testId="retain-contract-dialog"
      onClose={() => onClose(Boolean(saved))}
    >
      {saved ? (
        <div class="modal-form">
          <div class="receipt" role="status" data-testid="retain-receipt">
            <p>
              <Chip tone="good">Active</Chip> {saved.product} ({saved.id}) saved with offer <code>{saved.retention_offer_code}</code>.
            </p>
            <p class="muted">
              Monthly price: {formatCHF(saved.monthly_rappen)}
              {saved.retention_discount_percent ? ` (−${saved.retention_discount_percent}% until ${saved.retention_until})` : ""} ·
              Minimum term ends {saved.min_term_end}.
            </p>
          </div>
          <div class="actions">
            <button type="button" class="button button-primary" onClick={() => onClose(true)}>
              Done
            </button>
          </div>
        </div>
      ) : (
        <form class="modal-form" onSubmit={(e) => void submit(e)}>
          <p class="muted">
            Reverts notice (currently ending {contract.effective_date}) back to <strong>Active</strong> with the chosen retention offer.
          </p>
          {catalog.loading && <p class="muted">Loading retention offers…</p>}
          <fieldset>
            <legend>Select retention offer</legend>
            <ul class="offer-list">
              {offers.map((o) => (
                <li key={o.code}>
                  <label class={chosen === o.code ? "offer-option offer-option-on" : "offer-option"}>
                    <input
                      type="radio"
                      name="retention-offer"
                      value={o.code}
                      checked={chosen === o.code}
                      onChange={() => setOfferCode(o.code)}
                    />
                    <span>
                      <strong>{o.name}</strong> <code>{o.code}</code>
                      <span class="product-option-meta">
                        {o.discount_percent > 0 ? `−${o.discount_percent}% for ${o.duration_months}m` : ""}
                        {o.one_off_credit_rappen ? `${o.discount_percent > 0 ? " · " : ""}${formatCHF(o.one_off_credit_rappen)} credit` : ""}
                        {o.free_hardware ? `${o.discount_percent > 0 || o.one_off_credit_rappen ? " · " : ""}Free ${o.free_hardware}` : ""}
                      </span>
                      <span class="product-option-meta">{o.description}</span>
                    </span>
                  </label>
                </li>
              ))}
            </ul>
          </fieldset>
          <div class="field">
            <label for="retain-reason">Retention note</label>
            <input id="retain-reason" required value={reason} onInput={(e) => setReason((e.currentTarget as HTMLInputElement).value)} />
          </div>
          <ErrorNote error={error ?? catalog.error} />
          <div class="actions">
            <button type="submit" class="button button-primary" disabled={busy || !chosen || reason.trim().length < 3}>
              {busy ? "Applying…" : "Apply retention save"}
            </button>
            <button type="button" class="button" onClick={() => onClose(false)}>
              Cancel
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}
