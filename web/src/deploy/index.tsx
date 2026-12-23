// /deploy: the public live rollout board. One pipeline from the commit to
// the live cluster (Commit → CI → Cosign Sign → GHCR → Argo CD → Rollout →
// Live), the readiness of the five services, a running timer and the last
// ten rollouts. Read-only and public: it shows nothing but the allowlisted
// fields of deploy.go. No inline styles (CSP style-src 'self'): every state
// is a class or a data attribute.
import { useEffect, useRef, useState } from "preact/hooks";

import { clock, type DeployRun, type DeployStatus, isActive, type Phase, SERVICES, type ServiceState, watchDeploy } from "./api.ts";
import "./deploy.css";

export interface Stage {
  key: string;
  label: string;
  detail: string;
}

export const STAGES: Stage[] = [
  { key: "commit", label: "Commit", detail: "A change is merged into main; the release workflow starts." },
  { key: "ci", label: "CI", detail: "Every service image is built with an SBOM and build provenance." },
  { key: "sign", label: "Cosign Sign", detail: "Each image is signed keylessly by digest and the signature is verified." },
  { key: "ghcr", label: "GHCR", detail: "Only signed, verified images are published to the GitHub Container Registry." },
  { key: "argo", label: "Argo CD", detail: "The pinned digests are merged and Argo CD syncs the cluster to them." },
  { key: "rollout", label: "Rollout", detail: "Kubernetes replaces the pods one by one; traffic only moves to ready ones." },
  { key: "live", label: "Live", detail: "Every service runs the new images." },
];

/** Index of the stage a phase is working on; live means all are done. */
const AT: Partial<Record<Phase, number>> = { building: 1, signing: 2, syncing: 4, rolling_out: 5, live: STAGES.length };

export type StageState = "waiting" | "done" | "active" | "failed";

/**
 * The state of each stage. A failure is shown on the stage that was running
 * (lastActive), else on Rollout when a service failed, else on CI.
 */
export function stageStates(run: Pick<DeployRun, "phase" | "services">, lastActive: Phase | null = null): StageState[] {
  const { phase } = run;
  if (phase === "idle") return STAGES.map(() => "waiting");
  let at = AT[phase] ?? 0;
  if (phase === "failed") {
    at = (lastActive && AT[lastActive]) || (Object.values(run.services).includes("failed") ? 5 : 1);
  }
  return STAGES.map((_, i) => {
    if (i < at) return "done";
    if (i === at) return phase === "failed" ? "failed" : "active";
    return "waiting";
  });
}

export const PHASE_LABEL: Record<Phase, string> = {
  idle: "Idle",
  building: "Building",
  signing: "Signing",
  syncing: "Syncing",
  rolling_out: "Rolling out",
  live: "Live",
  failed: "Failed",
};

const SERVICE_GLYPH: Record<ServiceState, string> = { pending: "○", updating: "◐", ready: "●", failed: "■" };
const STAGE_GLYPH: Record<StageState, string> = { waiting: "waiting", done: "done", active: "in progress", failed: "failed" };

/** Elapsed seconds, from the server's duration plus the time since it arrived (immune to clock skew). */
export function useElapsed(status: DeployStatus | null, received: number): number {
  const [now, setNow] = useState(() => performance.now());
  const active = status ? isActive(status.phase) : false;
  useEffect(() => {
    if (!active) return;
    setNow(performance.now());
    const t = setInterval(() => setNow(performance.now()), 1000);
    return () => clearInterval(t);
  }, [active, received]);
  if (!status) return 0;
  return active ? status.duration_s + Math.max(0, (now - received) / 1000) : status.duration_s;
}

function when(iso: string): string {
  if (!iso) return "–";
  const d = new Date(iso);
  return Number.isNaN(d.getTime())
    ? "–"
    : d.toLocaleString("de-CH", { day: "2-digit", month: "2-digit", hour: "2-digit", minute: "2-digit" });
}

