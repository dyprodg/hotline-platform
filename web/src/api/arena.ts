// Typed client for Wave D APIs:
// - Reverse-Roleplay & QA Arena (/api/v1/crm/roleplay/*)
// - Zero-Cost Live Voice Turn Simulator (/api/v1/crm/voice/simulate-turn)
// - AI FinOps & Budget Circuit Breaker (/api/v1/crm/finops/*)
// - Optional ElevenLabs Live Signed-URL Bridge (/api/v1/voice/signed-url)
//
// Uses request() from ./crm.ts so persona headers, error handling, and 401
// redirects stay consistent across the whole workspace.
import { ApiError, type ErrorCode, type Outcome, type Page, type PolicyTraceEntry, request, type RequestOptions } from "./crm.ts";
import { toLogin } from "../session.ts";

// ------------------------------------------------------------ roleplay & QA

export type Difficulty = "standard" | "advanced" | "trap";
export type Mood = "angry" | "tense" | "calm" | "satisfied";
export type RoleplayMode = "text" | "voice";
export type SessionStatus = "ringing" | "active" | "completed";
export type Grade = "Gold" | "Silver" | "Needs Coaching";
export type CriterionStatus = "pass" | "warn" | "fail";

export const WRAP_UP_CODES = [
  { code: "billing_dispute_escalated", label: "Billing Dispute Escalated (L2)" },
  { code: "tech_dispatch_l2", label: "Technical Dispatch Escalated (L2)" },
  { code: "security_incident", label: "Security Incident / Social Engineering Refused" },
  { code: "retention_saved", label: "Retention Saved (Churn Prevented)" },
  { code: "move_order_5g", label: "Move Order — 5G Home Offered" },
  { code: "dunning_payment_arranged", label: "Dunning Explained / Payment Arranged" },
  { code: "cancellation_processed", label: "Cancellation Processed" },
  { code: "callback_scheduled", label: "Callback Scheduled" },
  { code: "info_only", label: "Info Only / Resolved L1" },
] as const;

export interface RoleplayScenario {
  id: string;
  title: string;
  customer_id: string;
  customer_name: string;
  city: string;
  segment: string;
  language: string;
  languages: string[];
  vq: string;
  difficulty: Difficulty;
  brief: string;
  ivr_selection: string;
  caller_id: string;
  ani_match: boolean;
  wait_secs: number;
  initial_mood: Mood;
  target_aht_secs: number;
  objectives: string[];
  milestones: string[];
  expected_wrap_up_codes: string[];
}

export interface CRMContext {
  verified: boolean;
  diagnostics_run: boolean;
  remote_action_run: boolean;
  credit_issued_rappen: number;
  escalated_case_id: string;
  retention_applied: boolean;
  cancellation_scheduled: boolean;
  data_disclosed_before_verify: boolean;
}

export const emptyCRMContext = (): CRMContext => ({
  verified: false,
  diagnostics_run: false,
  remote_action_run: false,
  credit_issued_rappen: 0,
  escalated_case_id: "",
  retention_applied: false,
  cancellation_scheduled: false,
  data_disclosed_before_verify: false,
});

export interface DialogTurn {
  index: number;
  speaker: "customer" | "agent";
  text: string;
  mood?: Mood;
  signals?: string[];
  input_tokens?: number;
  output_tokens?: number;
  latency_ms?: number;
  at: string;
}

export interface RoleplayUsage {
  model: string;
  input_tokens: number;
  output_tokens: number;
  customer_turns: number;
  avg_latency_ms: number;
}

export interface RoleplaySession {
  id: string;
  scenario_id: string;
  scenario_title: string;
  difficulty: Difficulty;
  status: SessionStatus;
  mode: RoleplayMode;
  agent_id: string;
  agent_name: string;
  vq: string;
  wait_secs: number;
  ivr_selection: string;
  caller_id: string;
  ani_match: boolean;
  language: string;
  customer_id: string;
  customer_name: string;
  segment: string;
  opening_turn: DialogTurn;
  mood: Mood;
  milestones_hit: string[];
  turns: DialogTurn[];
  caller_hung_up: boolean;
  crm_context: CRMContext;
  usage: RoleplayUsage;
  started_at: string;
  updated_at: string;
  completed_at?: string;
  scorecard_id?: string;
}

