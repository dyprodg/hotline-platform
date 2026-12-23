// Typed client of the v4.5 flex showpieces behind wallboard-api
// (/api/v1/crm/{warroom,twin,chaos,copilot}/* -> crm-service /v1/*).
// Mirrors internal/app/crm/mod_warroom.go, mod_copilot.go and
// internal/acd/replay.go. Imported only by lazy page chunks.
import { request, type RequestOptions } from "./crm.ts";

// ---------- B2B SLA ----------

export interface Measurement {
  sl_pct: number;
  abandon_pct: number;
  contacts: number;
}

export interface Accrual {
  contract_id: string;
  customer: string;
  tier: string;
  vq: string;
  measured: Measurement;
  breaches: string[];
  credit_pct: number;
  credit_rappen: number;
  credit_chf: number;
  capped: boolean;
}

// ---------- war room ----------

export type SiteState = "ok" | "strained" | "down";

export interface SiteStatus {
  id: string;
  name: string;
  canton: string;
  languages: string[];
  up: boolean;
  agents: number;
  on_queue: number;
  active: number;
  waiting: number;
  spill_in: number;
  spill_out: number;
  status: SiteState;
  status_label: string;
}

export interface SpillFlow {
  /** Site short code (ZH/BE/GE/TI) or, for a language spill, the language (RM). */
  from: string;
  to: string;
  lang: string;
  kind: "language" | "site" | "failover";
  label: string;
  count: number;
  active: number;
}

export interface TickerTick {
  at: string;
  contract_id: string;
  customer: string;
  delta_chf: number;
  total_chf: number;
}

export type Strategy = "ring_expand" | "add_agents" | "overflow";

export interface TwinDelta {
  sl_pp: number;
  abandon_pp: number;
  aht_sec: number;
  abandoned_calls: number;
  penalty_saved_chf: number;
}

export interface Briefing {
  sentences: string[];
  root_cause: string;
  recommendation: { strategy: Strategy; vq: string; text: string; twin?: TwinDelta };
}

export interface ChaosStep {
  n: number;
  title: string;
  narrate: string;
  focus: string;
  action: string;
  done: boolean;
}

export interface ChaosState {
  scenario_id: string;
  title: string;
  step: number;
  total: number;
  active: boolean;
  started_at: string;
  steps: ChaosStep[];
  twin_link?: string;
}

export interface WarRoomSnapshot {
  at: string;
  synthetic: boolean;
  sl_pct: number;
  sl_target_pct: number;
  abandon_pct: number;
  waiting: number;
  mood: number;
  penalty_risk_chf: number;
  penalty_risk_text: string;
  contracts: Accrual[];
  ticks: TickerTick[];
  briefing: Briefing;
  sites: SiteStatus[];
  spillover: SpillFlow[];
  chaos: ChaosState;
}

// ---------- twin ----------

export interface TwinPoint {
  t: string;
  min: number;
  sl_pct: number;
  abandon_pct: number;
  waiting: number;
}

export interface TwinKPI {
  arrivals: number;
  offered: number;
  answered: number;
  abandoned: number;
  sl_pct: number;
  abandon_pct: number;
  aht_sec: number;
  penalty_chf: number;
  accruals: Accrual[];
}

export interface TwinSide {
  label: string;
  curve: TwinPoint[];
  kpi: TwinKPI;
}

export interface TwinRun {
  scenario: string;
  start: string;
  incident_min: number;
  rewind_min: number;
  synthetic: boolean;
  result: {
    seed: number;
    checkpoint: { at: string; fingerprint: string; seq: number };
    horizon_min: number;
    baseline: TwinSide;
    what_if: TwinSide;
    delta: TwinDelta;
  };
}

export interface TwinRequest {
  strategy: Strategy;
  rewind_min: number;
  horizon_min?: number;
  agents?: number;
  vq?: string;
}

// ---------- copilot ----------

export interface CopilotTurn {
  speaker: "customer" | "agent";
  text: string;
}

export interface CopilotAdvice {
  language: "de" | "fr" | "it";
  sentiment: number;
  sentiment_label: "negative" | "neutral" | "positive";
  markers: { marker: string; evidence: string }[];
  next_best_action: { id: string; title: string; why: string[]; script: string; policy_refs: string[]; confidence: number };
  wrapups: { code: string; label: string; confidence: number; why: string }[];
  engine: string;
  cost_chf: number;
}

export const flexApi = {
  warroom: (o?: RequestOptions) => request<WarRoomSnapshot>("GET", "/warroom/snapshot", undefined, o),
  chaos: (action: "trigger" | "step" | "reset", o?: RequestOptions) =>
    request<{ chaos: ChaosState }>("POST", "/chaos/scenario", { action, scenario: "fiber_cut_zh" }, o),
  twin: (body: TwinRequest, o?: RequestOptions) => request<TwinRun>("POST", "/twin/run", body, o),
  copilot: (transcript: CopilotTurn[], o?: RequestOptions) => request<CopilotAdvice>("POST", "/copilot/suggest", { transcript }, o),
};

/** Swiss money format: CHF 4'380. */
export function chf(v: number): string {
  const n = Math.round(Math.abs(v));
  return `${v < 0 ? "CHF -" : "CHF "}${String(n).replace(/\B(?=(\d{3})+(?!\d))/g, "'")}`;
}

/** Signed percentage points: +11.4 pp. */
export const pp = (v: number) => `${v > 0 ? "+" : ""}${v.toFixed(1)} pp`;
