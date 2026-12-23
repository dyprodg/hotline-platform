// /helvetiatel: the public website of the fictional HelvetiaTel AG. One
// editorial page in numbered chapters (00 to 07); the sub-paths
// (/helvetiatel/kombi, /abdeckung, …) are deep links into it. Every
// purchase is a simulation that still creates real records in the demo
// CRM, so it shows up live in /flow, /inbox and /crm.
import { useEffect, useRef, useState } from "preact/hooks";

import { type Catalog, type CoverageView, type Kind, type NetworkStatus, type Product, shop } from "./api.ts";
import { Checkout } from "./checkout.tsx";
import { Configurator, codesOf, prune, type Selection, useQuote } from "./configurator.tsx";
import { Contact } from "./contact.tsx";
import { claim, SERVICE_LABEL, STATE_LABEL } from "./copy.ts";
import { CoverageCheck } from "./coverage.tsx";
import { DeployToast } from "./deploy-toast.tsx";
import { FictionBanner, FictionFooter, Logo } from "./fiction.tsx";
import { chf } from "./format.ts";
import { type PulseInput, startPulse } from "./pulse.ts";
import "./shop.css";
import type { RegionCode } from "./swiss.ts";

const START: Selection = { mobile: "mobile_plus_5g", internet: "fiber_10g", tv: "tv_plus_4k", landline: "", addons: [] };

/** Deep links: /helvetiatel/<chapter> scrolls to the chapter. */
const CHAPTERS: Record<string, string> = {
  mobile: "mobile",
  internet: "internet",
  tv: "tv",
  kombi: "kombi",
  checkout: "kombi",
  abdeckung: "abdeckung",
  status: "status",
  kontakt: "kontakt",
  "ueber-uns": "demo",
  impressum: "demo",
};

const NAV = [
  ["mobile", "Mobile"],
  ["internet", "Internet"],
  ["tv", "TV"],
  ["kombi", "Kombi"],
  ["abdeckung", "Abdeckung"],
  ["status", "Status"],
  ["kontakt", "Kontakt"],
] as const;

/** Simulated availability of the day: every degraded service costs a little, every outage more. */
export function availability(status: NetworkStatus | null): number {
  if (!status) return 99.98;
  let cost = 0;
  for (const r of status.regions) for (const s of r.services) cost += s.state === "outage" ? 0.21 : s.state === "degraded" ? 0.04 : 0;
  return Math.max(97, 99.98 - cost);
}

function useStatus() {
  const [status, setStatus] = useState<NetworkStatus | null>(null);
  useEffect(() => {
    let live = true;
    const load = () => shop.status().then((s) => live && setStatus(s), () => {});
    void load();
    const timer = setInterval(load, 10_000);
    return () => {
      live = false;
      clearInterval(timer);
    };
  }, []);
  return status;
}

function Hero({ status }: { status: NetworkStatus | null }) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const live = useRef<PulseInput>({ regions: {}, load: 0 });
  const target = availability(status);
  const [shown, setShown] = useState(0);

  live.current = {
    regions: Object.fromEntries((status?.regions ?? []).map((r) => [r.code as RegionCode, r.state])),
    load: status?.calls_waiting ?? 0,
  };

  useEffect(() => {
    if (!canvas.current) return;
    return startPulse(canvas.current, () => live.current);
  }, []);

  useEffect(() => {
    const still = typeof matchMedia === "function" && matchMedia("(prefers-reduced-motion: reduce)").matches;
    if (still) return setShown(target);
    let v = shown;
    const timer = setInterval(() => {
      v = Math.min(target, v + Math.max(0.5, (target - v) / 6));
      if (target - v < 0.005) v = target;
      setShown(v);
      if (v === target) clearInterval(timer);
    }, 30);
    return () => clearInterval(timer);
  }, [target]);

  const up = status?.regions.filter((r) => r.state === "operational").length ?? 4;
  return (
    <section class="ht-hero" id="top" aria-labelledby="ht-hero-title">
      <div class="ht-wrap ht-hero-grid">
        <div class="ht-hero-copy">
          <p class="ht-chapter">
            <span>00</span> Start
          </p>
          <h1 id="ht-hero-title" class="ht-display">
            Netz.
            <br />
            Ohne Umweg.
          </h1>
          <p class="ht-lead">
            Mobile, Glasfaser und TV aus einer Hand. Ein fiktiver Schweizer Anbieter, gebaut, um zu zeigen, wie Website, CRM und
            Kontaktcenter zusammenspielen.
          </p>
          <div class="ht-ctas">
            <a class="ht-btn ht-btn-primary" href="#kombi">
              Kombi bauen →
            </a>
            <a class="ht-btn ht-btn-ghost" href="#abdeckung">
              Abdeckung prüfen ↓
            </a>
          </div>
          <dl class="ht-hero-stats">
            <div>
              <dt>Verfügbarkeit heute</dt>
              <dd data-testid="availability">{shown.toFixed(2)}&#8239;%</dd>
            </div>
            <div>
              <dt>Regionen in Betrieb</dt>
              <dd>{up} / 4</dd>
            </div>
            <div>
              <dt>Kontakte in der Warteschlange</dt>
              <dd>{status?.calls_waiting ?? "–"}</dd>
            </div>
          </dl>
        </div>
        <div class="ht-hero-art">
          <canvas ref={canvas} class="ht-pulse" aria-hidden="true" />
          <p class="ht-pulse-caption">Live-Netzpuls (simuliert). Rote Punkte zeigen, wo wir gerade arbeiten.</p>
        </div>
      </div>
    </section>
  );
}

