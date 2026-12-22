// /portal: "My HelvetiaTel" Customer Self-Service Portal.
// Pick any customer, inspect contracts & Kombi savings, self-heal home devices
// via live CRM remote actions, check fiber availability for an address move,
// dispute invoices, submit cancellations or written inquiries straight into
// /inbox and watch them pulse live on /flow.
import "./portal.css";

import { useEffect, useRef, useState } from "preact/hooks";

import { crm, type Customer, type Device, type Invoice, type RemoteAction, type RemoteActionResult } from "../api/crm.ts";
import {
  CATEGORIES,
  type Category,
  portalApi,
  type PortalChannel,
  type PortalCustomerBundle,
  type Ticket,
} from "../api/inbox.ts";
import { formatCHF, formatCount, formatMoment } from "../format.ts";
import { follow, setQuery } from "../nav.ts";
import { Section, TableBox } from "../ui.tsx";
import { Chip, ErrorNote, humanize, Icon, PageHead, toneOf, useLoad } from "../workspace/ui.tsx";

const CUSTOMER_ID_RE = /^C-\d{1,8}$/;
const SWISS_PLZ_RE = /^[1-9]\d{3}$/;

const GREETINGS: Record<string, string> = {
  de: "Grüezi",
  fr: "Bonjour",
  it: "Buongiorno",
  en: "Hello",
};

const PORTAL_CHANNELS: { value: PortalChannel; label: string }[] = [
  { value: "web_form", label: "Web Form" },
  { value: "app_chat", label: "App Chat" },
  { value: "registered_letter", label: "Registered Letter" },
];

const CATEGORY_LABELS: Record<Category, string> = {
  technical: "Technical Support",
  billing: "Billing & Invoices",
  cancellation: "Cancellation",
  move: "Address Move",
  complaint: "Complaint",
  general: "General Inquiry",
};

const SELF_SERVICE_ACTIONS: Record<string, { action: RemoteAction; label: string }[]> = {
  router: [
    { action: "reboot_router", label: "Restart Router" },
    { action: "optimize_wifi", label: "Optimize Wi-Fi" },
  ],
  tv_box: [{ action: "reset_tv_box", label: "Reset TV-Box" }],
};

export interface FiberCheckResult {
  postalCode: string;
  tier: string;
  detail: string;
}

/** Deterministic Swiss PLZ fiber availability lookup for the self-service move helper. */
export function checkSwissFiber(postalCode: string): FiberCheckResult | null {
  const clean = postalCode.trim();
  if (!SWISS_PLZ_RE.test(clean)) return null;
  const n = Number(clean);
  if (clean.startsWith("80") || clean.startsWith("12") || clean.startsWith("30") || clean.startsWith("40") || clean.startsWith("60") || clean.startsWith("63") || clean.startsWith("69") || clean.startsWith("70")) {
    return {
      postalCode: clean,
      tier: "Fiber 10G (XGS-PON)",
      detail: `Up to 10 Gbit/s symmetric fiber is ready at PLZ ${clean}. Existing router can move with you.`,
    };
  }
  if (n % 3 === 0) {
    return {
      postalCode: clean,
      tier: "5G Home Unlimited",
      detail: `FTTH is planned for PLZ ${clean}; 5G Home (up to 1 Gbit/s) is immediately available.`,
    };
  }
  return {
    postalCode: clean,
    tier: "Fiber 1G (FTTH)",
    detail: `1 Gbit/s fiber is available at PLZ ${clean}. Move-in activation takes 3 working days.`,
  };
}

function initialCustomerParam(): string {
  const id = new URLSearchParams(location.search).get("customer") ?? "";
  return CUSTOMER_ID_RE.test(id) ? id : "C-1007";
}

