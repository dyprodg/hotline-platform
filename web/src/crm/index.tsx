// /crm: Customer 360. Search, onboarding with live Swiss PLZ coverage,
// master data & address moves, contract lifecycle (cancel, retain, ticker),
// Kombi bundle quote & change, devices with diagnostics & remote actions,
// itemized invoices with Swiss QR-Bill, payments & dunning, and unified
// Customer 360 timeline.
import "./crm-v3.css";

import { useEffect, useRef, useState } from "preact/hooks";

import {
  type ChangeDraft,
  type ChangeRequest,
  crm,
  type CustomerOverview,
  type Device,
  type DiagnosticsResult,
  type QuoteResult,
  type Receipt,
  type RemoteAction,
  type RemoteActionResult,
} from "../api/crm.ts";
import { formatCHF, formatMoment } from "../format.ts";
import { follow, setQuery } from "../nav.ts";
import { Section, TableBox } from "../ui.tsx";
import { Chip, ErrorNote, humanize, Icon, PageHead, toneOf, TraceTable, useLoad } from "../workspace/ui.tsx";
import { ContractsSection } from "./contracts.tsx";
import { EditCustomerDialog, OnboardDialog } from "./customer-dialogs.tsx";
import { InvoicesSection } from "./invoices.tsx";
import { LifecycleStrip } from "./lifecycle.tsx";
import { TimelineSection } from "./timeline.tsx";

const CUSTOMER_ID = /^C-\d{1,8}$/;

const initialCustomer = () => {
  const id = new URLSearchParams(location.search).get("customer") ?? "";
  return CUSTOMER_ID.test(id) ? id : "";
};

export function Page() {
  const [customerId, setCustomerId] = useState(initialCustomer);
  const [onboarding, setOnboarding] = useState(false);
  const [refresh, setRefresh] = useState(0);
  const lifecycle = useLoad((signal) => crm.lifecycleStatus({ signal }), [refresh]);

  const open = (id: string) => {
    setCustomerId(id);
    setQuery("customer", id || null);
  };

  const bump = () => setRefresh((n) => n + 1);

  return (
    <>
      <PageHead title="Customer 360">
        <p>Contracts, devices, Swiss QR-Bill invoices, lifecycle controls and full audit timeline of one HelvetiaTel customer.</p>
      </PageHead>
      <LifecycleStrip status={lifecycle.data} error={lifecycle.error} onAdvanced={bump} onOpenCustomer={open} />
      <Search current={customerId} refreshKey={refresh} onOpen={open} onNewCustomer={() => setOnboarding(true)} />
      {customerId ? (
        <Overview
          key={customerId}
          id={customerId}
          refreshKey={refresh}
          lifecycleDate={lifecycle.data?.lifecycle_date}
          onMutated={bump}
        />
      ) : (
        <p class="empty">Pick a customer to see the 360° view.</p>
      )}
      {onboarding && (
        <OnboardDialog
          onClose={() => setOnboarding(false)}
          onCreated={(ov) => {
            setOnboarding(false);
            bump();
            open(ov.customer.id);
          }}
        />
      )}
    </>
  );
}

