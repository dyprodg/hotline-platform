// The contact form. While the visitor types, the same deterministic AI
// triage the inbox uses (omni.AnalyzeTicket) previews the category, and a
// known outage is shown before anybody has to wait for an answer.
import { useEffect, useState } from "preact/hooks";

import { ApiError, shop, type Triage } from "./api.ts";

const CATEGORY: Record<string, string> = {
  cancellation: "Kündigung",
  billing: "Rechnung",
  technical: "Technik",
  move: "Umzug",
  complaint: "Reklamation",
  general: "Allgemein",
};

const SENTIMENT: Record<string, string> = {
  positive: "positiv",
  neutral: "neutral",
  frustrated: "frustriert",
  angry: "verärgert",
};

export function Contact() {
  const [subject, setSubject] = useState("");
  const [body, setBody] = useState("");
  const [plz, setPlz] = useState("");
  const [ref, setRef] = useState("");
  const [lang, setLang] = useState("de");
  const [trap, setTrap] = useState("");
  const [triage, setTriage] = useState<Triage | null>(null);
  const [sent, setSent] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (subject.trim().length + body.trim().length < 12) {
      setTriage(null);
      return;
    }
    const ctl = new AbortController();
    const timer = setTimeout(() => {
      const req = /^\d{4}$/.test(plz) ? { subject, body, postal_code: plz } : { subject, body };
      shop.triage(req, ctl.signal).then(setTriage, () => {});
    }, 400);
    return () => {
      clearTimeout(timer);
      ctl.abort();
    };
  }, [subject, body, plz]);

  const submit = async (e: Event) => {
    e.preventDefault();
    setError("");
    if (!subject.trim() || !body.trim()) return setError("Bitte Betreff und Nachricht ausfüllen.");
    setBusy(true);
    try {
      const fields: Record<string, string> = { subject: subject.trim(), body: body.trim(), language: lang };
      if (/^\d{4}$/.test(plz)) fields["postal_code"] = plz;
      if (ref.trim()) fields["customer_ref"] = ref.trim();
      if (trap) fields["website"] = trap;
      const res = await shop.contact(fields);
      setSent(res.ticket_id || "eingegangen");
      if (res.triage) setTriage(res.triage);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Die Nachricht konnte nicht gesendet werden.");
    } finally {
      setBusy(false);
    }
  };

  if (sent) {
    return (
      <div class="ht-sent" role="status" data-testid="contact-sent">
        <p class="ht-label">Danke</p>
        <h3>Ihre Anfrage {sent} liegt jetzt in unserer Inbox.</h3>
        <p class="ht-muted">Eine Agentin sieht sie live im Kontrollraum (/inbox). Fiktive Demo: Es antwortet niemand per E-Mail.</p>
      </div>
    );
  }

  return (
    <form class="ht-contact" onSubmit={submit} noValidate>
      <div class="ht-fields">
        <label>
          Betreff
          <input value={subject} onInput={(e) => setSubject(e.currentTarget.value)} maxLength={140} />
        </label>
        <label class="ht-field-wide">
          Nachricht
          <textarea value={body} onInput={(e) => setBody(e.currentTarget.value)} maxLength={2000} rows={5} />
        </label>
        <label>
          PLZ (optional)
          <input value={plz} onInput={(e) => setPlz(e.currentTarget.value)} inputMode="numeric" maxLength={4} />
        </label>
        <label>
          Kundennummer (optional)
          <input value={ref} onInput={(e) => setRef(e.currentTarget.value)} maxLength={10} placeholder="C-1007" />
        </label>
        <label>
          Sprache
          <select value={lang} onChange={(e) => setLang(e.currentTarget.value)}>
            <option value="de">Deutsch</option>
            <option value="fr">Français</option>
            <option value="it">Italiano</option>
            <option value="en">English</option>
          </select>
        </label>
        {/* A honeypot for form robots: hidden from people and screen readers. */}
        <label class="ht-trap" aria-hidden="true">
          Website
          <input value={trap} onInput={(e) => setTrap(e.currentTarget.value)} tabIndex={-1} autocomplete="off" />
        </label>
      </div>
      {triage && (
        <div class="ht-triage" aria-live="polite" data-testid="triage-preview">
          <p class="ht-label">KI-Triage (deterministisch, Vorschau)</p>
          <p>
            Kategorie <strong>{CATEGORY[triage.category] ?? triage.category}</strong> · Absicht <code>{triage.intent}</code> · Stimmung{" "}
            {SENTIMENT[triage.sentiment] ?? triage.sentiment} · Konfidenz {triage.confidence} %
          </p>
          {triage.deflection && (
            <p class="ht-deflect" role="status">
              <span class="ht-dot" aria-hidden="true" /> {triage.deflection}
            </p>
          )}
        </div>
      )}
      {error && (
        <p class="ht-error" role="alert">
          {error}
        </p>
      )}
      <button type="submit" class="ht-btn ht-btn-primary" disabled={busy}>
        {triage?.deflection ? "Trotzdem senden" : "Senden"}
      </button>
      <p class="ht-fine">Kein E-Mail-Feld: Bitte keine echten Personendaten eingeben. Die Anfrage landet in der Demo-Inbox.</p>
    </form>
  );
}
