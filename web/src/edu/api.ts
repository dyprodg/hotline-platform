// Typed client of the edu suite (crm-service, mod_edu.go). The types mirror
// internal/edu/types.go and engine.go; change both together.
import { toLogin, withViewAs } from "../session.ts";
import type { VoiceGrant } from "./voice.ts";

export const LANGS = ["de", "fr", "it", "en"] as const;
export type Lang = (typeof LANGS)[number];
export const TEMPERS = ["calm", "impatient", "angry", "stressed", "vip_demanding"] as const;
export type Temper = (typeof TEMPERS)[number];
/** The levels a call can be set to; "boss" is fixed. */
export const LEVELS = ["beginner", "intermediate", "advanced"] as const;
export type Difficulty = (typeof LEVELS)[number] | "boss";

export type Text = Partial<Record<Lang, string>>;

export interface PackInfo {
  id: string;
  version: string;
  client: string;
  industry: string;
  title: Text;
  languages: Lang[];
  products: number;
  scenarios: number;
  wbts: number;
  quests: number;
}

export interface Product {
  id: string;
  name: string;
  category: string;
  description: Text;
  [field: string]: unknown;
}

export interface Action {
  code: string;
  label: Text;
  requires_actions?: string[];
}

export interface Persona {
  id: string;
  name: string;
  language: Lang;
  temper: Temper;
  segment: string;
  account_ref: string;
  background: Text;
  goal: Text;
}

export interface Module {
  id: string;
  title: Text;
  summary: Text;
  estimated_minutes: number;
  xp_reward: number;
  pass_percent: number;
  hint_card: Text;
  cards: { id: string; title: Text; body: Text }[];
  quiz: { id: string; question: Text; options: Text[]; correct_index: number; explanation: Text }[];
}

export interface Scenario {
  id: string;
  title: Text;
  briefing: Text;
  category: string;
  difficulty: Difficulty;
  persona_id: string;
  product_ids: string[];
  wbt_ids: string[];
  target_seconds: number;
  xp_reward: number;
  opening: Text;
  turns: {
    id: string;
    expected_action?: string;
    keywords?: Partial<Record<Lang, string[]>>;
    caller_on_success: Text;
    caller_on_miss: Text;
  }[];
}

export interface QuestStep {
  id: string;
  kind: "wbt" | "scenario" | "boss_call";
  wbt_id?: string;
  scenario_id?: string;
  min_score?: number;
  mastery_weight: number;
}

export interface Quest {
  id: string;
  title: Text;
  description: Text;
  product_ids: string[];
  xp_reward: number;
  steps: QuestStep[];
  boss_unlock: { required_step_ids: string[]; min_mastery: number };
}

export interface Pack {
  schema_version: string;
  id: string;
  version: string;
  client: string;
  industry: string;
  currency: string;
  languages: Lang[];
  default_language: Lang;
  title: Text;
  description: Text;
  products: Product[];
  policies: { id: string; title: Text }[];
  actions: Action[];
  temper_profiles: { temper: Temper; label: Text; opening_line: Text; irritation_line: Text }[];
  personas: Persona[];
  qa_rubrics: { id: string; title: Text }[];
  wbt_modules: Module[];
  scenarios: Scenario[];
  quests: Quest[];
}

export interface Issue {
  severity: "error" | "warning";
  code: string;
  path: string;
  message: string;
}

export interface Saved {
  pack: Pack;
  issues: Issue[];
}

export type ActionResult = "accepted" | "out_of_order" | "forbidden";

export interface ActionRecord {
  code: string;
  turn_id: string;
  result: ActionResult;
}

export interface Scorecard {
  rubric_id: string;
  score: number;
  pass_score: number;
  passed: boolean;
  criteria: { id: string; label: string; metric: string; weight: number; score: number }[];
  violations: ActionRecord[];
  coaching: string[];
}

export interface PracticeSession {
  id: string;
  learner_id: string;
  pack_id: string;
  scenario_id: string;
  state: "active" | "paused_learning" | "finished";
  language: Lang;
  temper: Temper;
  difficulty: Difficulty;
  target_seconds: number;
  patience: number;
  turn_index: number;
  turns_total: number;
  transcript: { speaker: "caller" | "agent"; text: string; action_code?: string; at_second: number }[];
  actions: ActionRecord[];
  call_ended: boolean;
  end_reason?: "resolved" | "caller_hung_up";
  active_seconds: number;
  learning_seconds: number;
  paused_wbt_id?: string;
  hint_card?: { wbt_id: string; title: string; text: string };
  used_learning_aid: boolean;
  scorecard?: Scorecard;
}

export interface TurnResult {
  session: PracticeSession;
  caller_reply: string;
  turn_completed: boolean;
  action_result?: ActionResult;
  hint?: string;
}

export interface Delta {
  xp_awarded: number;
  completed_steps: { quest_id: string; step_id: string }[];
  completed_quests: string[];
  unlocked_boss_scenarios: string[];
}

export interface QuizResult {
  wbt_id: string;
  score_percent: number;
  pass_percent: number;
  passed: boolean;
  answers: { question_id: string; answer: number; correct_index: number; correct: boolean }[];
  delta: Delta;
}

export interface Progress {
  learner_id: string;
  pack_id: string;
  xp: number;
  streak: number;
  best_streak: number;
  sessions_finished: number;
  sessions_passed: number;
  passed_wbts: string[];
  passed_scenarios: string[];
  best_scores: Record<string, number>;
  completed_steps: Record<string, string[]>;
  completed_quests: string[];
  mastery: Record<string, number>;
  unlocked_boss_scenarios: string[];
}

