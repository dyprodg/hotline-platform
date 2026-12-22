// Lifecycle control strip & clock-advance ticker for /crm.
import { useState } from "preact/hooks";

import { crm, type LifecycleAdvanceResult, type LifecycleStatus } from "../api/crm.ts";
import { formatCHF, formatCount } from "../format.ts";
import { TableBox } from "../ui.tsx";
import { Chip, ErrorNote, humanize, Icon } from "../workspace/ui.tsx";

export function LifecycleStrip({
  status,
  error,
  onAdvanced,
  onOpenCustomer,
}: {
  status: LifecycleStatus | null;
  error: unknown;
  onAdvanced: () => void;
  onOpenCustomer: (id: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const [customDays, setCustomDays] = useState("14");
  const [busy, setBusy] = useState(false);
  const [actionError, setActionError] = useState<unknown>(null);
  const [result, setResult] = useState<LifecycleAdvanceResult | null>(null);

  const advance = async (days: number) => {
    if (!Number.isInteger(days) || days < 0 || days > 365) return;
    setBusy(true);
    setActionError(null);
    try {
      const res = await crm.advanceLifecycle(days);
      setResult(res);
      onAdvanced();
    } catch (e) {
      setActionError(e);
    } finally {
      setBusy(false);
    }
  };

  const pendingCount = status ? status.pending_cancellations.length : null;
  const parsedCustom = Math.trunc(Number(customDays));
  const customValid = Number.isFinite(parsedCustom) && parsedCustom >= 0 && parsedCustom <= 365;

  return (
    <section class="lifecycle-strip" aria-label="Contract lifecycle status" data-testid="lifecycle-strip">
      <div class="lifecycle-bar">
        <dl class="lifecycle-metrics">
          <div class="lifecycle-metric">
            <dt>Lifecycle date</dt>
            <dd data-testid="lifecycle-date">{status ? status.lifecycle_date : "–"}</dd>
          </div>
          <div class="lifecycle-metric">
            <dt>Pending cancellations</dt>
            <dd data-testid="lifecycle-pending">{formatCount(pendingCount)}</dd>
          </div>
          <div class="lifecycle-metric">
            <dt>Dunning invoices</dt>
            <dd data-testid="lifecycle-dunning">{formatCount(status?.dunning_invoices_count)}</dd>
          </div>
          <div class="lifecycle-metric">
            <dt>Suspended customers</dt>
            <dd data-testid="lifecycle-suspended">{formatCount(status?.suspended_customers_count)}</dd>
          </div>
          <div class="lifecycle-metric">
            <dt>Terminated contracts</dt>
            <dd data-testid="lifecycle-terminated">{formatCount(status?.terminated_count)}</dd>
          </div>
        </dl>
        <button
          type="button"
          class="button button-small"
          aria-expanded={open}
          data-testid="lifecycle-toggle"
          onClick={() => setOpen((v) => !v)}
        >
          <Icon name="clock" size={16} />
          {open ? "Hide lifecycle ticker" : "Advance clock / Lifecycle ticker"}
        </button>
      </div>
      {open && (
        <div class="lifecycle-panel" data-testid="lifecycle-panel">
          <p class="muted">
            Advance the simulated business date to terminate contracts whose effective date has been reached, deprovision their
            devices, and generate final settlement invoices.
          </p>
          <form
            class="lifecycle-controls"
            onSubmit={(e) => {
              e.preventDefault();
              if (customValid) void advance(parsedCustom);
            }}
          >
            <button type="button" class="button button-small" disabled={busy} onClick={() => void advance(0)}>
              Run today (+0d)
            </button>
            <button type="button" class="button button-small" disabled={busy} onClick={() => void advance(7)}>
              +7d
            </button>
            <button type="button" class="button button-small" disabled={busy} onClick={() => void advance(30)}>
              +30d
            </button>
            <button type="button" class="button button-small" disabled={busy} onClick={() => void advance(90)}>
              +90d
            </button>
            <div>
              <label for="lifecycle-custom-days">Custom days (0–365)</label>
              <input
                id="lifecycle-custom-days"
                inputMode="numeric"
                value={customDays}
                onInput={(e) => setCustomDays((e.currentTarget as HTMLInputElement).value)}
              />
            </div>
            <button type="submit" class="button button-primary button-small" disabled={busy || !customValid}>
              Advance clock
            </button>
          </form>
          <ErrorNote error={actionError ?? error} />
          {result && (
            <div class="lifecycle-summary" role="status" data-testid="lifecycle-result">
              <h3>Lifecycle reached {result.lifecycle_date}</h3>
              <p>
                Terminated <strong>{result.terminated_contracts.length}</strong> contract
                {result.terminated_contracts.length === 1 ? "" : "s"}, deprovisioned{" "}
                <strong>{result.deprovisioned_devices.length}</strong> device
                {result.deprovisioned_devices.length === 1 ? "" : "s"}, and generated{" "}
                <strong>{result.generated_invoices.length}</strong> final settlement invoice
                {result.generated_invoices.length === 1 ? "" : "s"}.
              </p>
              {result.terminated_contracts.length > 0 && (
                <ul class="list">
                  {result.terminated_contracts.map((k) => (
                    <li key={k.id}>
                      Contract <strong>{k.id}</strong> ({k.product}) for {k.customer_id} terminated effective {k.effective_date}
                    </li>
                  ))}
                  {result.deprovisioned_devices.map((d) => (
                    <li key={d.id}>
                      Device <strong>{d.id}</strong> ({d.model}) deprovisioned
                    </li>
                  ))}
                  {result.generated_invoices.map((inv) => (
                    <li key={inv.id}>
                      Final settlement invoice <strong>{inv.id}</strong>: {formatCHF(inv.amount_rappen)} ({humanize(inv.status)})
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}
          {status && (
            <TableBox label="Pending cancellations table">
              <table>
                <caption>Pending cancellations ({status.pending_cancellations.length})</caption>
                <thead>
                  <tr>
                    <th scope="col">Customer</th>
                    <th scope="col">Contract</th>
                    <th scope="col">Product</th>
                    <th scope="col">Effective</th>
                    <th scope="col">Days left</th>
                    <th scope="col">By</th>
                    <th scope="col">ETF</th>
                  </tr>
                </thead>
                <tbody>
                  {status.pending_cancellations.map((pc) => (
                    <tr key={pc.contract_id}>
                      <th scope="row">
                        <a
                          href={`/crm?customer=${encodeURIComponent(pc.customer_id)}`}
                          onClick={(e) => {
                            if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
                            e.preventDefault();
                            onOpenCustomer(pc.customer_id);
                          }}
                        >
                          {pc.customer_name} ({pc.customer_id})
                        </a>
                      </th>
                      <td>{pc.contract_id}</td>
                      <td>{pc.product}</td>
                      <td>{pc.effective_date}</td>
                      <td>
                        <Chip tone={pc.days_left <= 14 ? "warn" : "neutral"}>{pc.days_left}d</Chip>
                      </td>
                      <td>{pc.cancelled_by ? humanize(pc.cancelled_by) : "–"}</td>
                      <td>{pc.early_termination_fee_rappen ? formatCHF(pc.early_termination_fee_rappen) : "–"}</td>
                    </tr>
                  ))}
                  {status.pending_cancellations.length === 0 && (
                    <tr>
                      <td colSpan={7} class="empty">
                        No contracts currently under notice.
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </TableBox>
          )}
        </div>
      )}
    </section>
  );
}
