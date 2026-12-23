// The Kombi configurator. The browser never prices: every change asks
// crm-service (POST /api/v1/shop/quote), the same engine as the CRM's own
// quotes. Catalog prices already include 8.1 % VAT, so the cart shows the
// VAT inside the total and never adds it on top.
import { useEffect, useState } from "preact/hooks";

import { ApiError, type Catalog, type Coverage, type Kind, type Product, type Quote, shop } from "./api.ts";
import { claim, KIND_LABEL } from "./copy.ts";
import { chf, chfExact, vatRate } from "./format.ts";

export interface Selection {
  mobile: string;
  internet: string;
  tv: string;
  landline: string;
  addons: string[];
}

export const EMPTY: Selection = { mobile: "", internet: "", tv: "", landline: "", addons: [] };

export const CORE: readonly Exclude<Kind, "addon" | "hardware">[] = ["mobile", "internet", "tv", "landline"];

/** The product codes of a selection, subscriptions first. */
export const codesOf = (s: Selection) => [s.mobile, s.internet, s.tv, s.landline, ...s.addons].filter(Boolean);

/** Drops options whose subscription is no longer chosen. */
export function prune(s: Selection, catalog: Catalog): Selection {
  const parent = (code: string) => catalog.products.find((p) => p.code === code)?.contract_kind;
  const keep = (a: string) => {
    const k = parent(a);
    return k !== undefined && k !== "addon" && s[k as keyof Selection] !== "";
  };
  return { ...s, addons: s.addons.filter(keep) };
}

/** Whether an internet product reaches the checked postcode. */
export function deliverable(code: string, cov: Coverage | null): boolean {
  if (!cov) return true;
  if (code === "fiber_10g") return cov.fiber_10g;
  if (code === "fiber_1g") return cov.fiber_1g;
  if (code === "home_5g") return cov.home_5g;
  return true;
}

/** The server's quote for a selection, debounced; a newer request cancels the older one. */
export function useQuote(codes: string[], plz: string) {
  const [quote, setQuote] = useState<Quote | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const key = codes.join(",") + "|" + plz;
  useEffect(() => {
    if (codes.length === 0) {
      setQuote(null);
      setError("");
      return;
    }
    const ctl = new AbortController();
    setBusy(true);
    const timer = setTimeout(() => {
      shop.quote(codes, /^\d{4}$/.test(plz) ? plz : "", ctl.signal).then(
        (q) => {
          setQuote(q);
          setError("");
          setBusy(false);
        },
        (err: unknown) => {
          if (ctl.signal.aborted) return;
          setError(err instanceof ApiError ? err.message : "Der Preis konnte nicht berechnet werden.");
          setBusy(false);
        },
      );
    }, 150);
    return () => {
      clearTimeout(timer);
      ctl.abort();
    };
  }, [key]);
  return { quote, error, busy };
}

interface ColumnProps {
  kind: (typeof CORE)[number];
  products: Product[];
  value: string;
  coverage: Coverage | null;
  onPick: (code: string) => void;
}

function Column({ kind, products, value, coverage, onPick }: ColumnProps) {
  const name = `ht-${kind}`;
  return (
    <fieldset class="ht-col">
      <legend class="ht-label">{KIND_LABEL[kind]}</legend>
      <label class="ht-opt">
        <input type="radio" name={name} value="" checked={value === ""} onChange={() => onPick("")} />
        <span class="ht-opt-body">
          <span class="ht-opt-row">
            <span class="ht-opt-name">Keins</span>
          </span>
        </span>
      </label>
      {products.map((p) => {
        const ok = kind !== "internet" || deliverable(p.code, coverage);
        return (
          <label class="ht-opt" data-off={ok ? undefined : ""} key={p.code}>
            <input type="radio" name={name} value={p.code} checked={value === p.code} disabled={!ok} onChange={() => onPick(p.code)} />
            <span class="ht-opt-body">
              <span class="ht-opt-row">
                <span class="ht-opt-name">{p.name}</span>
                <span class="ht-opt-price">{chf(p.monthly_rappen)}</span>
              </span>
              <span class="ht-opt-claim">{ok ? claim(p.code, p.description) : `An PLZ ${coverage?.postal_code ?? ""} nicht verfügbar.`}</span>
            </span>
          </label>
        );
      })}
    </fieldset>
  );
}

interface Props {
  catalog: Catalog;
  selection: Selection;
  onChange: (s: Selection) => void;
  coverage: Coverage | null;
  quote: Quote | null;
  error: string;
  busy: boolean;
  onCheckout: () => void;
}

