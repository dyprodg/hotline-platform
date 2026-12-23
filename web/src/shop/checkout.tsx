// The simulated checkout: address and coverage, a synthetic identity and a
// summary with the mandatory "this is a fictional demo" confirmation. No
// e-mail field: the demo makes up an example.com address, so no real
// address can ever end up in a public system.
import { useEffect, useRef, useState } from "preact/hooks";

import { ApiError, type Coverage, type OrderResult, type Quote, shop } from "./api.ts";
import { chf, chfExact, vatRate } from "./format.ts";

const FIRST = ["Mira", "Nico", "Lia", "Jan", "Noemi", "Elio", "Ronja", "Levin", "Alma", "Timo"];
const LAST = ["Beispiel", "Muster", "Fantasia", "Exempel", "Probst-Demo", "Testmann", "Musterli", "Sampel"];

const pick = <T,>(list: readonly T[]) => list[Math.floor(Math.random() * list.length)] as T;

/** A made-up identity; nothing of it belongs to a real person. */
export function fantasy() {
  return {
    name: `${pick(FIRST)} ${pick(LAST)}`,
    birthYear: String(1950 + Math.floor(Math.random() * 50)),
    street: `Musterweg ${1 + Math.floor(Math.random() * 98)}`,
  };
}

interface Props {
  codes: string[];
  quote: Quote;
  coverage: Coverage | null;
  catalogVersion: string;
  onClose: () => void;
}