function invoiceDisputeCopy(inv: Invoice, lang: string): { subject: string; body: string } {
  const amt = formatCHF(inv.amount_rappen);
  switch (lang) {
    case "fr":
      return {
        subject: `Contestation facture ${inv.id} (${amt})`,
        body: `Bonjour,\n\nJe souhaite contester / clarifier la facture ${inv.id} d'un montant de ${amt} (période ${inv.period}). Merci de vérifier les positions facturées et de me confirmer le montant correct.`,
      };
    case "it":
      return {
        subject: `Contestazione fattura ${inv.id} (${amt})`,
        body: `Buongiorno,\n\nDesidero contestare / chiarire la fattura ${inv.id} di ${amt} (periodo ${inv.period}). Potete verificare le voci addebitate e confermare l'importo corretto?`,
      };
    case "en":
      return {
        subject: `Invoice dispute ${inv.id} (${amt})`,
        body: `Hello,\n\nI would like to dispute and clarify invoice ${inv.id} for ${amt} (billing period ${inv.period}). Please review the charges and let me know if a credit applies.`,
      };
    default:
      return {
        subject: `Rechnungsklärung / Beanstandung ${inv.id} (${amt})`,
        body: `Guten Tag,\n\nich habe eine Beanstandung zur Rechnung ${inv.id} über ${amt} (Periode ${inv.period}). Bitte prüfen Sie die belasteten Gebühren und geben Sie mir Bescheid, ob eine Gutschrift möglich ist.`,
      };
  }
}

export function Page() {
  const [customerId, setCustomerId] = useState(initialCustomerParam);
  const customersState = useLoad((signal) => crm.searchCustomers("", 50, { signal }), []);
  const customers = customersState.data?.items ?? [];

  const switchCustomer = (id: string) => {
    setCustomerId(id);
    setQuery("customer", id || null);
  };

  useEffect(() => {
    if (customers.length > 0 && !customers.some((c) => c.id === customerId)) {
      const first = customers[0];
      if (first) switchCustomer(first.id);
    }
  }, [customers, customerId]);

  const currentMeta = customers.find((c) => c.id === customerId);

  return (
    <>
      <PageHead title="My HelvetiaTel">
        <p>Customer self-service portal — view subscriptions, heal devices live, dispute invoices and submit requests straight into the inbox.</p>
      </PageHead>

      <div class="portal-switcher" data-testid="portal-switcher">
        <div class="portal-switcher-picker">
          <label for="portal-customer">Impersonate customer</label>
          <select
            id="portal-customer"
            data-testid="portal-customer-select"
            value={customerId}
            disabled={customers.length === 0}
            onChange={(e) => switchCustomer((e.currentTarget as HTMLSelectElement).value)}
          >
            {customers.length === 0 && <option value={customerId}>Loading customers…</option>}
            {customers.map((c: Customer) => (
              <option key={c.id} value={c.id}>
                {c.name} ({c.id}) · {c.language.toUpperCase()} · {c.city} · {humanize(c.segment)}
              </option>
            ))}
          </select>
        </div>
        {currentMeta && (
          <div class="portal-switcher-meta">
            <span>Language: <strong>{currentMeta.language.toUpperCase()}</strong></span>
            <span>Segment: <strong>{humanize(currentMeta.segment)}</strong></span>
            <span>City: <strong>{currentMeta.city}</strong></span>
          </div>
        )}
      </div>

      <ErrorNote error={customersState.error} />
      <PortalCustomerView key={customerId} customerId={customerId} />
    </>
  );
}