export interface FinishResult {
  session: PracticeSession;
  scorecard: Scorecard;
  delta: Delta;
  progress: Progress;
}

/** The part of a pack a studio tab edits, and its key in the pack. */
export const PARTS = {
  products: "products",
  personas: "personas",
  scenarios: "scenarios",
  wbts: "wbt_modules",
  quests: "quests",
} as const;
export type Part = keyof typeof PARTS;

export const BASE = "/api/v1/crm/edu";

export class EduError extends Error {
  readonly status: number;
  /** Why a pack was refused; empty for every other error. */
  readonly issues: Issue[];
  constructor(status: number, message: string, issues: Issue[] = []) {
    super(message);
    this.status = status;
    this.issues = issues;
  }
}

/** Sends JSON; a string body is sent as it is (a pack document). */
async function call<T>(method: string, path: string, body?: unknown, base = BASE): Promise<T> {
  const headers: Record<string, string> = withViewAs(body === undefined ? {} : { "Content-Type": "application/json" });
  const init: RequestInit = { method, headers, cache: "no-store" };
  if (body !== undefined) init.body = typeof body === "string" ? body : JSON.stringify(body);
  let response: Response;
  try {
    response = await fetch(base + path, init);
  } catch {
    throw new EduError(0, "The service cannot be reached. Check the connection and try again.");
  }
  if (response.status === 401) {
    toLogin();
    throw new EduError(401, "Your session has ended. Sign in again.");
  }
  if (response.status === 204) return undefined as T;
  const answer = (await response.json().catch(() => null)) as { error?: string; issues?: Issue[] } | null;
  if (!response.ok || answer === null) {
    throw new EduError(response.status, answer?.error ?? `The service answered ${response.status}.`, answer?.issues);
  }
  return answer as T;
}

const id = encodeURIComponent;

export const eduApi = {
  schema: () => call<Record<string, unknown>>("GET", "/schema"),
  packs: () => call<{ items: PackInfo[] }>("GET", "/packs").then((r) => r.items),
  pack: (pack: string) => call<Pack>("GET", `/packs/${id(pack)}`),
  savePack: (pack: Pack) => call<Saved>("POST", "/packs", pack),
  importPack: (json: string) => call<Saved>("POST", "/packs/import", json),
  validate: (pack: Pack | string) => call<{ valid: boolean; issues: Issue[] }>("POST", "/packs/validate", pack),
  deletePack: (pack: string) => call<void>("DELETE", `/packs/${id(pack)}`),
  savePart: (pack: string, part: Part, item: unknown) => call<Saved>("PUT", `/packs/${id(pack)}/${part}`, item),
  progress: (learner: string, pack: string) => call<Progress>("GET", `/progress?learner=${id(learner)}&pack=${id(pack)}`),
  submitModule: (learner: string, pack: string, module: string, answers: number[]) =>
    call<QuizResult>("POST", "/wbts/submit", { learner_id: learner, pack_id: pack, wbt_id: module, answers }),
  start: (options: {
    learner_id: string;
    pack_id: string;
    scenario_id: string;
    language?: Lang;
    temper?: Temper;
    difficulty?: Difficulty;
  }) => call<PracticeSession>("POST", "/sessions", options),
  session: (session: string) => call<PracticeSession>("GET", `/sessions/${id(session)}`),
  turn: (session: string, reply: string, action: string) => call<TurnResult>("POST", `/sessions/${id(session)}/turn`, { reply, action }),
  pause: (session: string, module: string) => call<PracticeSession>("POST", `/sessions/${id(session)}/pause`, { wbt_id: module }),
  quiz: (session: string, module: string, answers: number[]) =>
    call<QuizResult>("POST", `/sessions/${id(session)}/quiz`, { wbt_id: module, answers }),
  resume: (session: string) => call<PracticeSession>("POST", `/sessions/${id(session)}/resume`, {}),
  finish: (session: string) => call<FinishResult>("POST", `/sessions/${id(session)}/finish`, {}),
  /** A live call with the AI caller, if the FinOps budget allows one. */
  voice: () => call<VoiceGrant>("POST", "/signed-url", { agent: "caller" }, "/api/v1/voice"),
};

/** Copy in a language, else in the first language that has it. */
export function tx(text: Text | undefined, lang: Lang): string {
  return text?.[lang] || LANGS.map((l) => text?.[l]).find(Boolean) || "";
}

/** localStorage or sessionStorage that never throws (private mode). */
export function recall(key: string, store: () => Storage = () => localStorage): string {
  try {
    return store().getItem(key) ?? "";
  } catch {
    return "";
  }
}

export function remember(key: string, value: string, store: () => Storage = () => localStorage): void {
  try {
    if (value) store().setItem(key, value);
    else store().removeItem(key);
  } catch {
    // Nothing to keep; the value lasts for this page.
  }
}

let learner = "";

/**
 * The pseudonym of this browser: random, never derived from the account, and
 * known to nobody else, so it also works as the key to the own progress.
 */
export function learnerId(): string {
  learner ||= recall("edu.learner");
  if (!/^lrn_[0-9a-f]{32}$/.test(learner)) {
    learner = `lrn_${Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, "0")).join("")}`;
    remember("edu.learner", learner);
  }
  return learner;
}
