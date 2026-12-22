// Onboarding ("+ New Customer") and Master Data / Address Move dialogs with
// live Swiss PLZ fibre availability checks.
import { useEffect, useState } from "preact/hooks";

import {
  type Coverage,
  crm,
  type CustomerOverview,
  type CustomerPatch,
  type CustomerUpdateResult,
  type Product,
} from "../api/crm.ts";
import { formatCHF, formatCount } from "../format.ts";
import { Chip, ErrorNote, humanize, Modal, useLoad } from "../workspace/ui.tsx";

const SWISS_PLZ = /^[1-9]\d{3}$/;

export function CoverageBadge({ coverage, loading }: { coverage: Coverage | null; loading: boolean }) {
  if (loading) {
    return (
      <div class="coverage-box" role="status">
        Checking Swiss fibre footprint…
      </div>
    );
  }
  if (!coverage) return null;
  const label = coverage.fiber_10g ? "Fiber 10G" : coverage.fiber_1g ? "Fiber 1G" : "5G Home only";
  const tone = coverage.fiber_10g ? "good" : coverage.fiber_1g ? "good" : "warn";
  return (
    <div
      class={coverage.fiber_1g ? "coverage-box" : "coverage-box coverage-box-warn"}
      role="status"
      data-testid="coverage-result"
    >
      <div class="coverage-head">
        <Chip tone={tone}>{label}</Chip>
        <strong>
          PLZ {coverage.postal_code} · {coverage.city}
        </strong>
        <span>up to {formatCount(coverage.max_down_mbit)} Mbit/s</span>
      </div>
      <p class="muted">
        {coverage.note} Recommended: <code>{coverage.recommended_product}</code>.
      </p>
    </div>
  );
}

function useCoverage(postalCode: string): { data: Coverage | null; loading: boolean } {
  const [state, setState] = useState<{ data: Coverage | null; loading: boolean }>({ data: null, loading: false });
  useEffect(() => {
    const trimmed = postalCode.trim();
    if (!SWISS_PLZ.test(trimmed)) {
      setState({ data: null, loading: false });
      return;
    }
    const abort = new AbortController();
    const timer = setTimeout(() => {
      setState((s) => ({ ...s, loading: true }));
      crm
        .coverage(trimmed, { signal: abort.signal })
        .then(
          (data) => !abort.signal.aborted && setState({ data, loading: false }),
          () => !abort.signal.aborted && setState({ data: null, loading: false }),
        );
    }, 150);
    return () => {
      clearTimeout(timer);
      abort.abort();
    };
  }, [postalCode]);
  return state;
}

function productAvailable(product: Product, cov: Coverage | null): boolean {
  if (!cov || product.kind !== "internet") return true;
  if (product.code === "fiber_10g") return cov.fiber_10g;
  if (product.code === "fiber_1g") return cov.fiber_1g;
  if (product.code === "home_5g") return cov.home_5g;
  return true;
}

