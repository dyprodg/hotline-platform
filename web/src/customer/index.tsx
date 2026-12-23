// The customer portal (/portal/login, /portal/konto): a real customer login
// of its own realm, strictly apart from the staff login. The customer id is
// never part of a request: wallboard-api takes it from the session. The
// staff tool /portal (a customer view for agents) is a different page.
import { useEffect, useRef, useState } from "preact/hooks";

import { ApiError, type Catalog, getJSON, postJSON, type Product, type State } from "../shop/api.ts";
import { STATE_LABEL } from "../shop/copy.ts";
import { FictionBanner, FictionFooter, Logo } from "../shop/fiction.tsx";
import { chf, chfExact, swissDate } from "../shop/format.ts";
import "./customer.css";
import { type Invoice, invoiceStatus, isOpen, QRBill } from "./qrbill.tsx";

export interface Me {
  customer_id: string;
  display_name: string;
  demo: boolean;
  expires_at: string;
}

interface Contract {
  id: string;
  product: string;
  kind: string;
  status: string;
  code?: string;
  min_term_end: string;
  monthly_rappen: number;
  effective_date?: string;
}

interface Ticket {
  id: string;
  subject: string;
  status: string;
  category: string;
  created_at: string;
}

interface Offer {
  code: string;
  name: string;
  description: string;
}

export interface Overview {
  overview: {
    customer: { id: string; name: string; city: string; language: string; email: string; postal_code?: string; status: string };
    bundle?: { name: string; monthly_rappen: number; discount_rappen: number } | null;
    contracts: Contract[];
  };
  invoices: Invoice[];
  tickets: Ticket[];
  retention_offers: Offer[];
  region: { code: string; name: string; state: State; services: { kind: string; state: State }[] };
  demo: boolean;
}

/** The six demo personas of the login page. Their password is public. */
export const PERSONAS = [
  { id: "C-1007", name: "Luca Beispiel", note: "Kombi Trio · Lugano · Router mit Störung" },
  { id: "C-1001", name: "Anna Muster", note: "Bern · Mobile und Glasfaser" },
  { id: "C-1006", name: "Huber Treuhand AG", note: "Geschäftskunde · Zug" },
  { id: "C-1019", name: "Fabian Kunz", note: "Basel · gesperrt wegen Mahnung" },
  { id: "C-1003", name: "Sophie Favre", note: "Genève · français" },
  { id: "C-1027", name: "Heidi Amstutz", note: "Interlaken · 5G Home im Berner Oberland" },
];

export const DEMO_PASSWORD = "demo-helvetiatel";

const GREETING: Record<string, string> = { de: "Grüezi", fr: "Bonjour", it: "Buongiorno", en: "Hello" };

const message = (err: unknown, fallback: string) => (err instanceof ApiError ? err.message : fallback);

