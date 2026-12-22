// Dialogs for Catalog Studio: Create/Edit Product, Create/Edit Retention Offer,
// and Price Adjustment Announcement Wizard.
import { useState } from "preact/hooks";

import {
  crm,
  type PriceAnnouncement,
  type Product,
  PRODUCT_KINDS,
  type ProductKind,
  type RetentionOffer,
} from "../api/crm.ts";
import { formatCHF } from "../format.ts";
import { chfToRappen, Chip, ErrorNote, humanize, Modal } from "../workspace/ui.tsx";

const CORE_KINDS: readonly ProductKind[] = ["mobile", "internet", "tv", "landline"];
const CODE_RE = /^[a-z][a-z0-9_]{1,39}$/;

export function ProductDialog({
  editing,
  hardware,
  onClose,
  onSaved,
}: {
  editing: Product | null;
  hardware: Product[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const isEdit = editing !== null;
  const [code, setCode] = useState(editing?.code ?? "");
  const [name, setName] = useState(editing?.name ?? "");
  const [kind, setKind] = useState<ProductKind>(editing?.kind ?? "mobile");
  const [contractKind, setContractKind] = useState<ProductKind>(editing?.contract_kind || "mobile");
  const [monthlyChf, setMonthlyChf] = useState(editing ? (editing.monthly_rappen / 100).toFixed(2) : "39.00");
  const [oneOffChf, setOneOffChf] = useState(editing ? (editing.one_off_rappen / 100).toFixed(2) : "0.00");
  const [minTerm, setMinTerm] = useState(String(editing?.min_term_months ?? (kind === "internet" ? 24 : 12)));
  const [noticeDays, setNoticeDays] = useState(String(editing?.notice_days ?? 60));
  const [includes, setIncludes] = useState(editing?.includes ?? "");
  const [description, setDescription] = useState(editing?.description ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const isHardware = kind === "hardware";
  const monthlyRappen = isHardware ? 0 : chfToRappen(monthlyChf);
  const oneOffRappen = chfToRappen(oneOffChf || "0");
  const term = isHardware ? 0 : Math.trunc(Number(minTerm));
  const notice = isHardware ? 0 : Math.trunc(Number(noticeDays));

  const valid =
    (isEdit || CODE_RE.test(code.trim().toLowerCase())) &&
    name.trim().length >= 2 &&
    Number.isFinite(monthlyRappen) &&
    (isHardware ? monthlyRappen === 0 : monthlyRappen >= 1 && monthlyRappen <= 100_000) &&
    Number.isFinite(oneOffRappen) &&
    oneOffRappen >= 0 &&
    oneOffRappen <= 500_000 &&
    Number.isFinite(term) &&
    term >= 0 &&
    term <= 36 &&
    Number.isFinite(notice) &&
    notice >= 0 &&
    notice <= 180;

  const submit = async (e: Event) => {
    e.preventDefault();
    if (!valid || busy) return;
    setBusy(true);
    setError(null);
    try {
      if (isEdit && editing) {
        await crm.patchProduct(editing.code, {
          name: name.trim(),
          ...(kind === "addon" ? { contract_kind: contractKind } : {}),
          monthly_rappen: monthlyRappen,
          one_off_rappen: oneOffRappen,
          includes: isHardware ? "" : includes,
          description: description.trim() || name.trim(),
          min_term_months: term,
          notice_days: notice,
        });
      } else {
        await crm.createProduct({
          code: code.trim().toLowerCase(),
          name: name.trim(),
          kind,
          ...(kind === "addon" ? { contract_kind: contractKind } : {}),
          monthly_rappen: monthlyRappen,
          one_off_rappen: oneOffRappen,
          ...(includes && !isHardware ? { includes } : {}),
          description: description.trim() || name.trim(),
          min_term_months: term,
          notice_days: notice,
        });
      }
      onSaved();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      title={isEdit ? `Edit product · ${editing.code}` : "Create catalog product"}
      id="product-dialog-title"
      testId="product-dialog"
      wide
      onClose={onClose}
    >
      <form class="modal-form" onSubmit={(e) => void submit(e)}>
        <div class="field-grid">
          <div class="field">
            <label for="prod-code">Catalog code</label>
            <input
              id="prod-code"
              required
              disabled={isEdit}
              value={code}
              placeholder="e.g. mobile_swiss_max"
              onInput={(e) => setCode((e.currentTarget as HTMLInputElement).value)}
            />
            {!isEdit && <span class="field-hint">Lowercase a–z, 0–9, underscore (2–40 chars).</span>}
          </div>
          <div class="field">
            <label for="prod-name">Product name</label>
            <input
              id="prod-name"
              required
              value={name}
              placeholder="e.g. Mobile Swiss Max"
              onInput={(e) => setName((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div class="field">
            <label for="prod-kind">Kind</label>
            <select
              id="prod-kind"
              disabled={isEdit}
              value={kind}
              onChange={(e) => {
                const next = (e.currentTarget as HTMLSelectElement).value as ProductKind;
                setKind(next);
                if (next === "hardware") {
                  setMonthlyChf("0.00");
                  setMinTerm("0");
                  setNoticeDays("0");
                  setIncludes("");
                } else if (next === "internet") {
                  setMinTerm("24");
                }
              }}
            >
              {PRODUCT_KINDS.map((k) => (
                <option key={k} value={k}>
                  {humanize(k)}
                </option>
              ))}
            </select>
          </div>
          {kind === "addon" && (
            <div class="field">
              <label for="prod-ckind">Parent contract kind</label>
              <select
                id="prod-ckind"
                value={contractKind}
                onChange={(e) => setContractKind((e.currentTarget as HTMLSelectElement).value as ProductKind)}
              >
                {CORE_KINDS.map((k) => (
                  <option key={k} value={k}>
                    {humanize(k)}
                  </option>
                ))}
              </select>
            </div>
          )}
        </div>
        <div class="field-grid">
          <div class="field">
            <label for="prod-monthly">Monthly price, CHF (incl. MWST)</label>
            <input
              id="prod-monthly"
              inputMode="decimal"
              disabled={isHardware}
              value={isHardware ? "0.00" : monthlyChf}
              onInput={(e) => setMonthlyChf((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div class="field">
            <label for="prod-oneoff">One-off price, CHF</label>
            <input
              id="prod-oneoff"
              inputMode="decimal"
              value={oneOffChf}
              onInput={(e) => setOneOffChf((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div class="field">
            <label for="prod-term">Min term (months)</label>
            <input
              id="prod-term"
              inputMode="numeric"
              disabled={isHardware}
              value={isHardware ? "0" : minTerm}
              onInput={(e) => setMinTerm((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div class="field">
            <label for="prod-notice">Notice period (days)</label>
            <input
              id="prod-notice"
              inputMode="numeric"
              disabled={isHardware}
              value={isHardware ? "0" : noticeDays}
              onInput={(e) => setNoticeDays((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
        </div>
        {!isHardware && (
          <div class="field">
            <label for="prod-hw">Included hardware (optional)</label>
            <select id="prod-hw" value={includes} onChange={(e) => setIncludes((e.currentTarget as HTMLSelectElement).value)}>
              <option value="">None</option>
              {hardware.map((hw) => (
                <option key={hw.code} value={hw.code}>
                  {hw.name} ({hw.code})
                </option>
              ))}
            </select>
          </div>
        )}
        <div class="field">
          <label for="prod-desc">Description</label>
          <textarea
            id="prod-desc"
            rows={2}
            value={description}
            placeholder="Concise plan benefits and speeds"
            onInput={(e) => setDescription((e.currentTarget as HTMLTextAreaElement).value)}
          />
        </div>
        <ErrorNote error={error} />
        <div class="actions">
          <button type="submit" class="button button-primary" disabled={busy || !valid}>
            {busy ? "Saving…" : isEdit ? "Save product" : "Create product"}
          </button>
          <button type="button" class="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function RetentionDialog({
  editing,
  hardware,
  onClose,
  onSaved,
}: {
  editing: RetentionOffer | null;
  hardware: Product[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const isEdit = editing !== null;
  const [code, setCode] = useState(editing?.code ?? "");
  const [name, setName] = useState(editing?.name ?? "");
  const [discount, setDiscount] = useState(String(editing?.discount_percent ?? 20));
  const [months, setMonths] = useState(String(editing?.duration_months ?? 12));
  const [creditChf, setCreditChf] = useState(editing?.one_off_credit_rappen ? (editing.one_off_credit_rappen / 100).toFixed(2) : "0.00");
  const [freeHw, setFreeHw] = useState(editing?.free_hardware ?? "");
  const [description, setDescription] = useState(editing?.description ?? "");
  const [active, setActive] = useState(editing?.active ?? true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const pct = Math.trunc(Number(discount));
  const dur = Math.trunc(Number(months));
  const creditRappen = chfToRappen(creditChf || "0");
  const valid =
    (isEdit || CODE_RE.test(code.trim().toLowerCase())) &&
    name.trim().length >= 2 &&
    Number.isFinite(pct) &&
    pct >= 0 &&
    pct <= 50 &&
    Number.isFinite(dur) &&
    dur >= 0 &&
    dur <= 36 &&
    (pct === 0 || dur >= 1) &&
    Number.isFinite(creditRappen) &&
    creditRappen >= 0 &&
    creditRappen <= 500_000;

  const submit = async (e: Event) => {
    e.preventDefault();
    if (!valid || busy) return;
    setBusy(true);
    setError(null);
    try {
      await crm.saveRetentionOffer({
        code: code.trim().toLowerCase(),
        name: name.trim(),
        discount_percent: pct,
        duration_months: pct === 0 ? 0 : dur,
        description: description.trim() || name.trim(),
        active,
        ...(creditRappen > 0 ? { one_off_credit_rappen: creditRappen } : {}),
        ...(freeHw ? { free_hardware: freeHw } : {}),
      });
      onSaved();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      title={isEdit ? `Edit retention offer · ${editing.code}` : "New retention offer"}
      id="retention-dialog-title"
      testId="retention-dialog"
      onClose={onClose}
    >
      <form class="modal-form" onSubmit={(e) => void submit(e)}>
        <div class="field-grid">
          <div class="field">
            <label for="ret-code">Offer code</label>
            <input
              id="ret-code"
              required
              disabled={isEdit}
              value={code}
              placeholder="e.g. ret_25_12m"
              onInput={(e) => setCode((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div class="field">
            <label for="ret-name">Offer name</label>
            <input
              id="ret-name"
              required
              value={name}
              placeholder="e.g. Stay & Save 25"
              onInput={(e) => setName((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
        </div>
        <div class="field-grid">
          <div class="field">
            <label for="ret-pct">Monthly discount (0–50%)</label>
            <input id="ret-pct" inputMode="numeric" value={discount} onInput={(e) => setDiscount((e.currentTarget as HTMLInputElement).value)} />
          </div>
          <div class="field">
            <label for="ret-months">Duration (months)</label>
            <input id="ret-months" inputMode="numeric" value={months} onInput={(e) => setMonths((e.currentTarget as HTMLInputElement).value)} />
          </div>
          <div class="field">
            <label for="ret-credit">One-off credit, CHF</label>
            <input id="ret-credit" inputMode="decimal" value={creditChf} onInput={(e) => setCreditChf((e.currentTarget as HTMLInputElement).value)} />
          </div>
        </div>
        <div class="field">
          <label for="ret-hw">Free hardware (optional)</label>
          <select id="ret-hw" value={freeHw} onChange={(e) => setFreeHw((e.currentTarget as HTMLSelectElement).value)}>
            <option value="">None</option>
            {hardware.map((hw) => (
              <option key={hw.code} value={hw.code}>
                {hw.name} ({hw.code})
              </option>
            ))}
          </select>
        </div>
        <div class="field">
          <label for="ret-desc">Description</label>
          <textarea id="ret-desc" rows={2} value={description} onInput={(e) => setDescription((e.currentTarget as HTMLTextAreaElement).value)} />
        </div>
        <label class="check">
          <input type="checkbox" checked={active} onChange={(e) => setActive((e.currentTarget as HTMLInputElement).checked)} />
          Active (selectable by desk agents)
        </label>
        <ErrorNote error={error} />
        <div class="actions">
          <button type="submit" class="button button-primary" disabled={busy || !valid}>
            {busy ? "Saving…" : "Save retention offer"}
          </button>
          <button type="button" class="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}

export function PriceAnnouncementDialog({
  products,
  onClose,
  onAnnounced,
}: {
  products: Product[];
  onClose: () => void;
  onAnnounced: (announcement: PriceAnnouncement) => void;
}) {
  const eligible = products.filter((p) => p.active && p.kind !== "hardware");
  const [productCode, setProductCode] = useState(eligible[0]?.code ?? "");
  const current = eligible.find((p) => p.code === productCode) ?? eligible[0];
  const [newChf, setNewChf] = useState(current ? ((current.monthly_rappen + 500) / 100).toFixed(2) : "64.00");
  const [effectiveDate, setEffectiveDate] = useState("");
  const [cancelUntil, setCancelUntil] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const newRappen = chfToRappen(newChf);
  const delta = current && Number.isFinite(newRappen) ? newRappen - current.monthly_rappen : 0;
  const valid =
    Boolean(current) &&
    Number.isFinite(newRappen) &&
    newRappen >= 1 &&
    newRappen <= 100_000 &&
    delta !== 0 &&
    (!effectiveDate.trim() || /^\d{4}-\d{2}-\d{2}$/.test(effectiveDate.trim())) &&
    (!cancelUntil.trim() || /^\d{4}-\d{2}-\d{2}$/.test(cancelUntil.trim()));

  const submit = async (e: Event) => {
    e.preventDefault();
    if (!valid || !current || busy) return;
    setBusy(true);
    setError(null);
    try {
      const a = await crm.announcePrice({
        product_code: current.code,
        new_monthly_rappen: newRappen,
        ...(effectiveDate.trim() ? { effective_date: effectiveDate.trim() } : {}),
        ...(cancelUntil.trim() ? { special_cancellation_until: cancelUntil.trim() } : {}),
      });
      onAnnounced(a);
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal title="Announce price adjustment" id="announce-price-title" testId="announce-price-dialog" onClose={onClose}>
      <form class="modal-form" onSubmit={(e) => void submit(e)}>
        <p class="muted">
          Updates the list price and all active contracts of the product. Every affected customer automatically receives a{" "}
          <strong>fee-free special cancellation right</strong> until the deadline.
        </p>
        <div class="field">
          <label for="pa-product">Product</label>
          <select
            id="pa-product"
            value={current?.code ?? ""}
            onChange={(e) => {
              const nextCode = (e.currentTarget as HTMLSelectElement).value;
              setProductCode(nextCode);
              const next = eligible.find((p) => p.code === nextCode);
              if (next) setNewChf(((next.monthly_rappen + 500) / 100).toFixed(2));
            }}
          >
            {eligible.map((p) => (
              <option key={p.code} value={p.code}>
                {p.name} ({p.code}) — currently {formatCHF(p.monthly_rappen)}/mo
              </option>
            ))}
          </select>
        </div>
        <div class="field-grid">
          <div class="field">
            <label for="pa-price">New monthly price, CHF</label>
            <input id="pa-price" inputMode="decimal" value={newChf} onInput={(e) => setNewChf((e.currentTarget as HTMLInputElement).value)} />
            {current && Number.isFinite(newRappen) && delta !== 0 && (
              <span class="field-hint">
                Change:{" "}
                <span class={delta > 0 ? "delta-up" : "delta-down"}>
                  {delta > 0 ? "+" : ""}
                  {formatCHF(delta)}/mo
                </span>
              </span>
            )}
          </div>
          <div class="field">
            <label for="pa-effective">Effective date (optional, YYYY-MM-DD)</label>
            <input
              id="pa-effective"
              value={effectiveDate}
              placeholder="Default: +30 days"
              onInput={(e) => setEffectiveDate((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div class="field">
            <label for="pa-cancel">Special cancel deadline (optional)</label>
            <input
              id="pa-cancel"
              value={cancelUntil}
              placeholder="Default: effective date"
              onInput={(e) => setCancelUntil((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
        </div>
        {current && delta === 0 && (
          <p class="note note-warn">
            <Chip tone="warn">Unchanged</Chip> Enter a different monthly price than {formatCHF(current.monthly_rappen)}.
          </p>
        )}
        <ErrorNote error={error} />
        <div class="actions">
          <button type="submit" class="button button-primary" disabled={busy || !valid}>
            {busy ? "Announcing…" : "Publish price announcement"}
          </button>
          <button type="button" class="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Modal>
  );
}
