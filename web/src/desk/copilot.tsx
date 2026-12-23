// Agent copilot of /workspace: a sentiment thermometer, the next-best action
// with its reasons and a line to say in the caller's language, and two
// one-click wrap-up suggestions. Rule-based on the server (DE/FR/IT lexicon),
// deterministic, 0 CHF: no model is called.
import { useEffect, useState } from "preact/hooks";

import type { DialogTurn } from "../api/arena.ts";
import { type CopilotAdvice, flexApi } from "../api/flex.ts";
import "./copilot.css";

const TH = 120;

/** Height of the thermometer fill for a sentiment in -1..1. */
export const fillHeight = (s: number) => Math.round(((Math.max(-1, Math.min(1, s)) + 1) / 2) * TH);

export function Copilot({ turns, onPick, picked }: { turns: DialogTurn[]; onPick: (code: string) => void; picked?: string }) {
  const [advice, setAdvice] = useState<CopilotAdvice | null>(null);
  const [failed, setFailed] = useState(false);
  const key = turns.length;
  useEffect(() => {
    if (key === 0) return;
    const abort = new AbortController();
    const transcript = turns.slice(-30).map((t) => ({ speaker: t.speaker, text: t.text.slice(0, 600) }));
    flexApi.copilot(transcript, { signal: abort.signal }).then(
      (a) => {
        setAdvice(a);
        setFailed(false);
      },
      () => !abort.signal.aborted && setFailed(true),
    );
    return () => abort.abort();
  }, [key]);

  if (!advice) {
    return (
      <section class="cop" aria-label="Agent copilot" data-testid="copilot">
        <h3>Copilot</h3>
        <p class="cop-muted">{failed ? "Copilot unavailable." : "Listening…"}</p>
      </section>
    );
  }
  const h = fillHeight(advice.sentiment);
  const nba = advice.next_best_action;
  return (
    <section class="cop" aria-label="Agent copilot" data-testid="copilot">
      <header class="cop-head">
        <h3>Copilot</h3>
        <span class="cop-muted">rule-based · deterministic · CHF {advice.cost_chf.toFixed(2)}</span>
      </header>
      <div class="cop-body">
        <figure
          class="cop-thermo"
          aria-label={`Caller sentiment ${advice.sentiment.toFixed(2)}, ${advice.sentiment_label}`}
          data-testid="cop-thermo"
        >
          <svg viewBox={`0 0 24 ${TH}`} width="24" height={TH} aria-hidden="true" focusable="false">
            <rect class="cop-track" x={6} y={0} width={12} height={TH} rx={6} />
            <rect class={`cop-fill cop-${advice.sentiment_label}`} x={6} y={TH - h} width={12} height={h} rx={6} />
            <line class="cop-zero" x1={2} x2={22} y1={TH / 2} y2={TH / 2} />
          </svg>
          <figcaption>
            <strong>{advice.sentiment.toFixed(2)}</strong>
            <span class="cop-muted">{advice.sentiment_label}</span>
          </figcaption>
        </figure>
        <div class="cop-nba" data-testid="cop-nba">
          <span class="cop-kicker">Next best action · {Math.round(nba.confidence * 100)} %</span>
          <strong>{nba.title}</strong>
          <ul class="cop-why">
            {nba.why.map((w) => (
              <li key={w}>{w}</li>
            ))}
          </ul>
          {nba.script && (
            <blockquote class="cop-script" lang={advice.language}>
              {nba.script}
            </blockquote>
          )}
          <span class="cop-muted">{nba.policy_refs.join(" · ")}</span>
        </div>
      </div>
      <div class="cop-wrap" role="group" aria-label="Suggested wrap-up codes">
        {advice.wrapups.map((w) => (
          <button
            key={w.code}
            type="button"
            class={picked === w.code ? "button button-small cop-pick cop-picked" : "button button-small cop-pick"}
            aria-pressed={picked === w.code}
            title={w.why}
            onClick={() => onPick(w.code)}
          >
            {w.label} <span class="cop-muted">{Math.round(w.confidence * 100)} %</span>
          </button>
        ))}
      </div>
    </section>
  );
}