function PortalCustomerView({ customerId }: { customerId: string }) {
  const bundleState = useLoad<PortalCustomerBundle>((signal) => portalApi.customer(customerId, { signal }), [customerId]);
  const [submitted, setSubmitted] = useState<Ticket | null>(null);
  const [submitError, setSubmitError] = useState<unknown>(null);

  // Contact form state (shared with 1-click invoice dispute, device issue & move check)
  const [channel, setChannel] = useState<PortalChannel>("web_form");
  const [category, setCategory] = useState<Category>("general");
  const [subject, setSubject] = useState("");
  const [body, setBody] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const subjectRef = useRef<HTMLInputElement>(null);

  const bundle = bundleState.data;
  const ov = bundle?.overview;
  const lang = ov?.customer.language ?? "de";

  const prefillContact = (opts: { channel?: PortalChannel; category: Category; subject: string; body: string }) => {
    if (opts.channel) setChannel(opts.channel);
    setCategory(opts.category);
    setSubject(opts.subject);
    setBody(opts.body);
    subjectRef.current?.focus();
    subjectRef.current?.scrollIntoView?.({ behavior: "smooth", block: "center" });
  };

  const handleSubmitTicket = async (req: {
    channel: PortalChannel;
    category: Category;
    subject: string;
    body: string;
  }) => {
    setSubmitting(true);
    setSubmitError(null);
    try {
      const created = await portalApi.submit(customerId, {
        channel: req.channel,
        category: req.category,
        subject: req.subject.trim(),
        body: req.body.trim(),
        language: lang,
      });
      setSubmitted(created);
      setSubject("");
      setBody("");
      bundleState.reload();
    } catch (err) {
      setSubmitError(err);
    } finally {
      setSubmitting(false);
    }
  };

  if (!bundle) {
    return bundleState.error ? (
      <ErrorNote error={bundleState.error} />
    ) : (
      <p class="empty" role="status">
        Loading My HelvetiaTel for {customerId}…
      </p>
    );
  }

  const c = bundle.overview.customer;
  const greeting = GREETINGS[c.language] ?? "Hello";
  const monthlyTotal = bundle.overview.bundle
    ? bundle.overview.bundle.monthly_rappen
    : bundle.overview.contracts.filter((k) => k.status === "active").reduce((sum, k) => sum + k.monthly_rappen, 0);

  return (
    <div data-testid="portal-view">
      <div class="portal-welcome">
        <div>
          <h2>
            {greeting}, {c.name}
          </h2>
          <p class="muted">
            Customer {c.id} · {c.city} · {c.email} · Customer since {c.customer_since}
          </p>
        </div>
        <div class="portal-welcome-spend">
          <span class="muted">Current monthly total</span>
          <strong>{formatCHF(monthlyTotal)}/mo</strong>
          <Chip tone={toneOf(c.status)}>{humanize(c.status)}</Chip>
        </div>
      </div>

      {submitted && <ConfirmationBanner ticket={submitted} onDismiss={() => setSubmitted(null)} />}
      <ErrorNote error={submitError} />

      <SubscriptionsSection
        overview={bundle.overview}
        busy={submitting}
        onCancelSubmit={(ch, subj, msg) =>
          void handleSubmitTicket({ channel: ch, category: "cancellation", subject: subj, body: msg })
        }
      />

      <DevicesSection
        customerId={c.id}
        devices={bundle.overview.devices}
        onHealed={() => bundleState.reload()}
        onReportDevice={(d) =>
          prefillContact({
            channel: "app_chat",
            category: "technical",
            subject: `Issue with ${d.model} (${d.id})`,
            body: `My ${humanize(d.kind)} ${d.model} (${d.id}) currently shows status "${d.status}". Please check my connection.`,
          })
        }
      />

      <InvoicesSection
        invoices={bundle.overview.invoices}
        onDispute={(inv) => {
          const copy = invoiceDisputeCopy(inv, c.language);
          prefillContact({
            channel: "web_form",
            category: "billing",
            subject: copy.subject,
            body: copy.body,
          });
        }}
      />

      <AddressMoveSection
        customerCity={c.city}
        language={c.language}
        onStartMove={(plz, tier) =>
          prefillContact({
            channel: "web_form",
            category: "move",
            subject:
              c.language === "fr"
                ? `Déménagement vers NPA ${plz}`
                : c.language === "it"
                  ? `Trasloco a NPA ${plz}`
                  : c.language === "en"
                    ? `Address move to postal code ${plz}`
                    : `Umzug nach PLZ ${plz}`,
            body:
              c.language === "fr"
                ? `Bonjour, je déménage vers le NPA ${plz} (${tier} vérifié). Merci de préparer le transfert de mes abonnements.`
                : c.language === "it"
                  ? `Buongiorno, mi trasferisco al NPA ${plz} (${tier} disponibile). Potete preparare il trasloco della linea?`
                  : c.language === "en"
                    ? `Hello, I am moving to postal code ${plz} (${tier} checked). Please schedule the transfer of my subscriptions.`
                    : `Guten Tag, ich ziehe nach ${plz} um (${tier} geprüft). Bitte bereiten Sie den Umzug meiner Anschlüsse vor.`,
          })
        }
      />

      <Section id="portal-contact" title="Contact HelvetiaTel / Submit Request" aside="Routes straight to VQ_WRITTEN_INBOX & /flow">
        <form
          class="portal-form"
          data-testid="portal-contact-form"
          onSubmit={(e) => {
            e.preventDefault();
            if (!subject.trim() || !body.trim()) return;
            void handleSubmitTicket({ channel, category, subject, body });
          }}
        >
          <div class="portal-form-row">
            <div class="portal-field">
              <label for="portal-channel">Channel</label>
              <select
                id="portal-channel"
                value={channel}
                onChange={(e) => setChannel((e.currentTarget as HTMLSelectElement).value as PortalChannel)}
              >
                {PORTAL_CHANNELS.map((ch) => (
                  <option key={ch.value} value={ch.value}>
                    {ch.label}
                  </option>
                ))}
              </select>
            </div>
            <div class="portal-field">
              <label for="portal-category">Category</label>
              <select
                id="portal-category"
                value={category}
                onChange={(e) => setCategory((e.currentTarget as HTMLSelectElement).value as Category)}
              >
                {CATEGORIES.map((cat) => (
                  <option key={cat} value={cat}>
                    {CATEGORY_LABELS[cat]}
                  </option>
                ))}
              </select>
            </div>
          </div>
          <div class="portal-field">
            <label for="portal-subject">Subject</label>
            <input
              id="portal-subject"
              ref={subjectRef}
              required
              maxLength={200}
              value={subject}
              placeholder="Briefly describe your request…"
              onInput={(e) => setSubject((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div class="portal-field">
            <label for="portal-body">Message ({c.language.toUpperCase()})</label>
            <textarea
              id="portal-body"
              required
              value={body}
              placeholder="Include invoice numbers, postal codes, or details so AI triage can route it accurately…"
              onInput={(e) => setBody((e.currentTarget as HTMLTextAreaElement).value)}
            />
          </div>
          <div class="actions">
            <button
              type="submit"
              class="button button-primary"
              data-testid="portal-submit-btn"
              disabled={submitting || !subject.trim() || !body.trim()}
            >
              {submitting ? "Submitting…" : "Send Request to HelvetiaTel"}
            </button>
          </div>
        </form>
      </Section>

      <Section id="portal-tickets" title="My Written Requests" aside={`${formatCount(bundle.tickets.length)} tickets`}>
        {bundle.tickets.length === 0 ? (
          <p class="empty">No written requests on file yet.</p>
        ) : (
          <ul class="portal-tickets" data-testid="portal-ticket-list">
            {bundle.tickets.map((t) => {
              const lastPublic = [...t.messages].reverse().find((m) => m.sender === "agent");
              return (
                <li key={t.id} class="portal-ticket">
                  <div class="portal-ticket-head">
                    <span>
                      <code>{t.id}</code> · {humanize(t.channel)} · {humanize(t.category)}
                    </span>
                    <Chip tone={toneOf(t.status === "resolved" ? "ok" : t.status === "escalated_l2" ? "overdue" : "open")}>
                      {humanize(t.status)}
                    </Chip>
                  </div>
                  <h3>{t.subject}</h3>
                  <p class="muted">
                    Opened {formatMoment(t.created_at)} · SLA target {t.sla_target_hours}h (due {formatMoment(t.sla_due_at)})
                  </p>
                  {lastPublic && (
                    <div class="portal-ticket-reply">
                      <strong>Latest reply from {lastPublic.author_name}:</strong>
                      {"\n"}
                      {lastPublic.body}
                    </div>
                  )}
                  <div>
                    <a href={`/inbox?ticket=${t.id}`} onClick={(e) => follow(e, `/inbox?ticket=${t.id}`)}>
                      View {t.id} in Written Inbox
                    </a>
                  </div>
                </li>
              );
            })}
          </ul>
        )}
      </Section>
    </div>
  );
}

function ConfirmationBanner({ ticket, onDismiss }: { ticket: Ticket; onDismiss: () => void }) {
  const slaLabel = ticket.priority === "vip" ? `${ticket.sla_target_hours}h VIP SLA` : `${ticket.sla_target_hours}h Standard SLA`;
  return (
    <div class="portal-confirm" role="status" data-testid="portal-confirmation">
      <div class="portal-confirm-head">
        <strong>Request received — Ticket {ticket.id} created!</strong>
        <button type="button" class="button button-small" onClick={onDismiss}>
          Dismiss
        </button>
      </div>
      <div class="portal-confirm-facts">
        <span>
          AI Triage Category: <strong>{humanize(ticket.triage.category)}</strong> ({humanize(ticket.triage.detected_intent)})
        </span>
        <span>
          Confidence: <strong>{formatCount(ticket.triage.confidence)}%</strong>
        </span>
        <span>
          SLA Guarantee: <strong>{slaLabel}</strong> (due {formatMoment(ticket.sla_due_at)})
        </span>
      </div>
      <div class="portal-confirm-links">
        <a
          class="button button-primary button-small"
          href={`/inbox?ticket=${ticket.id}`}
          onClick={(e) => follow(e, `/inbox?ticket=${ticket.id}`)}
        >
          Watch {ticket.id} in /inbox
        </a>
        <a class="button button-small" href="/flow" onClick={(e) => follow(e, "/flow")}>
          Watch live event in /flow
        </a>
      </div>
    </div>
  );
}

function SubscriptionsSection({
  overview,
  busy,
  onCancelSubmit,
}: {
  overview: PortalCustomerBundle["overview"];
  busy: boolean;
  onCancelSubmit: (channel: PortalChannel, subject: string, body: string) => void;
}) {
  const [openCancel, setOpenCancel] = useState(false);
  const activeContracts = overview.contracts.filter((k) => k.status === "active");
  const [contractId, setContractId] = useState(activeContracts[0]?.id ?? "");
  const [cancelChannel, setCancelChannel] = useState<PortalChannel>("registered_letter");
  const [reason, setReason] = useState("");

  const b = overview.bundle;
  const chosenContract = activeContracts.find((k) => k.id === contractId);

  return (
    <Section
      id="portal-subscriptions"
      title="My Subscriptions & Kombi Bundle"
      aside={`${formatCount(overview.contracts.length)} subscriptions`}
    >
      {b && (
        <div class="portal-kombi" data-testid="portal-kombi">
          <div>
            <strong>{b.name}</strong>
            <div class="muted">
              Combined monthly rate: <strong>{formatCHF(b.monthly_rappen)}/mo</strong> ({b.components.length} bundled services)
            </div>
          </div>
          <span class="portal-kombi-badge">Kombi savings: {formatCHF(b.discount_rappen)}/mo</span>
        </div>
      )}

      <ul class="cards" data-testid="portal-contracts">
        {overview.contracts.map((k) => (
          <li key={k.id} class="card">
            <header class="card-head">
              <div>
                <h3>{k.product}</h3>
                <p class="muted">
                  {humanize(k.kind)} · {k.id}
                </p>
              </div>
              <Chip tone={toneOf(k.status)}>{humanize(k.status)}</Chip>
            </header>
            <dl class="portal-card-meta">
              <div>
                <dt>Monthly fee</dt>
                <dd>{formatCHF(k.monthly_rappen)}/mo</dd>
              </div>
              <div>
                <dt>Minimum term ends</dt>
                <dd>{k.min_term_end}</dd>
              </div>
              <div>
                <dt>Started</dt>
                <dd>{k.start_date}</dd>
              </div>
              <div>
                <dt>Bundle</dt>
                <dd>{b?.components.includes(k.id) ? b.name : "Standalone"}</dd>
              </div>
            </dl>
          </li>
        ))}
      </ul>

      {activeContracts.length > 0 && (
        <div class="portal-cancel-box">
          <div class="portal-cancel-head">
            <div>
              <h3>Request Contract Cancellation</h3>
              <p class="muted">Submit an official written cancellation (routed straight to VQ_WRITTEN_INBOX).</p>
            </div>
            <button
              type="button"
              class="button button-small"
              aria-expanded={openCancel}
              data-testid="toggle-cancellation"
              onClick={() => setOpenCancel((v) => !v)}
            >
              {openCancel ? "Close Cancellation Form" : "Request Contract Cancellation"}
            </button>
          </div>
          {openCancel && (
            <form
              class="portal-form"
              data-testid="cancellation-form"
              onSubmit={(e) => {
                e.preventDefault();
                const target = chosenContract ? `${chosenContract.product} (${chosenContract.id})` : "all active contracts";
                const subj =
                  cancelChannel === "registered_letter"
                    ? `Einschreiben: Kündigung ${target}`
                    : `Cancellation request for ${target}`;
                const msg = `Hiermit kündige ich meinen Vertrag ${target} (${overview.customer.id}) per nächstmöglichem Termin.${reason.trim() ? ` Grund: ${reason.trim()}` : ""}`;
                onCancelSubmit(cancelChannel, subj, msg);
                setReason("");
                setOpenCancel(false);
              }}
            >
              <div class="portal-form-row">
                <div class="portal-field">
                  <label for="cancel-contract">Subscription</label>
                  <select
                    id="cancel-contract"
                    value={contractId}
                    onChange={(e) => setContractId((e.currentTarget as HTMLSelectElement).value)}
                  >
                    {activeContracts.map((k) => (
                      <option key={k.id} value={k.id}>
                        {k.product} ({k.id}) — ends {k.min_term_end}
                      </option>
                    ))}
                  </select>
                </div>
                <div class="portal-field">
                  <label for="cancel-channel">Submission method</label>
                  <select
                    id="cancel-channel"
                    value={cancelChannel}
                    onChange={(e) => setCancelChannel((e.currentTarget as HTMLSelectElement).value as PortalChannel)}
                  >
                    <option value="registered_letter">Registered Letter (Einschreiben)</option>
                    <option value="web_form">Web Form</option>
                  </select>
                </div>
              </div>
              <div class="portal-field">
                <label for="cancel-reason">Reason (optional)</label>
                <input
                  id="cancel-reason"
                  value={reason}
                  placeholder="e.g. moving abroad, switching provider…"
                  onInput={(e) => setReason((e.currentTarget as HTMLInputElement).value)}
                />
              </div>
              <div class="actions">
                <button type="submit" class="button button-primary" disabled={busy} data-testid="submit-cancellation">
                  {busy ? "Submitting…" : "Submit Cancellation Request"}
                </button>
              </div>
            </form>
          )}
        </div>
      )}
    </Section>
  );
}

function DevicesSection({
  customerId,
  devices,
  onHealed,
  onReportDevice,
}: {
  customerId: string;
  devices: Device[];
  onHealed: () => void;
  onReportDevice: (d: Device) => void;
}) {
  return (
    <Section id="portal-devices" title="My Home & Mobile Devices" aside="Self-service remote troubleshooting">
      <ul class="cards" data-testid="portal-devices">
        {devices.map((d) => (
          <PortalDeviceCard
            key={d.id}
            customerId={customerId}
            device={d}
            onHealed={onHealed}
            onReport={() => onReportDevice(d)}
          />
        ))}
        {devices.length === 0 && <li class="empty">No registered devices.</li>}
      </ul>
    </Section>
  );
}

function PortalDeviceCard({
  customerId,
  device: d,
  onHealed,
  onReport,
}: {
  customerId: string;
  device: Device;
  onHealed: () => void;
  onReport: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<RemoteActionResult | null>(null);
  const [error, setError] = useState<unknown>(null);

  const actions = SELF_SERVICE_ACTIONS[d.kind] ?? [];
  const labelName = `${d.model} (${d.id})`;

  const runAction = async (action: RemoteAction) => {
    setBusy(true);
    setError(null);
    try {
      const res = await portalApi.selfServiceAction(customerId, { device_id: d.id, action });
      setResult(res);
      if (res.outcome === "ok") onHealed();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <li class="card" data-testid={`portal-device-${d.id}`}>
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
      <div class="actions">
        {actions.map((a) => (
          <button
            key={a.action}
            type="button"
            class="button"
            disabled={busy}
            onClick={() => void runAction(a.action)}
          >
            {a.label} <span class="visually-hidden">on {labelName}</span>
          </button>
        ))}
        {actions.length === 0 && (
          <button type="button" class="button" onClick={onReport}>
            Report Issue <span class="visually-hidden">for {labelName}</span>
          </button>
        )}
      </div>
      <ErrorNote error={error} />
      {result && (
        <div
          class={`portal-device-result${result.outcome === "denied" ? " is-denied" : ""}`}
          role="status"
          data-testid={`device-result-${d.id}`}
        >
          <Chip tone={toneOf(result.outcome)}>{humanize(result.outcome)}</Chip> {result.message}
        </div>
      )}
    </li>
  );
}

function InvoicesSection({
  invoices,
  onDispute,
}: {
  invoices: Invoice[];
  onDispute: (inv: Invoice) => void;
}) {
  return (
    <Section id="portal-invoices" title="My Invoices" aside={`${formatCount(invoices.length)} recent bills`}>
      <TableBox label="Customer invoices">
        <table data-testid="portal-invoices">
          <caption class="visually-hidden">Recent HelvetiaTel invoices</caption>
          <thead>
            <tr>
              <th scope="col">Invoice</th>
              <th scope="col">Period</th>
              <th scope="col">Due date</th>
              <th scope="col">Status</th>
              <th scope="col">Amount</th>
              <th scope="col">
                <span class="visually-hidden">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {invoices.map((inv) => (
              <tr key={inv.id}>
                <th scope="row">{inv.id}</th>
                <td>{inv.period}</td>
                <td>{inv.due_date}</td>
                <td>
                  <Chip tone={toneOf(inv.status)}>{humanize(inv.status)}</Chip>
                </td>
                <td>{formatCHF(inv.amount_rappen)}</td>
                <td>
                  <button
                    type="button"
                    class="button button-small"
                    onClick={() => onDispute(inv)}
                  >
                    Dispute / Ask About This Invoice <span class="visually-hidden">{inv.id}</span>
                  </button>
                </td>
              </tr>
            ))}
            {invoices.length === 0 && (
              <tr>
                <td colSpan={6} class="empty">
                  No invoices yet.
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </TableBox>
    </Section>
  );
}

function AddressMoveSection({
  customerCity,
  language,
  onStartMove,
}: {
  customerCity: string;
  language: string;
  onStartMove: (plz: string, tier: string) => void;
}) {
  const [plz, setPlz] = useState("");
  const [checked, setChecked] = useState<FiberCheckResult | null>(null);
  const [invalid, setInvalid] = useState(false);

  const runCheck = () => {
    const res = checkSwissFiber(plz);
    if (!res) {
      setInvalid(true);
      setChecked(null);
      return;
    }
    setInvalid(false);
    setChecked(res);
  };

  return (
    <Section id="portal-move" title="Address Move & Fiber Check" aside={`Current city: ${customerCity}`}>
      <div class="portal-move-box" data-testid="fiber-check">
        <form
          class="form-grid"
          onSubmit={(e) => {
            e.preventDefault();
            runCheck();
          }}
        >
          <div>
            <label for="move-plz">New Swiss postal code (PLZ)</label>
            <input
              id="move-plz"
              inputMode="numeric"
              maxLength={4}
              placeholder="e.g. 7000"
              value={plz}
              onInput={(e) => setPlz((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div>
            <button type="submit" class="button">
              Check Fiber Availability
            </button>
          </div>
        </form>
        {invalid && (
          <p class="error" role="alert">
            Enter a valid 4-digit Swiss postal code (1000–9999).
          </p>
        )}
        {checked && (
          <div class="portal-fiber-result" role="status" data-testid="fiber-result">
            <div>
              <strong>{checked.tier}</strong> — {checked.detail}
            </div>
            <button
              type="button"
              class="button button-small button-primary"
              onClick={() => onStartMove(checked.postalCode, checked.tier)}
            >
              Pre-fill Move Request ({language.toUpperCase()})
            </button>
          </div>
        )}
      </div>
    </Section>
  );
}