function Search({
  current,
  refreshKey,
  onOpen,
  onNewCustomer,
}: {
  current: string;
  refreshKey: number;
  onOpen: (id: string) => void;
  onNewCustomer: () => void;
}) {
  const [q, setQ] = useState("");
  const [query, setQueryText] = useState("");
  // Wait for a pause in typing before asking.
  useEffect(() => {
    const timer = setTimeout(() => setQueryText(q.trim()), 200);
    return () => clearTimeout(timer);
  }, [q]);
  const result = useLoad((signal) => crm.searchCustomers(query, 20, { signal }), [query, refreshKey]);
  const items = result.data?.items ?? [];
  return (
    <Section id="search" title="Find a customer">
      <div class="search-bar">
        <form
          class="search"
          role="search"
          onSubmit={(event) => {
            event.preventDefault();
            const first = items[0];
            if (first) onOpen(first.id);
          }}
        >
          <label for="customer-search">Name, customer number or phone</label>
          <div class="search-field">
            <Icon name="search" />
            <input
              id="customer-search"
              type="search"
              autocomplete="off"
              value={q}
              onInput={(event) => setQ((event.currentTarget as HTMLInputElement).value)}
            />
          </div>
        </form>
        <button type="button" class="button button-primary" data-testid="new-customer-btn" onClick={onNewCustomer}>
          <Icon name="plus" size={16} /> New customer
        </button>
      </div>
      <ErrorNote error={result.error} />
      <ul class="results" aria-label="Customers found" data-testid="customer-results">
        {items.map((c) => (
          <li key={c.id}>
            <a
              href={`/crm?customer=${c.id}`}
              aria-current={c.id === current ? "true" : undefined}
              onClick={(event) => {
                if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
                event.preventDefault();
                onOpen(c.id);
              }}
            >
              <strong>{c.name}</strong>
              <span>
                {c.id} · {c.city} · {humanize(c.segment)}
              </span>
            </a>
          </li>
        ))}
        {result.data && items.length === 0 && <li class="empty">No customer matches.</li>}
      </ul>
    </Section>
  );
}

function Overview({
  id,
  refreshKey,
  lifecycleDate,
  onMutated,
}: {
  id: string;
  refreshKey: number;
  lifecycleDate?: string | undefined;
  onMutated: () => void;
}) {
  const [reload, setReload] = useState(0);
  const overview = useLoad((signal) => crm.customer(id, { signal }), [id, reload, refreshKey]);
  const [change, setChange] = useState<{ request: ChangeRequest; quote?: QuoteResult } | null>(null);
  const [editing, setEditing] = useState(false);
  const [moveWarning, setMoveWarning] = useState<string | null>(null);

  const o = overview.data;
  if (!o) {
    return overview.error ? (
      <ErrorNote error={overview.error} />
    ) : (
      <p class="empty" role="status">
        Loading {id}…
      </p>
    );
  }
  const c = o.customer;
  const triggerReload = () => {
    setReload((n) => n + 1);
    onMutated();
  };

  return (
    <div data-testid="customer-360">
      <Section
        id="customer"
        title={`${c.name} · ${c.id}`}
        aside={
          <span class="section-aside-row">
            <Chip tone={toneOf(c.status)}>{humanize(c.status)}</Chip>
            <button type="button" class="button button-small" data-testid="edit-customer-btn" onClick={() => setEditing(true)}>
              <Icon name="edit" size={14} /> Edit / Move address
            </button>
          </span>
        }
      >
        {moveWarning && (
          <div class="move-warning" role="status" data-testid="move-warning">
            <p>
              <strong>Address move warning:</strong> {moveWarning}
            </p>
            <div class="row-actions">
              <button
                type="button"
                class="button button-primary button-small"
                onClick={() =>
                  setChange({
                    request: {
                      customer_id: c.id,
                      kind: "plan_change",
                      target: "home_5g",
                      reason: `Customer moved to PLZ ${c.postal_code ?? ""} without fibre coverage; switch to 5G Home.`,
                    },
                  })
                }
              >
                Switch internet to 5G Home
              </button>
              <button type="button" class="button button-small" onClick={() => setMoveWarning(null)}>
                Dismiss
              </button>
            </div>
          </div>
        )}
        <dl class="facts">
          <Fact label="Segment" value={humanize(c.segment)} />
          <Fact label="Language" value={c.language.toUpperCase()} />
          <Fact label="Address" value={[c.street, [c.postal_code, c.city].filter(Boolean).join(" ")].filter(Boolean).join(", ") || c.city} />
          <Fact label="Phone" value={c.phone} />
          <Fact label="Email" value={c.email} />
          <Fact label="IBAN (masked)" value={c.iban} />
          <Fact label="Customer since" value={c.customer_since} />
        </dl>
        {o.open_cases.length > 0 && (
          <p class="note">
            {o.open_cases.length} open second-level case{o.open_cases.length === 1 ? "" : "s"}.{" "}
            <a href="/queues" onClick={(e) => follow(e, "/queues")}>
              Open the second-level queue
            </a>
          </p>
        )}
      </Section>
      <ContractsSection overview={o} onChanged={triggerReload} />
      <Quote overview={o} onPropose={(request, quote) => setChange({ request, quote })} />
      <Devices overview={o} onRequest={(request) => setChange({ request })} />
      <InvoicesSection overview={o} lifecycleDate={lifecycleDate} onRequest={(request) => setChange({ request })} onChanged={triggerReload} />
      <TimelineSection customerId={c.id} refreshKey={reload + refreshKey} />
      {editing && (
        <EditCustomerDialog
          overview={o}
          onClose={() => setEditing(false)}
          onSaved={(res) => {
            setEditing(false);
            setMoveWarning(res.move_warning ?? null);
            triggerReload();
          }}
        />
      )}
      {change && (
        <ChangeDialog
          request={change.request}
          quote={change.quote}
          onClose={(changed) => {
            setChange(null);
            if (changed) triggerReload();
          }}
        />
      )}
    </div>
  );
}