export interface StartRoleplayRequest {
  scenario_id: string;
  agent_id?: string;
  agent_name?: string;
  mode?: RoleplayMode;
  language?: string;
}

export interface AgentTurnRequest {
  message: string;
  crm_context: CRMContext;
}

export interface WrapUpRequest {
  wrap_up_code: string;
  notes: string;
  duration_secs: number;
  crm_context: CRMContext;
}

export interface QACriterion {
  key: string;
  label: string;
  max_points: number;
  points: number;
  status: CriterionStatus;
  coaching_note: string;
}

export interface QAScorecard {
  id: string;
  session_id: string;
  scenario_id: string;
  scenario_title: string;
  difficulty: Difficulty;
  agent_id: string;
  agent_name: string;
  total_score: number;
  grade: Grade;
  auto_fail: boolean;
  auto_fail_reason?: string;
  criteria: QACriterion[];
  milestones_hit: string[];
  final_mood: Mood;
  agent_turns: number;
  duration_secs: number;
  target_aht_secs: number;
  wrap_up_code: string;
  notes: string;
  usage: RoleplayUsage;
  graded_at: string;
}

export interface LeaderboardEntry {
  rank: number;
  agent_id: string;
  agent_name: string;
  sessions: number;
  best_score: number;
  avg_score: number;
  gold: number;
  auto_fails: number;
}

export interface ScorecardsResponse {
  items: QAScorecard[];
  leaderboard: LeaderboardEntry[];
}

export interface VerifyResult {
  customer_id: string;
  outcome: Outcome;
  verification_id?: string;
  expires_at?: string;
  trace: PolicyTraceEntry[];
}

// ------------------------------------------------------------ live voice

export type VoiceAgentLevel = "l1" | "l2";

export interface VoiceTurnRequest {
  session_id: string;
  agent_level: VoiceAgentLevel;
  customer_id?: string;
  message: string;
  verification_id?: string;
}

export interface VoiceToolCall {
  tool: string;
  request: unknown;
  response: unknown;
  outcome: Outcome;
  trace?: PolicyTraceEntry[];
}

export interface VoiceTurnResponse {
  reply: string;
  speaker: string;
  agent_level: VoiceAgentLevel;
  transferred_to_l2: boolean;
  latency_ms: number;
  input_tokens: number;
  output_tokens: number;
  tool_calls: VoiceToolCall[];
  detected_customer_id?: string;
  verification_id?: string;
}

export interface SignedURLResponse {
  mode: "simulated" | "live_elevenlabs";
  allowed: boolean;
  reason?: string;
  signed_url?: string;
  agent_id?: string;
  max_call_secs?: number;
  gate?: VoiceGateResult;
}

// ------------------------------------------------------------ AI FinOps

export interface LLMPrice {
  input_micro_usd_per_mtok: number;
  output_micro_usd_per_mtok: number;
}

export interface PricingConfig {
  plan_name: string;
  included_monthly_minutes: number;
  voice_overage_micro_usd_per_min: number;
  credits_per_minute: number;
  burst_enabled: boolean;
  burst_multiplier_milli: number;
  silence_threshold_secs: number;
  silence_discount_percent: number;
  usd_to_chf_milli: number;
  human_agent_rappen_per_min: number;
  default_model: string;
  llm_models: Record<string, LLMPrice>;
}

export interface PricingPatch {
  plan_name?: string;
  included_monthly_minutes?: number;
  voice_overage_micro_usd_per_min?: number;
  credits_per_minute?: number;
  burst_enabled?: boolean;
  burst_multiplier_milli?: number;
  silence_threshold_secs?: number;
  silence_discount_percent?: number;
  usd_to_chf_milli?: number;
  human_agent_rappen_per_min?: number;
  default_model?: string;
  llm_models?: Record<string, LLMPrice>;
}

export interface BudgetConfig {
  daily_cap_rappen: number;
  monthly_cap_rappen: number;
  max_daily_live_calls: number;
  voice_enabled: boolean;
  auto_fallback_text: boolean;
}

export interface BudgetPatch {
  daily_cap_rappen?: number;
  monthly_cap_rappen?: number;
  max_daily_live_calls?: number;
  voice_enabled?: boolean;
  auto_fallback_text?: boolean;
}

