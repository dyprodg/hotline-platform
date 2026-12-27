// The dead-air watchdog of the practice desk: counts how long the agent has
// said nothing, asks the engine for the caller's reaction when it is due, and
// shows the learner that the caller is waiting. How much silence a caller
// bears is decided by internal/edu/silence.go; it comes with the session.
import { useEffect, useRef, useState } from "preact/hooks";

import { recall, remember } from "./api.ts";

const TICK_MS = 500;
/** Seconds until a report the engine found too early, or never got, is repeated. */
const RETRY_S = 5;
/** Share of the wait from which the indicator warns. */
const WARN_AT = 0.6;

export interface Silence {
  /** Seconds shown. */
  shown: number;
  /** Whole seconds right now, also between two renders. */
  seconds: () => number;
  /** The agent was heard. */
  reset: () => void;
}

/** Counts while `counting`; at `limit` seconds and after it calls onLimit. */
export function useSilence(options: { counting: boolean; limit: number | undefined; onLimit: () => void }): Silence {
  const latest = useRef(options);
  latest.current = options;
  const quiet = useRef(0);
  const asked = useRef(-RETRY_S);
  const [shown, setShown] = useState(0);
  useEffect(() => {
    if (!options.counting) return;
    let last = performance.now();
    const count = () => {
      const now = performance.now();
      quiet.current += (now - last) / 1000;
      last = now;
      setShown(Math.floor(quiet.current));
    };
    const timer = setInterval(() => {
      count();
      const { limit, onLimit } = latest.current;
      if (!limit || quiet.current < limit || quiet.current - asked.current < RETRY_S) return;
      asked.current = quiet.current;
      onLimit();
    }, TICK_MS);
    return () => {
      clearInterval(timer);
      count();
    };
  }, [options.counting]);
  return {
    shown,
    seconds: () => Math.floor(quiet.current),
    reset: () => {
      quiet.current = 0;
      asked.current = -RETRY_S;
      setShown(0);
    },
  };
}

const KEY = "edu.impatience";

/** On unless it was switched off in this browser. */
export function useImpatience(): [boolean, (on: boolean) => void] {
  const [on, setOn] = useState(() => recall(KEY) !== "off");
  return [
    on,
    (next) => {
      setOn(next);
      remember(KEY, next ? "" : "off");
    },
  ];
}

export function ImpatienceOption({ on, onChange }: { on: boolean; onChange: (on: boolean) => void }) {
  return (
    <label class="edu-option">
      <input type="checkbox" checked={on} onChange={(e) => onChange(e.currentTarget.checked)} />
      <span>
        Caller impatience (dead-air)
        <span class="edu-note"> The caller asks, complains and in the end hangs up when you say nothing. Never during Pause & Learn.</span>
      </span>
    </label>
  );
}

/** Not a live region: the caller's own line in the transcript is announced. */
export function SilenceMeter(props: { seconds: number; limit: number | undefined; counting: boolean; nudged: boolean }) {
  const { seconds, limit } = props;
  const level: "ok" | "warn" | "breach" = props.nudged ? "breach" : limit && seconds >= limit * WARN_AT ? "warn" : "ok";
  const [sign, label] = { ok: ["○", "Dead air"], warn: ["◔", "Caller is waiting"], breach: ["▲", "Losing patience"] }[level] as [string, string];
  return (
    <span class="edu-silence" data-testid="edu-silence" data-level={level} data-counting={props.counting}>
      <i aria-hidden="true">{sign}</i> {label} · {seconds} s
    </span>
  );
}