export function Login({ onIn }: { onIn: (me: Me) => void }) {
  const [login, setLogin] = useState(() => new URLSearchParams(location.search).get("login") ?? "");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const submit = async (e: Event) => {
    e.preventDefault();
    setError("");
    setBusy(true);
    try {
      onIn(await postJSON<Me>("/api/v1/customer/login", { login: login.trim(), password }));
    } catch (err) {
      setError(message(err, "Die Anmeldung ist fehlgeschlagen."));
    } finally {
      setBusy(false);
    }
  };
  return (
    <section class="cp-login ht-wrap" aria-labelledby="cp-login-title">
      <div>
        <p class="ht-label">Kundenportal</p>
        <h1 id="cp-login-title" class="cp-h1">
          Mein HelvetiaTel
        </h1>
        <form onSubmit={submit} class="cp-login-form">
          <label>
            Kundennummer oder E-Mail
            <input value={login} onInput={(e) => setLogin(e.currentTarget.value)} autocomplete="username" placeholder="C-1007" />
          </label>
          <label>
            Passwort
            <input type="password" value={password} onInput={(e) => setPassword(e.currentTarget.value)} autocomplete="current-password" />
          </label>
          {error && (
            <p class="ht-error" role="alert">
              {error}
            </p>
          )}
          <button type="submit" class="ht-btn ht-btn-primary" disabled={busy || !login || !password}>
            Anmelden
          </button>
        </form>
        <p class="ht-fine">Noch kein Konto? Bei einer Bestellung auf der Website entsteht es sofort.</p>
      </div>
      <aside class="cp-personas" aria-labelledby="cp-personas-title">
        <p class="ht-label" id="cp-personas-title">
          Demo-Kunden · Passwort öffentlich: <code>{DEMO_PASSWORD}</code>
        </p>
        <ul>
          {PERSONAS.map((p) => (
            <li key={p.id}>
              <button
                type="button"
                class="cp-persona"
                onClick={() => {
                  setLogin(p.id);
                  setPassword(DEMO_PASSWORD);
                }}
              >
                <span class="cp-persona-id">{p.id}</span>
                <span class="cp-persona-name">{p.name}</span>
                <span class="cp-persona-note">{p.note}</span>
              </button>
            </li>
          ))}
        </ul>
        <p class="ht-fine">Demo-Konten sind öffentlich und für alle gleich. Ihr Passwort lässt sich nicht ändern.</p>
      </aside>
    </section>
  );
}

