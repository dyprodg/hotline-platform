// The coverage check: a postcode against crm-service's own model
// (telco.CheckCoverage), with a self-drawn map of the four service regions.
import { useState } from "preact/hooks";

import { ApiError, type CoverageView, type NetworkStatus, shop } from "./api.ts";
import { STATE_LABEL } from "./copy.ts";
import { OUTLINE_PATH, REGIONS, VIEW_H, VIEW_W } from "./swiss.ts";

export function SwissMap({ hit, status }: { hit?: string | undefined; status: NetworkStatus | null }) {
  return (
    <svg class="ht-map" viewBox={`0 0 ${VIEW_W} ${VIEW_H}`} role="img" aria-label={hit ? `Karte der Schweiz, Region ${hit} markiert` : "Karte der Schweiz"}>
      <path d={OUTLINE_PATH} class="ht-map-land" />
      {REGIONS.map((r) => {
        const state = status?.regions.find((x) => x.code === r.code)?.state ?? "operational";
        return (
          <g key={r.code} class="ht-map-hub" data-state={state} data-hit={hit === r.code ? "" : undefined}>
            {hit === r.code && <circle cx={r.x} cy={r.y} r="46" class="ht-map-ring" />}
            <circle cx={r.x} cy={r.y} r={hit === r.code ? 12 : 8} />
            <text x={r.x + 16} y={r.y - 12}>
              {r.code}
            </text>
          </g>
        );
      })}
    </svg>
  );
}

interface Props {
  status: NetworkStatus | null;
  onResult: (cov: CoverageView | null) => void;
  result: CoverageView | null;
}

export function CoverageCheck({ status, onResult, result }: Props) {
  const [plz, setPlz] = useState(result?.postal_code ?? "");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const check = async (e: Event) => {
    e.preventDefault();
    setError("");
    if (!/^\d{4}$/.test(plz)) return setError("Bitte eine vierstellige Schweizer PLZ eingeben.");
    setBusy(true);
    try {
      onResult(await shop.coverage(plz));
    } catch (err) {
      onResult(null);
      setError(err instanceof ApiError ? err.message : "Die Abdeckung konnte nicht geprüft werden.");
    } finally {
      setBusy(false);
    }
  };
  const region = result ? status?.regions.find((r) => r.code === result.region) : undefined;
  return (
    <div class="ht-coverage">
      <form class="ht-plz" onSubmit={check}>
        <label>
          <span class="ht-label">Postleitzahl</span>
          <input value={plz} onInput={(e) => setPlz(e.currentTarget.value)} inputMode="numeric" maxLength={4} placeholder="8004" />
        </label>
        <button type="submit" class="ht-btn ht-btn-primary" disabled={busy}>
          Abdeckung prüfen
        </button>
      </form>
      {error && (
        <p class="ht-error" role="alert">
          {error}
        </p>
      )}
      {result && (
        <div class="ht-cov-result" aria-live="polite" data-testid="coverage-result">
          <p class="ht-cov-city">
            {result.postal_code} {result.city}
          </p>
          <ul class="ht-cov-tiers">
            <li data-ok={result.fiber_10g ? "" : undefined}>Glasfaser 10 Gbit/s</li>
            <li data-ok={result.fiber_1g ? "" : undefined}>Glasfaser 1 Gbit/s</li>
            <li data-ok={result.home_5g ? "" : undefined}>5G Home</li>
          </ul>
          <p class="ht-muted">{germanNote(result)}</p>
          {region && region.state !== "operational" && (
            <p class="ht-hint">
              Region {region.name}: {STATE_LABEL[region.state]}. Siehe Netzstatus.
            </p>
          )}
        </div>
      )}
      <SwissMap hit={result?.region} status={status} />
    </div>
  );
}

function germanNote(c: CoverageView): string {
  if (c.fiber_10g) return "Glasfaser bis ins Haus mit bis zu 10 Gbit/s ist an dieser Adresse verfügbar.";
  if (c.fiber_1g) return "Glasfaser mit 1 Gbit/s ist verfügbar, der Ausbau auf 10 Gbit/s ist geplant.";
  return "Noch keine Glasfaser in diesem Alpengebiet. 5G Home liefert bis 1 Gbit/s über das Mobilnetz.";
}