function StatusStrip({ status }: { status: NetworkStatus | null }) {
  return (
    <div class="ht-strip" aria-label="Netzstatus nach Region">
      <div class="ht-wrap ht-strip-row">
        {(status?.regions ?? []).map((r) => (
          <a class="ht-strip-tile" href="#status" key={r.code} data-state={r.state}>
            <span class="ht-strip-code">{r.code}</span>
            <span class="ht-strip-state">
              <span class="ht-state-dot" aria-hidden="true" /> {STATE_LABEL[r.state]}
            </span>
          </a>
        ))}
        {!status && <span class="ht-muted">Netzstatus wird geladen …</span>}
      </div>
    </div>
  );
}

interface ShelfProps {
  id: string;
  number: string;
  title: string;
  lead: string;
  products: Product[];
  chosen: string;
  onTake: (p: Product) => void;
}

function Shelf({ id, number, title, lead, products, chosen, onTake }: ShelfProps) {
  return (
    <section class="ht-section" id={id} aria-labelledby={`${id}-title`}>
      <div class="ht-wrap">
        <p class="ht-chapter">
          <span>{number}</span> {title}
        </p>
        <h2 id={`${id}-title`} class="ht-h1">
          {lead}
        </h2>
        <div class="ht-cards">
          {products.map((p) => (
            <article class="ht-card" key={p.code} data-chosen={chosen === p.code ? "" : undefined}>
              <h3>{p.name}</h3>
              <p class="ht-price">
                <span class="ht-price-cur">CHF</span>
                <span class="ht-price-num">{chf(p.monthly_rappen).replace("CHF ", "")}</span>
                <span class="ht-price-per">/ Mt. inkl. MWST</span>
              </p>
              <p class="ht-card-claim">{claim(p.code, p.description)}</p>
              <p class="ht-fine">
                Mindestlaufzeit {p.min_term_months} Monate · Kündigungsfrist {p.notice_days} Tage
              </p>
              <button type="button" class="ht-btn" onClick={() => onTake(p)}>
                {chosen === p.code ? "Im Warenkorb ✓" : "In Kombi übernehmen"}
              </button>
            </article>
          ))}
        </div>
      </div>
    </section>
  );
}