export function Checkout({ codes, quote, coverage, catalogVersion, onClose }: Props) {
  const [step, setStep] = useState(1);
  const [street, setStreet] = useState("");
  const [plz, setPlz] = useState(coverage?.postal_code ?? "");
  const [city, setCity] = useState(coverage?.city ?? "");
  const [name, setName] = useState("");
  const [birthYear, setBirthYear] = useState("");
  const [password, setPassword] = useState("");
  const [lang, setLang] = useState("de");
  const [agree, setAgree] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState<OrderResult | null>(null);
  const head = useRef<HTMLHeadingElement>(null);

  useEffect(() => head.current?.focus(), [step, done]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    addEventListener("keydown", onKey);
    return () => removeEventListener("keydown", onKey);
  }, []);

  const fill = () => {
    const f = fantasy();
    setName(f.name);
    setBirthYear(f.birthYear);
    if (!street) setStreet(f.street);
  };

  const next = async (e: Event) => {
    e.preventDefault();
    setError("");
    if (step === 1) {
      if (!/^\d{4}$/.test(plz) || !street.trim()) return setError("Bitte Strasse und eine vierstellige PLZ angeben.");
      try {
        const cov = await shop.coverage(plz);
        if (!city) setCity(cov.city);
      } catch (err) {
        return setError(err instanceof ApiError ? err.message : "Die Abdeckung konnte nicht geprüft werden.");
      }
      return setStep(2);
    }
    if (step === 2) {
      if (!/^[\p{L} -]{2,40}$/u.test(name.trim())) return setError("Name: 2 bis 40 Buchstaben. Bitte keine echten Namen.");
      if (!/^\d{4}$/.test(birthYear)) return setError("Bitte ein Geburtsjahr angeben.");
      if (password.length < 12) return setError("Das Passwort braucht mindestens 12 Zeichen.");
      return setStep(3);
    }
    if (!agree) return setError("Bitte bestätigen Sie, dass dies eine fiktive Demo ist.");
    setBusy(true);
    try {
      setDone(
        await shop.order({
          products: codes,
          name: name.trim(),
          birth_year: Number(birthYear),
          street: street.trim(),
          postal_code: plz,
          city: city.trim(),
          language: lang,
          password,
          accept_fiction: agree,
          catalog_version: catalogVersion,
        }),
      );
      setPassword("");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Die Bestellung konnte nicht übermittelt werden.");
    } finally {
      setBusy(false);
    }
  };

  return (
    <div class="ht-overlay">
      <div class="ht-dialog" role="dialog" aria-modal="true" aria-labelledby="ht-checkout-title">
        <div class="ht-dialog-head">
          <p class="ht-label">Checkout · Simulation</p>
          <button type="button" class="ht-close" aria-label="Schliessen" onClick={onClose}>
            ×
          </button>
        </div>
        {done ? (
          <div class="ht-done" data-testid="order-done">
            <h2 id="ht-checkout-title" tabIndex={-1} ref={head}>
              Bestellung {done.order_id} ist eingegangen.
            </h2>
            <p>
              Ihre Kundennummer: <strong>{done.customer_id}</strong>. Sie können sich sofort im Kundenportal anmelden.
            </p>
            <dl class="ht-facts">
              <dt>Monatlich</dt>
              <dd>{chf(done.monthly_rappen)} inkl. MWST</dd>
              <dt>Rechnung</dt>
              <dd>{done.invoice_id} (QR-Rechnung, nicht einzahlen)</dd>
              <dt>Inbox-Ticket</dt>
              <dd>{done.ticket_id}</dd>
              <dt>E-Mail (synthetisch)</dt>
              <dd>{done.email}</dd>
            </dl>
            {done.price_changed && <p class="ht-hint">Hinweis: Ein Preis wurde während Ihrer Bestellung im Katalog geändert.</p>}
            <a class="ht-btn ht-btn-primary" href={`/portal/login?login=${encodeURIComponent(done.login)}`}>
              Zum Kundenportal →
            </a>
            <p class="ht-fine">Fiktive Demo: kein Vertrag, keine Zahlung. Die Demo setzt sich jede Nacht zurück.</p>
          </div>
        ) : (
          <form onSubmit={next} noValidate>
            <ol class="ht-steps" aria-label="Schritte">
              {["Adresse", "Identität", "Übersicht"].map((label, i) => (
                <li key={label} data-on={step === i + 1 ? "" : undefined} aria-current={step === i + 1 ? "step" : undefined}>
                  <span>{String(i + 1).padStart(2, "0")}</span> {label}
                </li>
              ))}
            </ol>
            <h2 id="ht-checkout-title" tabIndex={-1} ref={head}>
              {step === 1 ? "Wo sollen wir anschliessen?" : step === 2 ? "Wer bestellt? (fiktiv)" : "Alles korrekt?"}
            </h2>
            {step === 1 && (
              <div class="ht-fields">
                <label>
                  Strasse und Nr.
                  <input value={street} onInput={(e) => setStreet(e.currentTarget.value)} autocomplete="off" maxLength={80} required />
                </label>
                <label>
                  PLZ
                  <input value={plz} onInput={(e) => setPlz(e.currentTarget.value)} inputMode="numeric" maxLength={4} required />
                </label>
                <label>
                  Ort
                  <input value={city} onInput={(e) => setCity(e.currentTarget.value)} autocomplete="off" maxLength={60} />
                </label>
              </div>
            )}
            {step === 2 && (
              <div class="ht-fields">
                <button type="button" class="ht-btn" onClick={fill} autoFocus>
                  Mit Fantasiedaten füllen
                </button>
                <label>
                  Name
                  <input value={name} onInput={(e) => setName(e.currentTarget.value)} autocomplete="off" maxLength={40} />
                  <span class="ht-fine">Bitte keine echten Namen. Diese Demo ist öffentlich.</span>
                </label>
                <label>
                  Geburtsjahr
                  <input value={birthYear} onInput={(e) => setBirthYear(e.currentTarget.value)} inputMode="numeric" maxLength={4} />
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
                <label>
                  Passwort fürs Kundenkonto
                  <input type="password" value={password} onInput={(e) => setPassword(e.currentTarget.value)} autocomplete="new-password" minLength={12} />
                  <span class="ht-fine">Mindestens 12 Zeichen. Verwenden Sie kein Passwort, das Sie anderswo nutzen.</span>
                </label>
                <p class="ht-fine">Keine E-Mail nötig: Die Demo vergibt eine synthetische example.com-Adresse.</p>
              </div>
            )}
            {step === 3 && (
              <div class="ht-review">
                <ul class="ht-lines">
                  {quote.lines.map((l, i) => (
                    <li key={i}>
                      <span>{l.label}</span>
                      <span>{l.monthly_rappen === 0 ? "gratis" : chf(l.monthly_rappen)}</span>
                    </li>
                  ))}
                </ul>
                <p class="ht-total-small">
                  {chf(quote.monthly_rappen)} / Mt. inkl. {vatRate(quote.vat_rate_bps)} MWST ({chfExact(quote.monthly_vat_rappen)})
                </p>
                <p>
                  {name}, {street}, {plz} {city}
                </p>
                <label class="ht-consent">
                  <input type="checkbox" checked={agree} onChange={(e) => setAgree(e.currentTarget.checked)} data-testid="consent" />
                  <span>Ich habe verstanden, dass dies eine fiktive Demo ist und kein Vertrag entsteht.</span>
                </label>
              </div>
            )}
            {error && (
              <p class="ht-error" role="alert">
                {error}
              </p>
            )}
            <div class="ht-dialog-actions">
              {step > 1 && (
                <button type="button" class="ht-btn" onClick={() => setStep(step - 1)}>
                  Zurück
                </button>
              )}
              <button type="submit" class="ht-btn ht-btn-primary" disabled={busy || (step === 3 && !agree)}>
                {step < 3 ? "Weiter" : busy ? "Wird übermittelt …" : "Bestellen (Simulation)"}
              </button>
            </div>
          </form>
        )}
      </div>
    </div>
  );
}