export function OnboardDialog({ onClose, onCreated }: { onClose: () => void; onCreated: (overview: CustomerOverview) => void }) {
  const catalog = useLoad((signal) => crm.catalog({ signal }), []);
  const [name, setName] = useState("");
  const [segment, setSegment] = useState("private");
  const [language, setLanguage] = useState("de");
  const [street, setStreet] = useState("");
  const [postalCode, setPostalCode] = useState("8004");
  const [city, setCity] = useState("Zürich");
  const [cityTouched, setCityTouched] = useState(false);
  const [birthDate, setBirthDate] = useState("1988-06-15");
  const [phone, setPhone] = useState("");
  const [email, setEmail] = useState("");
  const [selected, setSelected] = useState<string[]>(["fiber_1g", "mobile_plus_5g"]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const cov = useCoverage(postalCode);

  useEffect(() => {
    if (cov.data && !cityTouched) setCity(cov.data.city);
  }, [cov.data, cityTouched]);

  // If coverage drops an unavailable internet product, swap it cleanly for the recommended product.
  useEffect(() => {
    if (!cov.data || !catalog.data) return;
    const products = catalog.data.products;
    setSelected((prev) =>
      prev.map((code) => {
        const p = products.find((item) => item.code === code);
        if (p && !productAvailable(p, cov.data)) return cov.data?.recommended_product ?? code;
        return code;
      }),
    );
  }, [cov.data, catalog.data]);

  const sellable = (catalog.data?.products ?? []).filter((p) => p.active && p.kind !== "hardware");
  const groups = (["internet", "mobile", "tv", "landline", "addon"] as const)
    .map((kind) => ({ kind, items: sellable.filter((p) => p.kind === kind) }))
    .filter((g) => g.items.length > 0);

  const toggleProduct = (p: Product) => {
    setSelected((prev) => {
      if (prev.includes(p.code)) return prev.filter((c) => c !== p.code);
      if (p.kind === "internet" || p.kind === "tv" || p.kind === "landline") {
        // One internet, TV or landline subscription at most: replace same kind.
        const withoutSameKind = prev.filter((code) => {
          const other = sellable.find((item) => item.code === code);
          return other?.kind !== p.kind;
        });
        return [...withoutSameKind, p.code];
      }
      return [...prev, p.code];
    });
  };

  const monthlySum = selected.reduce((sum, code) => sum + (sellable.find((p) => p.code === code)?.monthly_rappen ?? 0), 0);
  const valid =
    name.trim().length >= 2 &&
    street.trim().length >= 2 &&
    SWISS_PLZ.test(postalCode.trim()) &&
    /^\d{4}-\d{2}-\d{2}$/.test(birthDate.trim()) &&
    selected.length > 0;

  const submit = async (e: Event) => {
    e.preventDefault();
    if (!valid || busy) return;
    setBusy(true);
    setError(null);
    try {
      const overview = await crm.createCustomer({
        name: name.trim(),
        segment,
        language,
        street: street.trim(),
        postal_code: postalCode.trim(),
        city: city.trim() || cov.data?.city || "",
        birth_date: birthDate.trim(),
        ...(phone.trim() ? { phone: phone.trim() } : {}),
        ...(email.trim() ? { email: email.trim() } : {}),
        products: selected,
      });
      onCreated(overview);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal title="Onboard new customer" id="onboard-title" testId="onboard-dialog" wide onClose={onClose}>
      <form class="modal-form" onSubmit={(e) => void submit(e)}>
        <div class="field-grid">
          <div class="field">
            <label for="ob-name">Full name / Company</label>
            <input id="ob-name" required value={name} placeholder="e.g. Elena Muster" onInput={(e) => setName((e.currentTarget as HTMLInputElement).value)} />
          </div>
          <div class="field">
            <label for="ob-segment">Segment</label>
            <select id="ob-segment" value={segment} onChange={(e) => setSegment((e.currentTarget as HTMLSelectElement).value)}>
              <option value="private">Private</option>
              <option value="business">Business</option>
            </select>
          </div>
          <div class="field">
            <label for="ob-lang">Language</label>
            <select id="ob-lang" value={language} onChange={(e) => setLanguage((e.currentTarget as HTMLSelectElement).value)}>
              <option value="de">DE</option>
              <option value="fr">FR</option>
              <option value="it">IT</option>
              <option value="en">EN</option>
            </select>
          </div>
          <div class="field">
            <label for="ob-birth">Birth date (YYYY-MM-DD)</label>
            <input id="ob-birth" required value={birthDate} onInput={(e) => setBirthDate((e.currentTarget as HTMLInputElement).value)} />
          </div>
        </div>
        <div class="field-grid">
          <div class="field">
            <label for="ob-street">Street & number</label>
            <input id="ob-street" required value={street} placeholder="Musterstrasse 10" onInput={(e) => setStreet((e.currentTarget as HTMLInputElement).value)} />
          </div>
          <div class="field">
            <label for="ob-plz">Swiss postcode (PLZ)</label>
            <input
              id="ob-plz"
              required
              inputMode="numeric"
              maxLength={4}
              value={postalCode}
              onInput={(e) => {
                setCityTouched(false);
                setPostalCode((e.currentTarget as HTMLInputElement).value);
              }}
            />
          </div>
          <div class="field">
            <label for="ob-city">City</label>
            <input
              id="ob-city"
              value={city}
              onInput={(e) => {
                setCityTouched(true);
                setCity((e.currentTarget as HTMLInputElement).value);
              }}
            />
          </div>
        </div>
        <CoverageBadge coverage={cov.data} loading={cov.loading} />
        <div class="field-grid">
          <div class="field">
            <label for="ob-phone">Phone (optional, synthetic)</label>
            <input
              id="ob-phone"
              value={phone}
              placeholder="+41 00 000 00 xx (auto if empty)"
              onInput={(e) => setPhone((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div class="field">
            <label for="ob-email">Email (optional, @example.com)</label>
            <input
              id="ob-email"
              value={email}
              placeholder="auto-generated @example.com if empty"
              onInput={(e) => setEmail((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
        </div>
        <div>
          <p class="field-hint">
            Initial products ({selected.length} selected · list sum {formatCHF(monthlySum)}/mo before Kombi discounts):
          </p>
          <div class="product-picker" role="group" aria-label="Initial products" tabIndex={0}>
            {groups.map((g) => (
              <div key={g.kind} class="product-group">
                <h3>{humanize(g.kind)}</h3>
                <div class="product-options">
                  {g.items.map((p) => {
                    const checked = selected.includes(p.code);
                    const avail = productAvailable(p, cov.data);
                    const cls = [
                      "product-option",
                      checked ? "product-option-selected" : "",
                      !avail ? "product-option-disabled" : "",
                    ]
                      .filter(Boolean)
                      .join(" ");
                    return (
                      <label key={p.code} class={cls}>
                        <input type="checkbox" checked={checked} disabled={!avail} onChange={() => toggleProduct(p)} />
                        <span>
                          <strong>{p.name}</strong>
                          <span class="product-option-meta">
                            {formatCHF(p.monthly_rappen)}/mo{!avail ? " · unavailable at PLZ" : ""}
                          </span>
                        </span>
                      </label>
                    );
                  })}
                </div>
              </div>
            ))}
          </div>
        </div>
        <ErrorNote error={error ?? catalog.error} />
        <div class="actions">
          <button type="submit" class="button button-primary" disabled={busy || !valid}>
            {busy ? "Onboarding…" : "Create customer & provision"}
          </button>
          <button type="button" class="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function EditCustomerDialog({
  overview,
  onClose,
  onSaved,
}: {
  overview: CustomerOverview;
  onClose: () => void;
  onSaved: (result: CustomerUpdateResult) => void;
}) {
  const c = overview.customer;
  const [name, setName] = useState(c.name);
  const [email, setEmail] = useState(c.email);
  const [phone, setPhone] = useState(c.phone);
  const [language, setLanguage] = useState(c.language);
  const [segment, setSegment] = useState(c.segment);
  const [status, setStatus] = useState(c.status);
  const [street, setStreet] = useState(c.street ?? "");
  const [postalCode, setPostalCode] = useState(c.postal_code ?? "");
  const [city, setCity] = useState(c.city);
  const [cityTouched, setCityTouched] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const cov = useCoverage(postalCode);
  const moved = postalCode.trim() !== (c.postal_code ?? "");

  useEffect(() => {
    if (moved && cov.data && !cityTouched) setCity(cov.data.city);
  }, [moved, cov.data, cityTouched]);

  const activeFiber = overview.contracts.find(
    (k) => (k.status === "active" || k.status === "pending_cancellation") && (k.code === "fiber_10g" || k.code === "fiber_1g" || k.kind === "internet"),
  );
  const previewWarning =
    moved && cov.data && activeFiber && ((activeFiber.code === "fiber_10g" && !cov.data.fiber_10g) || (activeFiber.code === "fiber_1g" && !cov.data.fiber_1g))
      ? `${activeFiber.product} is not available at PLZ ${cov.data.postal_code} (${cov.data.city}). Consider switching to ${cov.data.recommended_product} (5G Home).`
      : null;

  const buildPatch = (): CustomerPatch => {
    const patch: CustomerPatch = {};
    if (name.trim() !== c.name) patch.name = name.trim();
    if (email.trim() !== c.email) patch.email = email.trim();
    if (phone.trim() !== c.phone) patch.phone = phone.trim();
    if (language !== c.language) patch.language = language;
    if (segment !== c.segment) patch.segment = segment;
    if (status !== c.status) patch.status = status;
    if (street.trim() !== (c.street ?? "")) patch.street = street.trim();
    if (postalCode.trim() !== (c.postal_code ?? "")) patch.postal_code = postalCode.trim();
    if (city.trim() !== c.city) patch.city = city.trim();
    return patch;
  };

  const patch = buildPatch();
  const hasChanges = Object.keys(patch).length > 0;

  const submit = async (e: Event) => {
    e.preventDefault();
    if (!hasChanges || busy) return;
    setBusy(true);
    setError(null);
    try {
      const res = await crm.patchCustomer(c.id, patch);
      onSaved(res);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal title={`Edit / Move address · ${c.id}`} id="edit-customer-title" testId="edit-customer-dialog" wide onClose={onClose}>
      <form class="modal-form" onSubmit={(e) => void submit(e)}>
        <div class="field-grid">
          <div class="field">
            <label for="ec-name">Name</label>
            <input id="ec-name" required value={name} onInput={(e) => setName((e.currentTarget as HTMLInputElement).value)} />
          </div>
          <div class="field">
            <label for="ec-email">Email (@example.com)</label>
            <input id="ec-email" required value={email} onInput={(e) => setEmail((e.currentTarget as HTMLInputElement).value)} />
          </div>
          <div class="field">
            <label for="ec-phone">Phone (+41 00 000 00 xx)</label>
            <input id="ec-phone" required value={phone} onInput={(e) => setPhone((e.currentTarget as HTMLInputElement).value)} />
          </div>
        </div>
        <div class="field-grid">
          <div class="field">
            <label for="ec-lang">Language</label>
            <select id="ec-lang" value={language} onChange={(e) => setLanguage((e.currentTarget as HTMLSelectElement).value)}>
              <option value="de">DE</option>
              <option value="fr">FR</option>
              <option value="it">IT</option>
              <option value="en">EN</option>
            </select>
          </div>
          <div class="field">
            <label for="ec-segment">Segment</label>
            <select id="ec-segment" value={segment} onChange={(e) => setSegment((e.currentTarget as HTMLSelectElement).value)}>
              <option value="private">Private</option>
              <option value="business">Business</option>
            </select>
          </div>
          <div class="field">
            <label for="ec-status">Account status</label>
            <select id="ec-status" value={status} onChange={(e) => setStatus((e.currentTarget as HTMLSelectElement).value)}>
              <option value="active">Active</option>
              <option value="suspended">Suspended</option>
              <option value="cancelled">Cancelled</option>
            </select>
          </div>
        </div>
        <div class="field-grid">
          <div class="field">
            <label for="ec-street">Street</label>
            <input id="ec-street" required value={street} onInput={(e) => setStreet((e.currentTarget as HTMLInputElement).value)} />
          </div>
          <div class="field">
            <label for="ec-plz">Swiss postcode (PLZ)</label>
            <input
              id="ec-plz"
              required
              inputMode="numeric"
              maxLength={4}
              value={postalCode}
              onInput={(e) => {
                setCityTouched(false);
                setPostalCode((e.currentTarget as HTMLInputElement).value);
              }}
            />
          </div>
          <div class="field">
            <label for="ec-city">City</label>
            <input
              id="ec-city"
              required
              value={city}
              onInput={(e) => {
                setCityTouched(true);
                setCity((e.currentTarget as HTMLInputElement).value);
              }}
            />
          </div>
        </div>
        <CoverageBadge coverage={cov.data} loading={cov.loading} />
        {previewWarning && (
          <div class="move-warning" role="status" data-testid="move-preview-warning">
            <p>
              <strong>Address move warning:</strong> {previewWarning}
            </p>
          </div>
        )}
        <ErrorNote error={error} />
        <div class="actions">
          <button type="submit" class="button button-primary" disabled={busy || !hasChanges}>
            {busy ? "Saving…" : "Save changes"}
          </button>
          <button type="button" class="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
