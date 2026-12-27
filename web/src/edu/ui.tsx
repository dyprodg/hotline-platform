// Small parts shared by the edu pages. No style attribute anywhere: a bar
// takes its width from one of 21 classes-by-attribute in edu.css.
import type { ComponentChildren } from "preact";

import type { Delta, Difficulty, Lang, Pack, Progress, Temper } from "./api.ts";
import { tx } from "./api.ts";

export const LEVEL_LABEL: Record<Difficulty, string> = {
  beginner: "Beginner",
  intermediate: "Intermediate",
  advanced: "Advanced",
  boss: "Boss call",
};

export const TEMPER_LABEL: Record<Temper, string> = {
  calm: "Calm",
  impatient: "Impatient",
  angry: "Angry",
  stressed: "Stressed",
  vip_demanding: "VIP, demanding",
};

/** What every page gets from index.tsx. */
export interface Ctx {
  pack: Pack;
  lang: Lang;
  learner: string;
  progress: Progress | null;
  /** Whether the account may change packs; crm-service decides again. */
  author: boolean;
  /** Whether the account may see the team on the board; null until known. */
  lead: boolean | null;
  refresh: () => Promise<void>;
  /** Shows a pack that was just saved. */
  saved: (pack: Pack) => void;
  removed: () => void;
}

/** Rounds a percentage to the 5 % steps of edu.css. */
export const barStep = (percent: number): number =>
  Number.isFinite(percent) ? Math.max(0, Math.min(100, Math.round(percent / 5) * 5)) : 0;

export function Bar({ value, label, tone }: { value: number; label: string; tone?: "ok" | "warn" | "breach" }) {
  return (
    <span class="edu-bar" role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={value} data-tone={tone}>
      <i data-w={barStep(value)} />
    </span>
  );
}

export function Panel(props: { title: string; id: string; aside?: ComponentChildren; cls?: string; children: ComponentChildren }) {
  return (
    <section class={props.cls ? `edu-panel ${props.cls}` : "edu-panel"} aria-labelledby={props.id}>
      <header class="edu-panel-head">
        <h2 id={props.id}>{props.title}</h2>
        {props.aside}
      </header>
      {props.children}
    </section>
  );
}

export function Chip({ tone, children }: { tone?: string | undefined; children: ComponentChildren }) {
  return (
    <span class="edu-chip" data-tone={tone}>
      {children}
    </span>
  );
}

export function Failure({ error }: { error: string }) {
  return error ? (
    <p class="edu-error" role="alert">
      ■ {error}
    </p>
  ) : null;
}

/** Stands where learning material was while a quiz runs in another tab. */
export function QuizLocked({ page = false }: { page?: boolean }) {
  const Heading = page ? "h1" : "h2"; // in place of a whole page it is the page's heading
  return (
    <section class="edu-panel edu-locked" role="alert" data-testid="edu-locked">
      <Heading>◆ Closed for fair play</Heading>
      <p>A quiz is running in another tab or window. Learning material opens again by itself as soon as the quiz has ended.</p>
    </section>
  );
}

export const messageOf = (err: unknown): string => (err instanceof Error ? err.message : "Something went wrong.");

/** What a passed quiz or call has changed. */
export function Rewards({ delta, pack, lang }: { delta: Delta; pack: Pack; lang: Lang }) {
  const quest = (id: string) => tx(pack.quests.find((q) => q.id === id)?.title, lang) || id;
  const scenario = (id: string) => tx(pack.scenarios.find((s) => s.id === id)?.title, lang) || id;
  return (
    <ul class="edu-rewards">
      <li>
        <strong>+{delta.xp_awarded} XP</strong>
      </li>
      {delta.completed_steps.length > 0 && <li>✓ Quest steps completed: {delta.completed_steps.length}</li>}
      {delta.completed_quests.map((id) => (
        <li key={id}>
          ★ Quest mastered: <span lang={lang}>{quest(id)}</span>
        </li>
      ))}
      {delta.unlocked_boss_scenarios.map((id) => (
        <li key={id}>
          ◆ Boss call unlocked: <span lang={lang}>{scenario(id)}</span>
        </li>
      ))}
    </ul>
  );
}

/** Mean mastery of the quests of a pack. */
export function meanMastery(pack: Pack, progress: Progress | null): number {
  if (!progress || pack.quests.length === 0) return 0;
  return Math.round(pack.quests.reduce((sum, q) => sum + (progress.mastery[q.id] ?? 0), 0) / pack.quests.length);
}