function Fact({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <dt>{label}</dt>
      <dd>{value}</dd>
    </div>
  );
}

const BUNDLES = ["Kombi Duo", "Kombi Trio", "Kombi Quattro"] as const;
const PLANS = [
  { id: "", label: "Keep current plans", kind: "" },
  { id: "fiber_10g", label: "Fiber 10G", kind: "internet" },
  { id: "home_5g", label: "5G Home", kind: "internet" },
  { id: "mobile_europe_5g", label: "Mobile Europe 5G", kind: "mobile" },
  { id: "mobile_world_pro", label: "Mobile World Pro", kind: "mobile" },
  { id: "tv_plus_4k", label: "TV Plus 4K", kind: "tv" },
] as const;
const OPTIONS = [
  { id: "landline", label: "Landline Flat" },
  { id: "tv_replay", label: "TV Replay Plus" },
  { id: "addon_multisim", label: "MultiSIM" },
  { id: "addon_roaming_europe", label: "Roaming Europe 10 GB" },
] as const;

/**
 * Turns a bundle quote's selections into the concrete catalog change
 * (`plan_change` or `add_option`) that `crm-service` validates and applies.
 */
export function proposedChange(overview: CustomerOverview, bundle: string, plan: string, options: string[]): ChangeRequest | null {
  const active = overview.contracts.filter((k) => k.status === "active");
  const hasKind = (kind: string) => active.some((k) => k.kind === kind);
  const hasProduct = (label: string) => active.some((k) => k.product.toLowerCase() === label.toLowerCase());
  const parts = [plan, ...options].filter(Boolean);
  const reason = `Customer asked for ${bundle}${parts.length ? ` with ${parts.join(", ")}` : ""}.`;

  if (plan) {
    const entry = PLANS.find((p) => p.id === plan);
    if (entry && !hasProduct(entry.label)) {
      return {
        customer_id: overview.customer.id,
        kind: hasKind(entry.kind) ? "plan_change" : "add_option",
        target: entry.id,
        reason,
      };
    }
  }
  for (const code of options) {
    const opt = OPTIONS.find((o) => o.id === code);
    if (!opt) continue;
    if (opt.id === "landline" ? hasKind("landline") : hasProduct(opt.label)) continue;
    return { customer_id: overview.customer.id, kind: "add_option", target: opt.id, reason };
  }
  if (!hasKind("internet")) return { customer_id: overview.customer.id, kind: "add_option", target: "fiber_1g", reason };
  if (bundle === "Kombi Duo" && !hasKind("mobile") && !hasKind("tv")) {
    return { customer_id: overview.customer.id, kind: "add_option", target: "mobile_start", reason };
  }
  if (bundle === "Kombi Trio" || bundle === "Kombi Quattro") {
    if (!hasKind("tv")) return { customer_id: overview.customer.id, kind: "add_option", target: "tv_basic", reason };
    if (!hasKind("mobile")) return { customer_id: overview.customer.id, kind: "add_option", target: "mobile_start", reason };
  }
  if (bundle === "Kombi Quattro" && !hasKind("landline")) {
    return { customer_id: overview.customer.id, kind: "add_option", target: "landline", reason };
  }
  return null;
}