function PayDialog({ invoice, onClose, onDone }: { invoice: Invoice; onClose: () => void; onDone: (msg: string) => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const head = useRef<HTMLHeadingElement>(null);
  useEffect(() => head.current?.focus(), []);
  const pay = async (outcome: "success" | "declined") => {
    setBusy(true);
    setError("");
    try {
      const res = await postJSON<{ message: string }>("/api/v1/customer/pay", { invoice_id: invoice.id, outcome });
      onDone(res.message);
    } catch (err) {
      setError(message(err, "Die Zahlung konnte nicht simuliert werden."));
      setBusy(false);
    }
  };
  return (
    <div class="ht-overlay">
      <div class="ht-dialog" role="dialog" aria-modal="true" aria-labelledby="cp-pay-title">
        <div class="ht-dialog-head">
          <p class="ht-label">Zahlung simulieren</p>
          <button type="button" class="ht-close" aria-label="Schliessen" onClick={onClose}>
            ×
          </button>
        </div>
        <h2 id="cp-pay-title" tabIndex={-1} ref={head}>
          {invoice.id}: {chfExact(invoice.amount_rappen)}
        </h2>
        <p>Es fliesst kein Geld. Wählen Sie, wie die simulierte Zahlung ausgehen soll.</p>
        {error && (
          <p class="ht-error" role="alert">
            {error}
          </p>
        )}
        <div class="ht-dialog-actions">
          <button type="button" class="ht-btn" disabled={busy} onClick={() => void pay("declined")}>
            Abgelehnt simulieren
          </button>
          <button type="button" class="ht-btn ht-btn-primary" disabled={busy} onClick={() => void pay("success")}>
            Erfolgreich simulieren
          </button>
        </div>
      </div>
    </div>
  );
}

const REASONS: [string, string][] = [
  ["price", "Zu teuer"],
  ["competitor", "Wechsel zur Konkurrenz"],
  ["quality", "Qualität / Abdeckung"],
  ["move_abroad", "Umzug ins Ausland"],
  ["other", "Sonstiges"],
];

function CancelFlow({ contract, onClose, onDone }: { contract: Contract; onClose: () => void; onDone: (msg: string) => void }) {
  const [reason, setReason] = useState("price");
  const [offer, setOffer] = useState<Offer | null | undefined>(undefined);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const run = async (step: string, offerCode?: string) => {
    setBusy(true);
    setError("");
    try {
      const body: Record<string, string> = { contract_id: contract.id, reason, step };
      if (offerCode) body["offer_code"] = offerCode;
      const res = await postJSON<{ step: string; offer?: Offer; message: string }>("/api/v1/customer/cancel", body);
      if (res.step === "offer") setOffer(res.offer ?? null);
      else onDone(res.message);
    } catch (err) {
      setError(message(err, "Das hat nicht geklappt."));
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="cp-flow" role="group" aria-label={`Kündigung ${contract.product}`}>
      {offer === undefined ? (
        <>
          <label>
            Warum möchten Sie {contract.product} kündigen?
            <select value={reason} onChange={(e) => setReason(e.currentTarget.value)}>
              {REASONS.map(([v, l]) => (
                <option key={v} value={v}>
                  {l}
                </option>
              ))}
            </select>
          </label>
          <div class="cp-flow-actions">
            <button type="button" class="ht-btn" onClick={onClose}>
              Abbrechen
            </button>
            <button type="button" class="ht-btn ht-btn-primary" disabled={busy} onClick={() => void run("offer")}>
              Weiter
            </button>
          </div>
        </>
      ) : (
        <>
          {offer ? (
            <div class="cp-offer" data-testid="retention-offer">
              <p class="ht-label">Ein Angebot, ehrlich gemeint</p>
              <h3>{offer.name}</h3>
              <p>{offer.description}</p>
              <button type="button" class="ht-btn ht-btn-primary" disabled={busy} onClick={() => void run("accept_offer", offer.code)}>
                Angebot annehmen und bleiben
              </button>
            </div>
          ) : (
            <p>Für diesen Grund haben wir kein passendes Angebot.</p>
          )}
          <div class="cp-flow-actions">
            <button type="button" class="ht-link" disabled={busy} onClick={() => void run("confirm")}>
              Nein danke, weiter zur Kündigung
            </button>
          </div>
        </>
      )}
      {error && (
        <p class="ht-error" role="alert">
          {error}
        </p>
      )}
    </div>
  );
}

interface UpgradeAnswer {
  outcome: string;
  target_name: string;
  before_rappen: number;
  after_rappen: number;
  bundle_after: string;
  message: string;
}

function UpgradeFlow({ contract, catalog, onClose, onDone }: { contract: Contract; catalog: Catalog; onClose: () => void; onDone: (msg: string) => void }) {
  const options: Product[] = catalog.products.filter(
    (p) => p.active && ((p.kind === contract.kind && p.code !== contract.code) || (p.kind === "addon" && p.contract_kind === contract.kind)),
  );
  const [target, setTarget] = useState(options[0]?.code ?? "");
  const [preview, setPreview] = useState<UpgradeAnswer | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    if (!target) return;
    setPreview(null);
    postJSON<UpgradeAnswer>("/api/v1/customer/upgrade", { target, confirm: false }).then(setPreview, (err: unknown) =>
      setError(message(err, "Keine Vorschau möglich.")),
    );
  }, [target]);
  const confirm = async () => {
    setBusy(true);
    try {
      const res = await postJSON<UpgradeAnswer>("/api/v1/customer/upgrade", { target, confirm: true });
      onDone(res.outcome === "escalated" ? res.message : `${res.target_name} ist gebucht. ${res.message}`);
    } catch (err) {
      setError(message(err, "Die Änderung ist fehlgeschlagen."));
      setBusy(false);
    }
  };
  const diff = preview ? preview.after_rappen - preview.before_rappen : 0;
  return (
    <div class="cp-flow" role="group" aria-label={`Upgrade ${contract.product}`}>
      <label>
        Neues Produkt
        <select value={target} onChange={(e) => setTarget(e.currentTarget.value)}>
          {options.map((p) => (
            <option key={p.code} value={p.code}>
              {p.name} ({chf(p.monthly_rappen)} / Mt.)
            </option>
          ))}
        </select>
      </label>
      {preview && (
        <p class="cp-diff" data-testid="upgrade-diff">
          {diff >= 0 ? "+" : ""}
          {chf(diff)} / Mt. · neu {chf(preview.after_rappen)} inkl. MWST
          {preview.bundle_after !== "none" ? ` · ${preview.bundle_after}` : ""}
        </p>
      )}
      {error && (
        <p class="ht-error" role="alert">
          {error}
        </p>
      )}
      <div class="cp-flow-actions">
        <button type="button" class="ht-btn" onClick={onClose}>
          Abbrechen
        </button>
        <button type="button" class="ht-btn ht-btn-primary" disabled={busy || !preview} onClick={() => void confirm()}>
          Kostenpflichtig ändern (Simulation)
        </button>
      </div>
    </div>
  );
}