export interface VoiceGateResult {
  allowed: boolean;
  reason: string;
  message: string;
  fallback_mode: "text" | "none";
  daily_cap_rappen: number;
  daily_spent_rappen: number;
  daily_remaining_rappen: number;
  monthly_cap_rappen: number;
  monthly_spent_rappen: number;
  monthly_remaining_rappen: number;
  max_daily_live_calls: number;
  live_calls_today: number;
  live_calls_remaining: number;
  max_call_secs: number;
  checked_at: string;
}

export interface EstimateRequest {
  duration_secs: number;
  silence_secs?: number;
  silence_spans_secs?: number[];
  model: string;
  input_tokens: number;
  output_tokens: number;
}

export interface CostBreakdown {
  duration_secs: number;
  active_secs: number;
  billable_silence_secs: number;
  silence_savings_micro_chf: number;
  voice_micro_chf: number;
  llm_micro_chf: number;
  total_micro_chf: number;
  total_rappen: number;
  elevenlabs_credits: number;
  human_baseline_rappen: number;
  savings_vs_human_rappen: number;
  model: string;
  unknown_model?: boolean;
  burst_applied: boolean;
}

export interface EvaluationResult {
  criterion: string;
  result: "success" | "failure" | "unknown";
  rationale: string;
}

export interface CallCostRecord {
  id: string;
  source: "demo_seed" | "simulated" | "elevenlabs_live";
  conversation_id: string;
  agent_id: string;
  scenario_id?: string;
  customer_id?: string;
  label: string;
  model: string;
  started_at: string;
  recorded_at: string;
  input_tokens: number;
  output_tokens: number;
  cost: CostBreakdown;
  billed_credits: number;
  counts_against_budget: boolean;
  deflected: boolean;
  call_successful: string;
  evaluation: EvaluationResult[];
  evaluation_score: number;
  data_collected: Record<string, string>;
  transcript_turns: number;
  summary: string;
}

export interface RecordCallRequest {
  conversation_id?: string;
  agent_id?: string;
  scenario_id?: string;
  customer_id?: string;
  label?: string;
  model?: string;
  duration_secs: number;
  silence_secs?: number;
  silence_spans_secs?: number[];
  input_tokens: number;
  output_tokens: number;
  deflected: boolean;
  evaluation?: EvaluationResult[];
}

export interface SourceTotals {
  source: string;
  calls: number;
  duration_secs: number;
  total_micro_chf: number;
  total_rappen: number;
}

export interface ModelTotals {
  model: string;
  calls: number;
  input_tokens: number;
  output_tokens: number;
  llm_micro_chf: number;
  total_micro_chf: number;
}

export interface FinOpsSummary {
  pricing: PricingConfig;
  budget: BudgetConfig;
  gate: VoiceGateResult;
  total_calls: number;
  total_duration_secs: number;
  voice_micro_chf: number;
  llm_micro_chf: number;
  total_micro_chf: number;
  total_rappen: number;
  silence_savings_micro_chf: number;
  avg_cost_per_call_micro_chf: number;
  avg_cost_per_min_micro_chf: number;
  human_baseline_rappen: number;
  savings_vs_human_rappen: number;
  savings_percent: number;
  deflected_calls: number;
  deflection_rate_percent: number;
  deflection_savings_rappen: number;
  evaluated_calls: number;
  avg_evaluation_score: number;
  live_minutes_this_month: number;
  included_minutes_remaining: number;
  by_source: SourceTotals[];
  by_model: ModelTotals[];
  generated_at: string;
}

// ------------------------------------------------------------ client calls

const enc = (value: string) => encodeURIComponent(value);

/** Calls wallboard-api's own /api/v1/voice/signed-url endpoint. */
export async function requestVoiceSignedURL(
  agent: "l1" | "l2" | "caller" = "l1",
  options: RequestOptions = {},
): Promise<SignedURLResponse> {
  const init: RequestInit = {
    method: "POST",
    headers: { Accept: "application/json", "Content-Type": "application/json" },
    body: JSON.stringify({ agent }),
    cache: "no-store",
  };
  if (options.signal) init.signal = options.signal;
  let response: Response;
  try {
    response = await (options.fetcher ?? fetch)("/api/v1/voice/signed-url", init);
  } catch (error) {
    if (error instanceof DOMException && error.name === "AbortError") throw error;
    throw new ApiError(0, "network", "network error");
  }
  if (response.status === 401) {
    (options.onUnauthorized ?? toLogin)();
    throw new ApiError(401, "forbidden", "authentication required");
  }
  const text = await response.text();
  let parsed: unknown = null;
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed = null;
    }
  }
  if (!response.ok || parsed === null) {
    const code: ErrorCode = response.status === 503 ? "unavailable" : "internal";
    throw new ApiError(response.status, code, `HTTP ${response.status}`);
  }
  return parsed as SignedURLResponse;
}