function NetworkStatusSection({ status }: { status: NetworkStatus | null }) {
  return (
    <section class="ht-section ht-night" id="status" aria-labelledby="status-title">
      <div class="ht-wrap">
        <p class="ht-chapter">
          <span>06</span> Status
        </p>
        <h2 id="status-title" class="ht-h1">
          Was gerade läuft. Ohne Schönfärberei.
        </h2>
        <div class="ht-regions">
          {(status?.regions ?? []).map((r) => (
            <div class="ht-region" key={r.code} data-state={r.state} data-testid={`region-${r.code}`}>
              <p class="ht-region-head">
                <span class="ht-region-code">{r.code}</span> {r.name}
              </p>
              <p class="ht-region-state">
                <span class="ht-state-dot" aria-hidden="true" /> {STATE_LABEL[r.state]}
              </p>
              <ul>
                {r.services.map((s) => (
                  <li key={s.kind} data-state={s.state}>
                    <span>{SERVICE_LABEL[s.kind] ?? s.kind}</span>
                    <span>{STATE_LABEL[s.state]}</span>
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </div>
        {status && status.incidents.length > 0 ? (
          <ul class="ht-incidents" aria-label="Laufende Störungen">
            {status.incidents.map((i) => (
              <li key={i.id} data-state={i.state}>
                <span class="ht-state-dot" aria-hidden="true" /> {i.title} ({i.regions.join(", ")})
              </li>
            ))}
          </ul>
        ) : (
          <p class="ht-muted-night">Keine bekannten Störungen. Der Status folgt live den simulierten Störungen im Kontrollraum.</p>
        )}
      </div>
    </section>
  );
}

export function Page() {
  const [catalog, setCatalog] = useState<Catalog | null>(null);
  const [catalogError, setCatalogError] = useState(false);
  const [selection, setSelection] = useState<Selection>(START);
  const [coverage, setCoverage] = useState<CoverageView | null>(null);
  const [checkout, setCheckout] = useState(false);
  const status = useStatus();
  const codes = codesOf(selection);
  const { quote, error, busy } = useQuote(catalog ? codes : [], coverage?.postal_code ?? "");

  useEffect(() => {
    shop.catalog().then(setCatalog, () => setCatalogError(true));
  }, []);

  useEffect(() => {
    const chapter = CHAPTERS[location.pathname.split("/")[2] ?? ""];
    if (chapter && catalog) document.getElementById(chapter)?.scrollIntoView?.();
    if (location.pathname.endsWith("/checkout") && catalog) setCheckout(true);
  }, [catalog]);

  const of = (kind: Kind) => catalog?.products.filter((p) => p.kind === kind) ?? [];
  const take = (p: Product) => {
    if (!catalog) return;
    setSelection(prune({ ...selection, [p.kind]: selection[p.kind as keyof Selection] === p.code ? "" : p.code }, catalog));
  };

  return (
    <div class="ht">
      <FictionBanner />
      <header class="ht-header">
        <div class="ht-wrap ht-header-row">
          <a href="/helvetiatel" class="ht-home" aria-label="HelvetiaTel, Startseite">
            <Logo />
          </a>
          <nav aria-label="Hauptnavigation" class="ht-nav">
            {NAV.map(([id, label]) => (
              <a key={id} href={`#${id}`}>
                {label}
              </a>
            ))}
          </nav>
          <a class="ht-btn ht-btn-small" href="/portal/login">
            Kundenportal
          </a>
        </div>
      </header>
      <main id="main">
        <Hero status={status} />
        <StatusStrip status={status} />
        {catalogError && (
          <p class="ht-wrap ht-error" role="alert">
            Der Katalog ist gerade nicht erreichbar. Bitte später erneut versuchen.
          </p>
        )}
        <Shelf id="mobile" number="01" title="Mobile" lead="Unbegrenzt in der Schweiz. Ehrlich gerechnet." products={of("mobile")}
          chosen={selection.mobile} onTake={take} />
        <Shelf id="internet" number="02" title="Internet" lead="Glasfaser bis 10 Gbit/s. Oder 5G, wo kein Kabel liegt."
          products={of("internet")} chosen={selection.internet} onTake={take} />
        <Shelf id="tv" number="03" title="TV" lead="Fernsehen, wann Sie wollen." products={of("tv")} chosen={selection.tv} onTake={take} />

        <section class="ht-section ht-paper-2" id="kombi" aria-labelledby="kombi-title">
          <div class="ht-wrap">
            <p class="ht-chapter">
              <span>04</span> Kombi
            </p>
            <h2 id="kombi-title" class="ht-h1">
              Bauen Sie Ihre Kombi. Der Preis kommt vom selben System wie im CRM.
            </h2>
            {catalog ? (
              <Configurator
                catalog={catalog}
                selection={selection}
                onChange={setSelection}
                coverage={coverage}
                quote={quote}
                error={error}
                busy={busy}
                onCheckout={() => setCheckout(true)}
              />
            ) : (
              <p class="ht-muted">Katalog wird geladen …</p>
            )}
          </div>
        </section>

        <section class="ht-section" id="abdeckung" aria-labelledby="abdeckung-title">
          <div class="ht-wrap">
            <p class="ht-chapter">
              <span>05</span> Abdeckung
            </p>
            <h2 id="abdeckung-title" class="ht-h1">
              Was bei Ihnen ankommt.
            </h2>
            <CoverageCheck status={status} result={coverage} onResult={setCoverage} />
          </div>
        </section>

        <NetworkStatusSection status={status} />

        <section class="ht-section" id="kontakt" aria-labelledby="kontakt-title">
          <div class="ht-wrap">
            <p class="ht-chapter">
              <span>07</span> Kontakt
            </p>
            <h2 id="kontakt-title" class="ht-h1">
              Schreiben Sie uns. Die KI sortiert, ein Mensch antwortet.
            </h2>
            <Contact />
          </div>
        </section>

        <section class="ht-section ht-paper-2" id="demo" aria-labelledby="demo-title">
          <div class="ht-wrap ht-about">
            <p class="ht-chapter">
              <span>–</span> Über diese Demo
            </p>
            <h2 id="demo-title" class="ht-h1">
              HelvetiaTel AG gibt es nicht.
            </h2>
            <p>
              Diese Website gehört zu einem Portfolio-Projekt. Sie zeigt eine fiktive Telekom-Firma von aussen. Jede Bestellung ist eine
              Simulation: Sie legt im Demo-CRM einen Kunden, Verträge, eine QR-Rechnung und ein Inbox-Ticket an, es entsteht aber kein Vertrag
              und es wird nichts bezahlt.
            </p>
            <p>
              Die QR-Rechnungen tragen eine IBAN mit der Prüfziffer 00 und das Wasserzeichen «NICHT EINZAHLEN»: Keine Banking-App nimmt sie an.
              Namen, Adressen und E-Mail-Adressen sind synthetisch. Die Demo setzt sich jede Nacht zurück.
            </p>
            <p>
              Impressum: Demo-Projekt von Dennis Diepolder. Keine Verbindung zu einem realen Anbieter, keine echten Marken.
            </p>
          </div>
        </section>
      </main>
      <FictionFooter />
      <DeployToast />
      {checkout && catalog && quote && (
        <Checkout codes={codes} quote={quote} coverage={coverage} catalogVersion={catalog.catalog_version} onClose={() => setCheckout(false)} />
      )}
    </div>
  );
}
