// The fiction notice is not negotiable: every storefront and customer page
// carries the banner (not dismissible) and the footer stamp. HelvetiaTel AG
// does not exist; nothing here is a contract or a payment.

export const FICTION = "Fiktive Demo-Firma — HelvetiaTel AG · Keine echten Verträge, keine Zahlungen, alle Daten synthetisch";

export function FictionBanner() {
  return (
    <div class="ht-fiction" role="note" aria-label="Hinweis: fiktive Demo" data-testid="fiction-banner">
      <span class="ht-fiction-mark" aria-hidden="true">
        ◆
      </span>
      <span>{FICTION}</span>
      <a href="/helvetiatel#demo">Mehr erfahren →</a>
    </div>
  );
}

/** The signet: a cross that turns into a wave. Self-drawn, no real brand. */
export function Logo({ label = true }: { label?: boolean }) {
  return (
    <span class="ht-logo">
      <svg viewBox="0 0 32 32" width="28" height="28" aria-hidden="true" focusable="false">
        <rect x="1" y="1" width="30" height="30" rx="2" class="ht-logo-ground" />
        <path d="M13 7h6v6h6v6h-6v6h-6v-6H7v-6h6z" class="ht-logo-cross" />
        <path d="M5 24c4-3 7 3 11 0s7-3 11 0" class="ht-logo-wave" />
      </svg>
      {label && (
        <span class="ht-logo-word">
          HelvetiaTel<span class="ht-logo-demo">Demo</span>
        </span>
      )}
    </span>
  );
}

export function FictionFooter() {
  return (
    <footer class="ht-footer" data-testid="fiction-footer">
      <div class="ht-wrap ht-footer-grid">
        <div>
          <Logo />
          <p class="ht-footer-note">
            Ein Portfolio-Projekt von Dennis Diepolder. HelvetiaTel AG existiert nicht. Diese Demo setzt sich jede Nacht zurück.
          </p>
        </div>
        <p class="ht-stamp" aria-label="Demo, fiktiv, synthetisch">
          DEMO · FIKTIV · SYNTHETISCH
        </p>
        <nav aria-label="Rechtliches" class="ht-footer-links">
          <a href="/helvetiatel#demo">Über diese Demo</a>
          <a href="/portal/login">Kundenportal</a>
          <a href="https://github.com/dyprodg/hotline-platform">Wie diese Demo gebaut ist</a>
        </nav>
      </div>
      <p class="ht-wrap ht-footer-fine">{FICTION}. Keine echten Marken, keine echten Personen.</p>
    </footer>
  );
}