function StageIcon({ state }: { state: StageState }) {
  return (
    <svg class="dp-icon" viewBox="0 0 40 40" aria-hidden="true" focusable="false">
      <circle class="dp-icon-track" cx="20" cy="20" r="17" />
      <circle class="dp-icon-ring" cx="20" cy="20" r="17" pathLength="100" />
      {state === "done" && <path class="dp-icon-mark" d="M13 20.5l5 5 9-11" pathLength="1" />}
      {state === "failed" && <path class="dp-icon-mark" d="M14 14l12 12M26 14L14 26" pathLength="1" />}
      {state === "active" && <circle class="dp-icon-dot" cx="20" cy="20" r="4" />}
    </svg>
  );
}

/** The pipeline. Arrow keys, Home and End move between the stages; the focused stage explains itself. */
export function Pipeline({ states }: { states: StageState[] }) {
  const refs = useRef<(HTMLButtonElement | null)[]>([]);
  const working = states.findIndex((s) => s === "active" || s === "failed");
  const current = working >= 0 ? working : states.every((s) => s === "done") ? STAGES.length - 1 : 0;
  const [focus, setFocus] = useState<number | null>(null);
  const shown = focus ?? current;

  const move = (e: KeyboardEvent, i: number) => {
    const last = STAGES.length - 1;
    const to =
      e.key === "ArrowRight" || e.key === "ArrowDown"
        ? Math.min(last, i + 1)
        : e.key === "ArrowLeft" || e.key === "ArrowUp"
          ? Math.max(0, i - 1)
          : e.key === "Home"
            ? 0
            : e.key === "End"
              ? last
              : null;
    if (to === null) return;
    e.preventDefault();
    setFocus(to);
    refs.current[to]?.focus();
  };

  return (
    <section class="dp-panel dp-pipeline-panel" aria-labelledby="dp-pipeline-title">
      <h2 id="dp-pipeline-title" class="dp-h2">
        Pipeline
      </h2>
      <ol class="dp-pipeline" aria-describedby="dp-stage-detail">
        {STAGES.map((stage, i) => (
          <li key={stage.key} class="dp-stage" data-state={states[i]} data-next={states[i + 1] ?? "end"}>
            <button
              type="button"
              class="dp-stage-btn"
              ref={(el) => {
                refs.current[i] = el;
              }}
              tabIndex={i === shown ? 0 : -1}
              aria-current={states[i] === "active" ? "step" : undefined}
              aria-label={`${stage.label}: ${STAGE_GLYPH[states[i] ?? "waiting"]}`}
              onKeyDown={(e) => move(e, i)}
              onFocus={() => setFocus(i)}
              onClick={() => setFocus(i)}
            >
              <StageIcon state={states[i] ?? "waiting"} />
              <span class="dp-stage-label">{stage.label}</span>
              <span class="dp-stage-state">{STAGE_GLYPH[states[i] ?? "waiting"]}</span>
            </button>
            {i < STAGES.length - 1 && <span class="dp-link" aria-hidden="true" />}
          </li>
        ))}
      </ol>
      <p id="dp-stage-detail" class="dp-detail">
        <strong>{STAGES[shown]?.label}</strong> — {STAGES[shown]?.detail}
      </p>
    </section>
  );
}

export function ServicePills({ services }: { services: DeployRun["services"] }) {
  return (
    <section class="dp-panel" aria-labelledby="dp-services-title">
      <h2 id="dp-services-title" class="dp-h2">
        Services
      </h2>
      <ul class="dp-pills">
        {SERVICES.map((name) => {
          const state = services[name] ?? "pending";
          return (
            <li key={name} class="dp-pill" data-state={state}>
              <span class="dp-pill-glyph" aria-hidden="true">
                {SERVICE_GLYPH[state]}
              </span>
              <span class="dp-pill-name">{name}</span>
              <span class="dp-pill-state">{state}</span>
            </li>
          );
        })}
      </ul>
    </section>
  );
}