export function Configurator({ catalog, selection, onChange, coverage, quote, error, busy, onCheckout }: Props) {
  const of = (kind: Kind) => catalog.products.filter((p) => p.kind === kind && p.active);
  const addons = of("addon").filter((a) => selection[a.contract_kind as keyof Selection] !== "");
  const pick = (kind: (typeof CORE)[number]) => (code: string) => onChange(prune({ ...selection, [kind]: code }, catalog));
  const toggle = (code: string) =>
    onChange({ ...selection, addons: selection.addons.includes(code) ? selection.addons.filter((a) => a !== code) : [...selection.addons, code] });
  const hint = quote?.next_bundle_hint;
  const empty = codesOf(selection).length === 0;

  return (
    <div class="ht-config">
      <div class="ht-config-cols">
        {CORE.map((kind) => (
          <Column key={kind} kind={kind} products={of(kind)} value={selection[kind]} coverage={coverage} onPick={pick(kind)} />
        ))}
        <fieldset class="ht-col ht-col-wide">
          <legend class="ht-label">Optionen</legend>
          {addons.length === 0 && <p class="ht-muted">Optionen erscheinen, sobald Sie ein passendes Abo wählen.</p>}
          <div class="ht-chips">
            {addons.map((a) => (
              <label class="ht-chip" key={a.code}>
                <input type="checkbox" checked={selection.addons.includes(a.code)} onChange={() => toggle(a.code)} />
                <span>
                  {a.name} <span class="ht-chip-price">+{chf(a.monthly_rappen)}</span>
                </span>
              </label>
            ))}
          </div>
        </fieldset>
      </div>

      <aside class="ht-cart" aria-label="Warenkorb" data-busy={busy ? "" : undefined}>
        <p class="ht-label">Ihr Warenkorb</p>
        {empty && <p class="ht-muted">Wählen Sie mindestens ein Abo.</p>}
        {quote && !empty && (
          <>
            <ul class="ht-lines">
              {quote.lines.map((l, i) => (
                <li key={i} data-discount={l.monthly_rappen < 0 ? "" : undefined}>
                  <span>{l.label}</span>
                  <span>{l.monthly_rappen === 0 ? "gratis" : chf(l.monthly_rappen)}</span>
                </li>
              ))}
            </ul>
            <p class="ht-total" aria-live="polite" data-testid="cart-total">
              <span class="ht-total-cur">CHF</span>
              <span class="ht-total-num">{chf(quote.monthly_rappen).replace("CHF ", "")}</span>
              <span class="ht-total-per">/ Mt.</span>
            </p>
            <p class="ht-vat" data-testid="cart-vat">
              inkl. {vatRate(quote.vat_rate_bps)} MWST ({chfExact(quote.monthly_vat_rappen)})
            </p>
            {quote.savings_rappen > 0 && (
              <p class="ht-save">
                <span class="ht-dot" aria-hidden="true" /> {quote.bundle_name ?? "Kombi"}: Sie sparen {chf(quote.savings_rappen)} / Mt.
              </p>
            )}
            {quote.one_off_rappen > 0 && <p class="ht-muted">Einmalig {chfExact(quote.one_off_rappen)} inkl. MWST</p>}
            {hint && (
              <p class="ht-hint" data-testid="cart-hint">
                Mit {hint.add_product_name} für +{chf(hint.add_monthly_rappen)} / Mt. wird daraus {hint.bundle_name}: weitere{" "}
                {chf(hint.extra_savings_rappen)} Rabatt.{" "}
                <button type="button" class="ht-link" onClick={() => onChange({ ...selection, [kindOf(catalog, hint.add_product)]: hint.add_product })}>
                  Hinzufügen
                </button>
              </p>
            )}
            {quote.unavailable && quote.unavailable.length > 0 && (
              <p class="ht-error" role="alert">
                {quote.unavailable.join(", ")} ist an dieser PLZ nicht verfügbar.
              </p>
            )}
          </>
        )}
        {error && (
          <p class="ht-error" role="alert">
            {error}
          </p>
        )}
        <button
          type="button"
          class="ht-btn ht-btn-primary"
          disabled={empty || !quote || busy || (quote.unavailable?.length ?? 0) > 0}
          onClick={onCheckout}
        >
          Bestellen (Simulation)
        </button>
        <p class="ht-fine">Simulation: Es entsteht kein Vertrag und es wird nichts verrechnet.</p>
      </aside>
    </div>
  );
}

function kindOf(catalog: Catalog, code: string): string {
  return catalog.products.find((p) => p.code === code)?.kind ?? "landline";
}