interface Turn {
  who: "me" | "ai";
  text: string;
}

function SupportChat({ me }: { me: Me }) {
  const [turns, setTurns] = useState<Turn[]>([]);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const session = useRef(Math.random().toString(36).slice(2, 10));
  const send = async (e: Event) => {
    e.preventDefault();
    const msg = text.trim();
    if (!msg) return;
    setText("");
    setTurns((t) => [...t, { who: "me", text: msg }]);
    setBusy(true);
    try {
      const res = await postJSON<{ reply: string }>("/api/v1/customer/voice-turn", { message: msg, session: session.current });
      setTurns((t) => [...t, { who: "ai", text: res.reply }]);
    } catch (err) {
      setTurns((t) => [...t, { who: "ai", text: message(err, "Der KI-Support ist gerade nicht erreichbar.") }]);
    } finally {
      setBusy(false);
    }
  };
  return (
    <div class="cp-chat" data-testid="ai-support">
      <p class="ht-fine">
        KI-Demo, kein echter Support. Die Sitzung ist auf Ihre Kundennummer {me.customer_id} beschränkt; für Details fragt die KI nach PLZ
        und Geburtsdatum.
      </p>
      <ol class="cp-turns" aria-live="polite">
        {turns.map((t, i) => (
          <li key={i} data-who={t.who}>
            {t.text}
          </li>
        ))}
      </ol>
      <form class="cp-chat-form" onSubmit={send}>
        <label class="visually-hidden" for="cp-chat-input">
          Nachricht an den KI-Support
        </label>
        <input id="cp-chat-input" value={text} onInput={(e) => setText(e.currentTarget.value)} placeholder="Mein Internet ist langsam …" />
        <button type="submit" class="ht-btn ht-btn-primary" disabled={busy}>
          Senden
        </button>
      </form>
    </div>
  );
}

/** The contract line: notice date, or the minimum term while it runs. */
function term(k: Contract): string {
  if (k.status !== "active") return `gekündigt per ${swissDate(k.effective_date ?? "")}`;
  return k.min_term_end > new Date().toISOString().slice(0, 10) ? `Mindestlaufzeit bis ${swissDate(k.min_term_end)}` : "Mindestlaufzeit erfüllt";
}