export function History({ runs }: { runs: DeployRun[] }) {
  return (
    <section class="dp-panel" aria-labelledby="dp-history-title">
      <h2 id="dp-history-title" class="dp-h2">
        Last {runs.length || 10} rollouts
      </h2>
      {runs.length === 0 ? (
        <p class="dp-muted">No rollout recorded since the last restart.</p>
      ) : (
        <div class="dp-table-wrap" tabIndex={0} role="region" aria-label="Rollout history">
          <table class="dp-table">
            <thead>
              <tr>
                <th scope="col">Result</th>
                <th scope="col">Commit</th>
                <th scope="col">Title</th>
                <th scope="col" class="dp-num">
                  Duration
                </th>
                <th scope="col" class="dp-num">
                  Finished
                </th>
              </tr>
            </thead>
            <tbody>
              {runs.map((r, i) => (
                <tr key={`${r.short_sha}-${r.updated_at}-${i}`} data-phase={r.phase}>
                  <td>
                    <span class="dp-result" data-phase={r.phase}>
                      <span aria-hidden="true">{r.phase === "live" ? "✓" : "✕"}</span> {PHASE_LABEL[r.phase]}
                    </span>
                  </td>
                  <td class="dp-mono">{r.short_sha || "–"}</td>
                  <td class="dp-title-cell">{r.title || "–"}</td>
                  <td class="dp-num">{clock(r.duration_s)}</td>
                  <td class="dp-num">{when(r.updated_at)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

function announce(s: DeployStatus): string {
  const sha = s.short_sha ? ` ${s.short_sha}` : "";
  switch (s.phase) {
    case "idle":
      return "No rollout in progress.";
    case "live":
      return `Rollout${sha} is live.`;
    case "failed":
      return `Rollout${sha} failed.`;
    default:
      return `Rollout${sha}: ${PHASE_LABEL[s.phase]}.`;
  }
}

export function Page() {
  const [status, setStatus] = useState<DeployStatus | null>(null);
  const [link, setLink] = useState<boolean | null>(null);
  const [received, setReceived] = useState(0);
  const last = useRef<Phase | null>(null);
  const [lastActive, setLastActive] = useState<Phase | null>(null);

  useEffect(
    () =>
      watchDeploy(
        (s) => {
          if (isActive(s.phase)) last.current = s.phase;
          else if (s.phase === "idle") last.current = null;
          setLastActive(last.current);
          setStatus(s);
          setReceived(performance.now());
        },
        setLink,
      ),
    [],
  );

  const elapsed = useElapsed(status, received);
  const phase = status?.phase ?? "idle";
  const states = stageStates(status ?? { phase: "idle", services: {} }, lastActive);

  return (
    <div class="dp-shell" data-phase={phase}>
      <header class="dp-head">
        <div class="dp-brand">
          <span class="dp-mark" aria-hidden="true" />
          <div>
            <p class="dp-eyebrow">Hotline Platform</p>
            <h1 class="dp-h1">Live rollout</h1>
          </div>
        </div>
        <p class="dp-link-state" data-up={link === null ? "wait" : String(link)}>
          <span aria-hidden="true">{link === false ? "▲" : "●"}</span>{" "}
          {link === null ? "Connecting …" : link ? "Live stream" : "Reconnecting …"}
        </p>
      </header>

      <main class="dp-main">
        <section class="dp-panel dp-hero" aria-labelledby="dp-now-title">
          <div class="dp-hero-main">
            <h2 id="dp-now-title" class="dp-h2">
              Now
            </h2>
            <p class="dp-phase" data-phase={phase}>
              <span class="dp-phase-dot" aria-hidden="true" />
              {status ? PHASE_LABEL[phase] : "Loading …"}
            </p>
            <p class="dp-commit">
              {status?.short_sha ? <span class="dp-mono dp-sha">{status.short_sha}</span> : null}
              <span class="dp-commit-title">{status?.title || (phase === "idle" ? "Waiting for the next merge into main." : "")}</span>
            </p>
          </div>
          <div class="dp-timer">
            <span class="dp-eyebrow">{isActive(phase) ? "Elapsed" : "Duration"}</span>
            <span class="dp-timer-value" role="timer" aria-label="Elapsed time">
              {clock(elapsed)}
            </span>
          </div>
          <p class="dp-sr" aria-live="polite" aria-atomic="true" data-testid="dp-announce">
            {status ? announce(status) : ""}
          </p>
        </section>

        <Pipeline states={states} />
        <ServicePills services={status?.services ?? {}} />
        <History runs={status?.history ?? []} />
      </main>

      <footer class="dp-foot">
        <p class="dp-muted">
          Public and read-only. Only the phase, the short commit, its title and service readiness are shown — no logs, hosts or
          configuration. Images are signed with cosign and deployed by Argo CD.
        </p>
      </footer>
    </div>
  );
}