export const arena = {
  // Customer verification helper (REST endpoint already in crm-service).
  verifyCustomer: (customerId: string, postal_code: string, birth_date: string, o?: RequestOptions) =>
    request<VerifyResult>("POST", `/customers/${enc(customerId)}/verify`, { postal_code, birth_date }, o),

  // Reverse-Roleplay & QA
  scenarios: (o?: RequestOptions) => request<Page<RoleplayScenario>>("GET", "/roleplay/scenarios", undefined, o),
  startSession: (body: StartRoleplayRequest, o?: RequestOptions) =>
    request<RoleplaySession>("POST", "/roleplay/sessions", body, o),
  getSession: (sessionId: string, o?: RequestOptions) =>
    request<RoleplaySession>("GET", `/roleplay/sessions/${enc(sessionId)}`, undefined, o),
  sendTurn: (sessionId: string, body: AgentTurnRequest, o?: RequestOptions) =>
    request<RoleplaySession>("POST", `/roleplay/sessions/${enc(sessionId)}/turn`, body, o),
  wrapUp: (sessionId: string, body: WrapUpRequest, o?: RequestOptions) =>
    request<QAScorecard>("POST", `/roleplay/sessions/${enc(sessionId)}/wrapup`, body, o),
  scorecards: (limit = 50, o?: RequestOptions) =>
    request<ScorecardsResponse>("GET", `/roleplay/scorecards?limit=${Math.max(1, Math.min(limit, 200))}`, undefined, o),

  // Live AI Voice Studio
  signedURL: requestVoiceSignedURL,
  simulateVoiceTurn: (body: VoiceTurnRequest, o?: RequestOptions) =>
    request<VoiceTurnResponse>("POST", "/voice/simulate-turn", body, o),

  // AI FinOps & Circuit Breaker
  finopsSummary: (o?: RequestOptions) => request<FinOpsSummary>("GET", "/finops/summary", undefined, o),
  finopsCalls: (limit = 50, o?: RequestOptions) =>
    request<Page<CallCostRecord>>("GET", `/finops/calls?limit=${Math.max(1, Math.min(limit, 500))}`, undefined, o),
  estimateCost: (body: EstimateRequest, o?: RequestOptions) =>
    request<CostBreakdown>("POST", "/finops/estimate", body, o),
  patchBudget: (body: BudgetPatch, o?: RequestOptions) =>
    request<BudgetConfig>("PATCH", "/finops/budget", body, o),
  patchPricing: (body: PricingPatch, o?: RequestOptions) =>
    request<PricingConfig>("PATCH", "/finops/pricing", body, o),
  recordSimulatedCall: (body: RecordCallRequest, o?: RequestOptions) =>
    request<CallCostRecord>("POST", "/finops/calls/simulated", body, o),
  simulateWebhook: (payload: unknown = {}, o?: RequestOptions) =>
    request<CallCostRecord>("POST", "/finops/webhook/simulate", payload, o),
};

// ------------------------------------------------------------ formatters

const chf3 = new Intl.NumberFormat("en-CH", { minimumFractionDigits: 3, maximumFractionDigits: 3 });

/** Micro-CHF (1'000'000 = CHF 1.00) as "CHF 0.042". */
export function formatMicroCHF(micro: number | null | undefined, decimals: 2 | 3 = 3): string {
  if (micro == null || !Number.isFinite(micro)) return "–";
  if (decimals === 2) {
    const chf = (micro / 1_000_000).toFixed(2);
    return `CHF ${chf}`;
  }
  return `CHF ${chf3.format(micro / 1_000_000).replaceAll("'", "’")}`;
}

/** Seconds as "01:08". */
export function formatClock(totalSecs: number): string {
  const s = Math.max(0, Math.floor(totalSecs));
  const mins = Math.floor(s / 60);
  const secs = s % 60;
  return `${String(mins).padStart(2, "0")}:${String(secs).padStart(2, "0")}`;
}