function Quote({ overview, onPropose }: { overview: CustomerOverview; onPropose: (r: ChangeRequest, q: QuoteResult) => void }) {
  const [bundle, setBundle] = useState<string>(BUNDLES[2]);
  const [plan, setPlan] = useState<string>("");
  const [options, setOptions] = useState<string[]>(["landline"]);
  const [quoted, setQuoted] = useState<{ result: QuoteResult; change: ChangeRequest | null } | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const current = overview.bundle?.monthly_rappen ?? overview.contracts.reduce((n, k) => n + k.monthly_rappen, 0);

  const ask = async (event: Event) => {
    event.preventDefault();
    setBusy(true);
    setError(null);
    const requested = plan ? [plan, ...options] : options;
    try {
      const result = await crm.quote({ customer_id: overview.customer.id, bundle, options: requested });
      setQuoted({ result, change: proposedChange(overview, bundle, plan, options) });
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Section id="quote" title="Bundle quote" aside="A quote changes nothing">
      <form class="form-grid" onSubmit={(e) => void ask(e)}>
        <div>
          <label for="quote-bundle">Bundle</label>
          <select id="quote-bundle" value={bundle} onChange={(e) => setBundle((e.currentTarget as HTMLSelectElement).value)}>
            {BUNDLES.map((b) => (
              <option key={b}>{b}</option>
            ))}
          </select>
        </div>
        <div>
          <label for="quote-plan">Plan upgrade</label>
          <select id="quote-plan" value={plan} onChange={(e) => setPlan((e.currentTarget as HTMLSelectElement).value)}>
            {PLANS.map((p) => (
              <option key={p.id} value={p.id}>
                {p.label}
              </option>
            ))}
          </select>
        </div>
        <fieldset>
          <legend>Options</legend>
          {OPTIONS.map((o) => (
            <label key={o.id} class="check">
              <input
                type="checkbox"
                checked={options.includes(o.id)}
                onChange={(e) =>
                  setOptions((list) =>
                    (e.currentTarget as HTMLInputElement).checked ? [...list, o.id] : list.filter((x) => x !== o.id),
                  )
                }
              />
              {o.label}
            </label>
          ))}
        </fieldset>
        <div>
          <button type="submit" class="button" disabled={busy}>
            Get quote
          </button>
        </div>
      </form>
      <ErrorNote error={error} />
      {quoted && (
        <div class="quote" data-testid="quote">
          <TableBox label="Quote lines">
            <table>
              <caption>
                Quote for {quoted.result.bundle}, valid until {quoted.result.valid_until}
              </caption>
              <thead>
                <tr>
                  <th scope="col">Line</th>
                  <th scope="col">Per month</th>
                </tr>
              </thead>
              <tbody>
                {quoted.result.lines.map((l) => (
                  <tr key={l.label}>
                    <th scope="row">{l.label}</th>
                    <td>{formatCHF(l.monthly_rappen)}</td>
                  </tr>
                ))}
                <tr class="total">
                  <th scope="row">Total</th>
                  <td>{formatCHF(quoted.result.monthly_rappen)}</td>
                </tr>
                <tr>
                  <th scope="row">Change against today</th>
                  <td>{signed(quoted.result.monthly_rappen - current)}</td>
                </tr>
              </tbody>
            </table>
          </TableBox>
          {quoted.change ? (
            <button
              type="button"
              class="button button-primary"
              onClick={() => quoted.change && onPropose(quoted.change, quoted.result)}
            >
              Propose change to {quoted.result.bundle}
            </button>
          ) : (
            <p class="muted">Customer already holds this bundle and options.</p>
          )}
        </div>
      )}
    </Section>
  );
}

const signed = (rappen: number) => `${rappen > 0 ? "+" : ""}${formatCHF(rappen)}/mo`;

const ACTIONS: Record<string, { action: RemoteAction; label: string }[]> = {
  router: [
    { action: "reboot_router", label: "Reboot router" },
    { action: "optimize_wifi", label: "Optimize Wi-Fi" },
  ],
  ont: [{ action: "reboot_router", label: "Reboot" }],
  tv_box: [{ action: "reset_tv_box", label: "Reset TV box" }],
  sim: [],
};

function Devices({ overview, onRequest }: { overview: CustomerOverview; onRequest: (r: ChangeRequest) => void }) {
  return (
    <Section id="devices" title="Devices" aside={`${overview.devices.length} at the customer`}>
      <ul class="cards">
        {overview.devices.map((d) => (
          <DeviceCard key={d.id} device={d} customerId={overview.customer.id} onRequest={onRequest} />
        ))}
        {overview.devices.length === 0 && <li class="empty">No devices.</li>}
      </ul>
    </Section>
  );
}

function DeviceCard({ device: d, customerId, onRequest }: { device: Device; customerId: string; onRequest: (r: ChangeRequest) => void }) {
  const [diagnosis, setDiagnosis] = useState<DiagnosticsResult | null>(null);
  const [action, setAction] = useState<RemoteActionResult | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const run = async (work: () => Promise<void>) => {
    setBusy(true);
    setError(null);
    try {
      await work();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  const fault = diagnosis?.fault;
  const name = `${d.model} (${d.id})`;
  return (
    <li class="card" data-testid={`device-${d.id}`}>
      <header class="card-head">
        <Icon name={d.kind} size={24} />
        <div>
          <h3>{d.model}</h3>
          <p class="muted">
            {humanize(d.kind)} · {d.id} · firmware {d.firmware}
          </p>
        </div>
        <Chip tone={toneOf(d.status)}>{humanize(d.status)}</Chip>
      </header>
      <p class="muted">Last seen {formatMoment(d.last_seen)}</p>
      {fault && (
        <p class="fault">
          <Chip tone="bad">Fault {fault}</Chip>
        </p>
      )}
      <div class="actions">
        <button type="button" class="button" disabled={busy} onClick={() => void run(async () => setDiagnosis(await crm.diagnostics(customerId, d.id)))}>
          Run diagnostics <span class="visually-hidden">on {name}</span>
        </button>
        {(ACTIONS[d.kind] ?? []).map((a) => (
          <button
            key={a.action}
            type="button"
            class="button"
            disabled={busy}
            onClick={() => void run(async () => setAction(await crm.remoteAction(customerId, d.id, { action: a.action })))}
          >
            {a.label} <span class="visually-hidden">on {name}</span>
          </button>
        ))}
        {d.kind === "sim" && (
          <button
            type="button"
            class="button"
            onClick={() => onRequest({ customer_id: customerId, kind: "sim_swap", target: d.id, reason: "Customer reports a lost SIM." })}
          >
            Request SIM swap <span class="visually-hidden">for {name}</span>
          </button>
        )}
        {fault && d.kind !== "sim" && (
          <button
            type="button"
            class="button"
            onClick={() =>
              onRequest({ customer_id: customerId, kind: "optical_dispatch", target: d.id, reason: `Fault ${fault} persists after remote actions.` })
            }
          >
            Request technician <span class="visually-hidden">for {name}</span>
          </button>
        )}
      </div>
      <ErrorNote error={error} />
      {diagnosis && (
        <ul class="checks" aria-label={`Diagnostics of ${name}`} data-testid="diagnostics">
          {diagnosis.checks.map((c) => (
            <li key={c.name}>
              <Chip tone={toneOf(c.result)}>{humanize(c.result)}</Chip> <strong>{humanize(c.name)}</strong> {c.detail}
            </li>
          ))}
          {diagnosis.recommended_action && <li>Recommended: {humanize(diagnosis.recommended_action)}</li>}
        </ul>
      )}
      {action && (
        <div class="result" role="status">
          <p>
            <Chip tone={toneOf(action.outcome)}>{humanize(action.outcome)}</Chip> {action.message}
          </p>
          <TraceTable trace={action.trace} caption={`Policy trace of ${humanize(action.action)}`} />
        </div>
      )}
    </li>
  );
}

/**
 * The change as a modal: request → draft (or escalation, or denial) with its
 * trace → confirm → receipt with the audit position.
 */
export function ChangeDialog({
  request,
  quote,
  onClose,
}: {
  request: ChangeRequest;
  quote?: QuoteResult | undefined;
  onClose: (changed: boolean) => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const closed = useRef(false);
  const [draft, setDraft] = useState<ChangeDraft | null>(null);
  const [receipt, setReceipt] = useState<Receipt | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(true);
  const finish = () => {
    if (closed.current) return;
    closed.current = true;
    onClose(Boolean(receipt || draft?.outcome === "escalated"));
  };

  useEffect(() => {
    const d = dialog.current;
    if (d && !d.open) {
      if (typeof d.showModal === "function") d.showModal();
      else d.setAttribute("open", "");
    }
    let live = true;
    crm.requestChange(request).then(
      (r) => live && (setDraft(r), setBusy(false)),
      (e: unknown) => live && (setError(e), setBusy(false)),
    );
    return () => {
      live = false;
    };
  }, [request]);

  const confirm = async () => {
    if (!draft) return;
    setBusy(true);
    setError(null);
    try {
      setReceipt(await crm.confirmChange(draft.id));
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  return (
    <dialog ref={dialog} class="dialog" aria-labelledby="change-title" onClose={finish} data-testid="change-dialog">
      <h2 id="change-title">
        {humanize(request.kind)} for {request.customer_id}
      </h2>
      {busy && !draft && <p role="status">Asking the CRM…</p>}
      <ErrorNote error={error} />
      {draft && (
        <>
          <p>
            <Chip tone={toneOf(draft.outcome)}>{humanize(draft.outcome)}</Chip> {draft.summary}
          </p>
          <dl class="facts">
            <div>
              <dt>Change</dt>
              <dd>{draft.id}</dd>
            </div>
            {draft.amount_rappen != null && (
              <div>
                <dt>Amount</dt>
                <dd>{formatCHF(draft.amount_rappen)}</dd>
              </div>
            )}
            {draft.expires_at && (
              <div>
                <dt>Draft expires</dt>
                <dd>{formatMoment(draft.expires_at)}</dd>
              </div>
            )}
          </dl>
          {quote && (
            <TableBox label="Monthly impact">
              <table>
                <caption>Itemised impact per month</caption>
                <tbody>
                  {quote.lines.map((l) => (
                    <tr key={l.label}>
                      <th scope="row">{l.label}</th>
                      <td>{formatCHF(l.monthly_rappen)}</td>
                    </tr>
                  ))}
                  <tr class="total">
                    <th scope="row">New monthly total</th>
                    <td>{formatCHF(quote.monthly_rappen)}</td>
                  </tr>
                </tbody>
              </table>
            </TableBox>
          )}
          <TraceTable trace={draft.trace} caption="Policy trace" />
          {draft.outcome === "escalated" && draft.case_id && (
            <p class="note">
              Passed to the second level as case <strong>{draft.case_id}</strong>.{" "}
              <a href="/queues" onClick={(e) => follow(e, "/queues")}>
                Open the second-level queue
              </a>
            </p>
          )}
        </>
      )}
      {receipt && (
        <div class="receipt" role="status" data-testid="receipt">
          <p>
            <Chip tone="good">Confirmed</Chip> {receipt.summary}
          </p>
          <p class="muted">
            Receipt {receipt.id} by {receipt.confirmed_by}, audit entry #{receipt.audit_seq}{" "}
            <code class="hash">{receipt.audit_hash.slice(0, 16)}…</code>
          </p>
        </div>
      )}
      <div class="actions">
        {draft?.outcome === "draft" && !receipt && (
          <button type="button" class="button button-primary" disabled={busy} onClick={() => void confirm()}>
            Confirm change {draft.id}
          </button>
        )}
        <button
          type="button"
          class="button"
          onClick={() => {
            dialog.current?.close?.();
            finish();
          }}
        >
          {receipt || draft?.outcome !== "draft" ? "Close" : "Cancel"}
        </button>
      </div>
    </dialog>
  );
}
