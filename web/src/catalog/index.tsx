// /catalog: Product, Kombi Bundle, Retention Offer & Price Announcement Studio.
import "./catalog.css";

import { useState } from "preact/hooks";

import {
  type Bundle,
  crm,
  type PriceAnnouncement,
  type Product,
  PRODUCT_KINDS,
  type ProductKind,
  type RetentionOffer,
} from "../api/crm.ts";
import { formatCHF, formatCount, formatMoment } from "../format.ts";
import { Section, Stat, TableBox } from "../ui.tsx";
import { chfToRappen, Chip, ErrorNote, humanize, Icon, PageHead, toneOf, useLoad } from "../workspace/ui.tsx";
import { PriceAnnouncementDialog, ProductDialog, RetentionDialog } from "./dialogs.tsx";

export function Page() {
  const [refresh, setRefresh] = useState(0);
  const loaded = useLoad((signal) => crm.catalog({ signal }), [refresh]);
  const [kindFilter, setKindFilter] = useState<ProductKind | "all">("all");
  const [showArchived, setShowArchived] = useState(false);
  const [productDialog, setProductDialog] = useState<{ open: boolean; editing: Product | null }>({ open: false, editing: null });
  const [retentionDialog, setRetentionDialog] = useState<{ open: boolean; editing: RetentionOffer | null }>({ open: false, editing: null });
  const [announcing, setAnnouncing] = useState(false);
  const [lastAnnouncement, setLastAnnouncement] = useState<PriceAnnouncement | null>(null);
  const [actionError, setActionError] = useState<unknown>(null);
  const [busyCode, setBusyCode] = useState<string | null>(null);

  const bump = () => setRefresh((n) => n + 1);
  const cat = loaded.data;
  const products = cat?.products ?? [];
  const hardware = products.filter((p) => p.kind === "hardware");
  const activeCount = products.filter((p) => p.active).length;
  const archivedCount = products.length - activeCount;
  const activeRetention = (cat?.retention_offers ?? []).filter((o) => o.active).length;

  const visibleProducts = products.filter((p) => {
    if (!showArchived && !p.active) return false;
    if (kindFilter !== "all" && p.kind !== kindFilter) return false;
    return true;
  });

  const archiveOrRestore = async (p: Product) => {
    setBusyCode(p.code);
    setActionError(null);
    try {
      if (p.active) await crm.archiveProduct(p.code);
      else await crm.patchProduct(p.code, { active: true });
      bump();
    } catch (err) {
      setActionError(err);
    } finally {
      setBusyCode(null);
    }
  };

  const removeRetention = async (code: string) => {
    setBusyCode(code);
    setActionError(null);
    try {
      await crm.deleteRetentionOffer(code);
      bump();
    } catch (err) {
      setActionError(err);
    } finally {
      setBusyCode(null);
    }
  };

  return (
    <>
      <PageHead title="Catalog studio">
        <p>
          Manage HelvetiaTel products, Kombi Duo/Trio/Quattro bundle discounts, retention offers, and Swiss regulatory price
          announcements. Product management & Admin roles may edit.
        </p>
      </PageHead>

      <Section id="catalog-kpis" title="Catalog overview">
        <dl class="stats">
          <Stat id="kpi-active-products" label="Active products" value={cat ? formatCount(activeCount) : "–"} />
          <Stat id="kpi-archived-products" label="Archived products" value={cat ? formatCount(archivedCount) : "–"} />
          <Stat id="kpi-bundles" label="Kombi tiers" value={cat ? formatCount(cat.bundles.length) : "–"} />
          <Stat
            id="kpi-family"
            label="Family Advantage"
            value={cat ? `${cat.family_discount_percent}%` : "–"}
            note="Off extra mobile plans"
          />
          <Stat id="kpi-retention" label="Active retention offers" value={cat ? formatCount(activeRetention) : "–"} />
          <Stat
            id="kpi-announcements"
            label="Price announcements"
            value={cat ? formatCount(cat.price_announcements.length) : "–"}
          />
        </dl>
      </Section>

      <ErrorNote error={actionError ?? loaded.error} />

      <Section id="products" title="Products & tariffs" aside={cat ? `${visibleProducts.length} shown` : ""}>
        <div class="catalog-toolbar">
          <div class="filter-pills" role="group" aria-label="Filter products by kind">
            <button type="button" class="pill" aria-pressed={kindFilter === "all"} onClick={() => setKindFilter("all")}>
              All
            </button>
            {PRODUCT_KINDS.map((k) => (
              <button key={k} type="button" class="pill" aria-pressed={kindFilter === k} onClick={() => setKindFilter(k)}>
                {humanize(k)}
              </button>
            ))}
          </div>
          <div class="catalog-right">
            <label class="check">
              <input
                type="checkbox"
                checked={showArchived}
                onChange={(e) => setShowArchived((e.currentTarget as HTMLInputElement).checked)}
              />
              Show archived ({archivedCount})
            </label>
            <button
              type="button"
              class="button button-primary"
              data-testid="create-product-btn"
              onClick={() => setProductDialog({ open: true, editing: null })}
            >
              <Icon name="plus" size={16} /> Create product
            </button>
          </div>
        </div>
        <TableBox label="Products table">
          <table data-testid="catalog-products">
            <caption class="visually-hidden">HelvetiaTel product catalog</caption>
            <thead>
              <tr>
                <th scope="col">Product</th>
                <th scope="col">Kind</th>
                <th scope="col">Monthly</th>
                <th scope="col">One-off</th>
                <th scope="col">Terms</th>
                <th scope="col">Included HW</th>
                <th scope="col">Status</th>
                <th scope="col">
                  <span class="visually-hidden">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {visibleProducts.map((p) => (
                <tr key={p.code} data-testid={`product-${p.code}`}>
                  <th scope="row">
                    {p.name} <code class="muted">{p.code}</code>
                    <div class="desc-cell">{p.description}</div>
                  </th>
                  <td>
                    {humanize(p.kind)}
                    {p.kind === "addon" && p.contract_kind ? <span class="muted block">on {p.contract_kind}</span> : null}
                  </td>
                  <td>{p.monthly_rappen > 0 ? formatCHF(p.monthly_rappen) : "–"}</td>
                  <td>{p.one_off_rappen > 0 ? formatCHF(p.one_off_rappen) : "–"}</td>
                  <td>{p.kind === "hardware" ? "One-off" : `${p.min_term_months}m / ${p.notice_days}d`}</td>
                  <td>{p.includes ? <code>{p.includes}</code> : "–"}</td>
                  <td>
                    <Chip tone={p.active ? "good" : "neutral"}>{p.active ? "Active" : "Archived"}</Chip>
                  </td>
                  <td>
                    <div class="row-actions">
                      <button
                        type="button"
                        class="button button-small"
                        onClick={() => setProductDialog({ open: true, editing: p })}
                      >
                        Edit <span class="visually-hidden">{p.code}</span>
                      </button>
                      <button
                        type="button"
                        class="button button-small"
                        disabled={busyCode === p.code}
                        onClick={() => void archiveOrRestore(p)}
                      >
                        {p.active ? "Archive" : "Restore"} <span class="visually-hidden">{p.code}</span>
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
              {cat && visibleProducts.length === 0 && (
                <tr>
                  <td colSpan={8} class="empty">
                    No products match this filter.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </TableBox>
      </Section>

      <Section id="bundles" title="Kombi bundle discounts & Family Advantage">
        <p class="family-callout">
          <strong>Family Advantage ({cat?.family_discount_percent ?? 20}%):</strong> every additional mobile plan on the same
          customer account after the highest-priced plan receives an automatic {cat?.family_discount_percent ?? 20}% monthly discount.
        </p>
        <ul class="cards" data-testid="bundle-cards">
          {(cat?.bundles ?? []).map((b) => (
            <BundleCard key={b.code} bundle={b} hardware={hardware} onSaved={bump} />
          ))}
        </ul>
      </Section>

      <Section
        id="retention"
        title="Retention offers"
        aside={
          <button
            type="button"
            class="button button-small"
            data-testid="new-retention-btn"
            onClick={() => setRetentionDialog({ open: true, editing: null })}
          >
            <Icon name="plus" size={14} /> New retention offer
          </button>
        }
      >
        <TableBox label="Retention offers table">
          <table data-testid="retention-offers">
            <caption class="visually-hidden">Pre-approved retention offers</caption>
            <thead>
              <tr>
                <th scope="col">Offer</th>
                <th scope="col">Discount</th>
                <th scope="col">Duration</th>
                <th scope="col">One-off credit</th>
                <th scope="col">Free hardware</th>
                <th scope="col">Status</th>
                <th scope="col">
                  <span class="visually-hidden">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {(cat?.retention_offers ?? []).map((o) => (
                <tr key={o.code} data-testid={`offer-${o.code}`}>
                  <th scope="row">
                    {o.name} <code class="muted">{o.code}</code>
                    <div class="desc-cell">{o.description}</div>
                  </th>
                  <td>{o.discount_percent > 0 ? `−${o.discount_percent}%` : "–"}</td>
                  <td>{o.duration_months > 0 ? `${o.duration_months} mo` : "–"}</td>
                  <td>{o.one_off_credit_rappen ? formatCHF(o.one_off_credit_rappen) : "–"}</td>
                  <td>{o.free_hardware ? <code>{o.free_hardware}</code> : "–"}</td>
                  <td>
                    <Chip tone={toneOf(o.active ? "active" : "inactive")}>{o.active ? "Active" : "Inactive"}</Chip>
                  </td>
                  <td>
                    <div class="row-actions">
                      <button
                        type="button"
                        class="button button-small"
                        onClick={() => setRetentionDialog({ open: true, editing: o })}
                      >
                        Edit <span class="visually-hidden">{o.code}</span>
                      </button>
                      <button
                        type="button"
                        class="button button-small"
                        disabled={busyCode === o.code}
                        onClick={() => void removeRetention(o.code)}
                      >
                        Delete <span class="visually-hidden">{o.code}</span>
                      </button>
                    </div>
                  </td>
                </tr>
              ))}
              {cat && cat.retention_offers.length === 0 && (
                <tr>
                  <td colSpan={7} class="empty">
                    No retention offers defined.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </TableBox>
      </Section>

      <Section
        id="announcements"
        title="Price announcements & special cancellation rights"
        aside={
          <button
            type="button"
            class="button button-primary button-small"
            data-testid="announce-price-btn"
            onClick={() => setAnnouncing(true)}
          >
            <Icon name="tag" size={14} /> Announce price change
          </button>
        }
      >
        {lastAnnouncement && (
          <div class="announce-banner" role="status" data-testid="announcement-result">
            <p>
              <strong>Announcement {lastAnnouncement.id} published:</strong> <code>{lastAnnouncement.product_code}</code>{" "}
              updated from {formatCHF(lastAnnouncement.old_monthly_rappen)} to{" "}
              <strong>{formatCHF(lastAnnouncement.new_monthly_rappen)}/mo</strong> effective{" "}
              <strong>{lastAnnouncement.effective_date}</strong>. Granted fee-free special cancellation rights (until{" "}
              {lastAnnouncement.special_cancellation_until}) to{" "}
              <strong>{lastAnnouncement.affected_customers}</strong> live customer contract
              {lastAnnouncement.affected_customers === 1 ? "" : "s"}.
            </p>
          </div>
        )}
        <TableBox label="Price announcements history">
          <table data-testid="price-announcements">
            <caption class="visually-hidden">Published price adjustments</caption>
            <thead>
              <tr>
                <th scope="col">ID</th>
                <th scope="col">Product</th>
                <th scope="col">Old price</th>
                <th scope="col">New price</th>
                <th scope="col">Effective</th>
                <th scope="col">Special cancel until</th>
                <th scope="col">Affected</th>
                <th scope="col">Announced</th>
              </tr>
            </thead>
            <tbody>
              {[...(cat?.price_announcements ?? [])].reverse().map((a) => (
                <tr key={a.id}>
                  <th scope="row">{a.id}</th>
                  <td>
                    <code>{a.product_code}</code>
                  </td>
                  <td>{formatCHF(a.old_monthly_rappen)}</td>
                  <td>{formatCHF(a.new_monthly_rappen)}</td>
                  <td>{a.effective_date}</td>
                  <td>{a.special_cancellation_until}</td>
                  <td>{formatCount(a.affected_customers)}</td>
                  <td>{formatMoment(a.announced_at)}</td>
                </tr>
              ))}
              {cat && cat.price_announcements.length === 0 && (
                <tr>
                  <td colSpan={8} class="empty">
                    No price announcements published yet.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </TableBox>
      </Section>

      {productDialog.open && (
        <ProductDialog
          editing={productDialog.editing}
          hardware={hardware}
          onClose={() => setProductDialog({ open: false, editing: null })}
          onSaved={() => {
            setProductDialog({ open: false, editing: null });
            bump();
          }}
        />
      )}
      {retentionDialog.open && (
        <RetentionDialog
          editing={retentionDialog.editing}
          hardware={hardware}
          onClose={() => setRetentionDialog({ open: false, editing: null })}
          onSaved={() => {
            setRetentionDialog({ open: false, editing: null });
            bump();
          }}
        />
      )}
      {announcing && (
        <PriceAnnouncementDialog
          products={products}
          onClose={() => setAnnouncing(false)}
          onAnnounced={(a) => {
            setAnnouncing(false);
            setLastAnnouncement(a);
            bump();
          }}
        />
      )}
    </>
  );
}

function BundleCard({ bundle, hardware, onSaved }: { bundle: Bundle; hardware: Product[]; onSaved: () => void }) {
  const [name, setName] = useState(bundle.name);
  const [discountChf, setDiscountChf] = useState((bundle.discount_rappen / 100).toFixed(2));
  const [freeHw, setFreeHw] = useState(bundle.free_hardware ?? "");
  const [busy, setBusy] = useState(false);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState<unknown>(null);

  const discountRappen = chfToRappen(discountChf);
  const valid = name.trim().length >= 2 && Number.isFinite(discountRappen) && discountRappen >= 0 && discountRappen <= 100_000;

  const submit = async (e: Event) => {
    e.preventDefault();
    if (!valid || busy) return;
    setBusy(true);
    setError(null);
    setSaved(false);
    try {
      await crm.patchBundle(bundle.code, {
        name: name.trim(),
        discount_rappen: discountRappen,
        free_hardware: freeHw,
      });
      setSaved(true);
      onSaved();
    } catch (err) {
      setError(err);
    } finally {
      setBusy(false);
    }
  };

  return (
    <li class="card bundle-card" data-testid={`bundle-${bundle.code}`}>
      <header class="card-head">
        <Icon name="tag" size={20} />
        <div>
          <h3>{bundle.name}</h3>
          <p class="muted">
            <code>{bundle.code}</code> · saves {formatCHF(bundle.discount_rappen)}/mo
          </p>
        </div>
      </header>
      <div class="bundle-rules">
        <span>
          Requires: {bundle.requires.map((k) => humanize(k)).join(" + ")}
          {bundle.any_of && bundle.any_of.length > 0 ? ` + any of (${bundle.any_of.map((k) => humanize(k)).join(" / ")})` : ""}
        </span>
      </div>
      <form class="modal-form" onSubmit={(e) => void submit(e)}>
        <div class="field-grid">
          <div class="field">
            <label for={`b-name-${bundle.code}`}>Display name</label>
            <input id={`b-name-${bundle.code}`} value={name} onInput={(e) => setName((e.currentTarget as HTMLInputElement).value)} />
          </div>
          <div class="field">
            <label for={`b-disc-${bundle.code}`}>Monthly discount, CHF</label>
            <input
              id={`b-disc-${bundle.code}`}
              inputMode="decimal"
              value={discountChf}
              onInput={(e) => setDiscountChf((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
        </div>
        <div class="field">
          <label for={`b-hw-${bundle.code}`}>Free hardware</label>
          <select id={`b-hw-${bundle.code}`} value={freeHw} onChange={(e) => setFreeHw((e.currentTarget as HTMLSelectElement).value)}>
            <option value="">None</option>
            {hardware.map((hw) => (
              <option key={hw.code} value={hw.code}>
                {hw.name} ({hw.code})
              </option>
            ))}
          </select>
        </div>
        <div class="actions">
          <button type="submit" class="button" disabled={busy || !valid}>
            {busy ? "Saving…" : `Save ${bundle.name}`}
          </button>
          {saved && (
            <span class="muted" role="status">
              Saved and audited.
            </span>
          )}
        </div>
        <ErrorNote error={error} />
      </form>
    </li>
  );
}