export function Dashboard({ me, onOut }: { me: Me; onOut: () => void }) {
  const [data, setData] = useState<Overview | null>(null);
  const [catalog, setCatalog] = useState<Catalog | null>(null);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [paying, setPaying] = useState<Invoice | null>(null);
  const [shownInvoice, setShownInvoice] = useState("");
  const [flow, setFlow] = useState<{ kind: "cancel" | "upgrade"; id: string } | null>(null);
  const [chat, setChat] = useState(false);
  const [subject, setSubject] = useState("");
  const [body, setBody] = useState("");

  const load = () =>
    getJSON<Overview>("/api/v1/customer/overview").then(setData, (err: unknown) => {
      if (err instanceof ApiError && err.status === 401) onOut();
      else setError(message(err, "Ihre Daten konnten nicht geladen werden."));
    });
  useEffect(() => {
    void load();
    getJSON<Catalog>("/api/v1/shop/catalog").then(setCatalog, () => {});
  }, []);

  const done = (msg: string) => {
    setNotice(msg);
    setPaying(null);
    setFlow(null);
    void load();
  };

  const logout = async () => {
    await postJSON("/api/v1/customer/logout", {}).catch(() => {});
    onOut();
  };

  const newTicket = async (e: Event) => {
    e.preventDefault();
    try {
      const t = await postJSON<Ticket>("/api/v1/customer/tickets", { subject: subject.trim(), body: body.trim() });
      setSubject("");
      setBody("");
      done(`Ticket ${t.id} ist eröffnet. Sie sehen den Status hier.`);
    } catch (err) {
      setNotice(message(err, "Das Ticket konnte nicht eröffnet werden."));
    }
  };

  if (error) {
    return (
      <p class="ht-wrap ht-error" role="alert">
        {error}
      </p>
    );
  }
  if (!data) return <p class="ht-wrap ht-muted">Ihre Daten werden geladen …</p>;

  const c = data.overview.customer;
  const open = data.invoices.filter(isOpen);
  const due = open.reduce((sum, inv) => sum + inv.amount_rappen, 0);
  const shown = data.invoices.find((inv) => inv.id === shownInvoice) ?? open[0] ?? data.invoices[0];

  return (
    <div class="ht-wrap cp-dash">
      <header class="cp-head">
        <div>
          <p class="ht-label">
            Kundennummer {c.id}
            {data.demo ? " · Demo-Konto" : ""}
          </p>
          <h1 class="cp-h1">
            {GREETING[c.language] ?? "Grüezi"} {c.name}
          </h1>
        </div>
        <button type="button" class="ht-btn" onClick={() => void logout()}>
          Abmelden
        </button>
      </header>

      {notice && (
        <p class="ht-hint" role="status" data-testid="notice">
          {notice}
        </p>
      )}
      {data.region.state !== "operational" && (
        <p class="ht-hint" role="status">
          <span class="ht-dot" aria-hidden="true" /> Region {data.region.name}: {STATE_LABEL[data.region.state]}. Wir arbeiten daran.
        </p>
      )}

      <div class="cp-tiles">
        <section class="cp-tile" aria-labelledby="cp-due">
          <p class="ht-label" id="cp-due">
            Offener Betrag
          </p>
          <p class="cp-big" data-testid="due">
            {chfExact(due)}
          </p>
          <p class="ht-muted">{open.length === 0 ? "Alles bezahlt." : `${open.length} offene Rechnung${open.length > 1 ? "en" : ""}`}</p>
        </section>
        <section class="cp-tile" aria-labelledby="cp-bundle">
          <p class="ht-label" id="cp-bundle">
            Kombi
          </p>
          <p class="cp-big">{data.overview.bundle?.name ?? "Keine Kombi"}</p>
          {data.overview.bundle && <p class="ht-muted">Sie sparen {chf(data.overview.bundle.discount_rappen)} / Mt.</p>}
        </section>
        <section class="cp-tile" aria-labelledby="cp-support">
          <p class="ht-label" id="cp-support">
            Support
          </p>
          <p class="cp-big">{data.tickets.filter((t) => t.status !== "resolved").length} offen</p>
          <button type="button" class="ht-btn ht-btn-primary" onClick={() => setChat(!chat)} aria-expanded={chat}>
            Mit KI-Support sprechen
          </button>
        </section>
      </div>
      {chat && <SupportChat me={me} />}

      <section class="cp-section" aria-labelledby="cp-contracts">
        <h2 id="cp-contracts" class="cp-h2">
          Meine Abos
        </h2>
        <ul class="cp-rows">
          {data.overview.contracts.map((k) => (
            <li key={k.id} class="cp-row">
              <div>
                <p class="cp-row-title">{k.product}</p>
                <p class="ht-muted">
                  {k.id} · {term(k)}
                </p>
              </div>
              <p class="cp-row-price">{chf(k.monthly_rappen)} / Mt.</p>
              {k.status === "active" && (
                <div class="cp-row-actions">
                  {catalog && k.kind !== "landline" && (
                    <button type="button" class="ht-btn ht-btn-small" onClick={() => setFlow({ kind: "upgrade", id: k.id })}>
                      Upgrade
                    </button>
                  )}
                  <button type="button" class="ht-btn ht-btn-small" onClick={() => setFlow({ kind: "cancel", id: k.id })}>
                    Kündigen
                  </button>
                </div>
              )}
              {flow?.id === k.id && flow.kind === "cancel" && <CancelFlow contract={k} onClose={() => setFlow(null)} onDone={done} />}
              {flow?.id === k.id && flow.kind === "upgrade" && catalog && (
                <UpgradeFlow contract={k} catalog={catalog} onClose={() => setFlow(null)} onDone={done} />
              )}
            </li>
          ))}
        </ul>
      </section>

      <section class="cp-section" aria-labelledby="cp-invoices">
        <h2 id="cp-invoices" class="cp-h2">
          Rechnungen
        </h2>
        <ul class="cp-rows">
          {data.invoices.map((inv) => (
            <li key={inv.id} class="cp-row" data-open={isOpen(inv) ? "" : undefined}>
              <div>
                <p class="cp-row-title">
                  {inv.id} · {inv.period}
                </p>
                <p class="ht-muted">
                  {invoiceStatus(inv.status)} · fällig {swissDate(inv.due_date)}
                </p>
              </div>
              <p class="cp-row-price">{chfExact(inv.amount_rappen)}</p>
              <div class="cp-row-actions">
                <button type="button" class="ht-btn ht-btn-small" onClick={() => setShownInvoice(inv.id)} aria-pressed={shown?.id === inv.id}>
                  QR-Rechnung
                </button>
                {isOpen(inv) && (
                  <button type="button" class="ht-btn ht-btn-small ht-btn-primary" onClick={() => setPaying(inv)}>
                    Jetzt bezahlen (Simulation)
                  </button>
                )}
              </div>
            </li>
          ))}
        </ul>
        {shown && <QRBill invoice={shown} payer={`${c.name}, ${c.city}`} />}
      </section>

      <section class="cp-section" aria-labelledby="cp-tickets">
        <h2 id="cp-tickets" class="cp-h2">
          Tickets
        </h2>
        {data.tickets.length === 0 ? (
          <p class="ht-muted">Keine Tickets.</p>
        ) : (
          <ul class="cp-rows">
            {data.tickets.map((t) => (
              <li key={t.id} class="cp-row">
                <div>
                  <p class="cp-row-title">{t.subject}</p>
                  <p class="ht-muted">
                    {t.id} · {t.status}
                  </p>
                </div>
              </li>
            ))}
          </ul>
        )}
        <form class="ht-fields" onSubmit={newTicket}>
          <label>
            Betreff
            <input value={subject} onInput={(e) => setSubject(e.currentTarget.value)} maxLength={140} />
          </label>
          <label class="ht-field-wide">
            Nachricht
            <textarea value={body} onInput={(e) => setBody(e.currentTarget.value)} maxLength={2000} rows={3} />
          </label>
          <div>
            <button type="submit" class="ht-btn ht-btn-primary" disabled={!subject.trim() || !body.trim()}>
              Neues Ticket
            </button>
          </div>
        </form>
      </section>
      {paying && <PayDialog invoice={paying} onClose={() => setPaying(null)} onDone={done} />}
    </div>
  );
}

export function Page() {
  const [me, setMe] = useState<Me | null | undefined>(undefined);
  useEffect(() => {
    getJSON<Me>("/api/v1/customer/me").then(setMe, () => setMe(null));
  }, []);
  useEffect(() => {
    if (me === undefined) return;
    const want = me ? "/portal/konto" : "/portal/login";
    if (location.pathname !== want && !(me && location.pathname.startsWith("/portal/konto"))) {
      history.replaceState(null, "", want + (me ? "" : location.search));
    }
  }, [me]);
  return (
    <div class="ht cp">
      <FictionBanner />
      <header class="ht-header-lite">
        <div class="ht-wrap cp-top">
          <a href="/helvetiatel" class="ht-home" aria-label="HelvetiaTel, Startseite">
            <Logo />
          </a>
          <span class="ht-label">Kundenportal</span>
        </div>
      </header>
      <main id="main" class="cp-main">
        {me === undefined ? <p class="ht-wrap ht-muted">Einen Moment …</p> : me ? <Dashboard me={me} onOut={() => setMe(null)} /> : <Login onIn={setMe} />}
      </main>
      <FictionFooter />
    </div>
  );
}
