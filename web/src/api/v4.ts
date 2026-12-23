// Typed client of the v4 control-room API behind wallboard-api
// (/api/v1/crm/{acd,routing,flows,integrations,rta}/* -> crm-service /v1/*).
// Mirrors internal/app/crm/mod_*.go and the engine packages they wire.
import { request, type RequestOptions } from "./crm.ts";
import type {
  Command,
  CommandResult,
  Decision,
  Interaction,
  Presence,
  RoutingMethod,
  RoutingStatus,
  Snapshot,
} from "./ops.ts";

const enc = encodeURIComponent;

// ---------- ACD / live ops ----------

export interface Site {
  id: string;
  name: string;
  canton: string;
  languages: string[];
  trunk: string;
  area_code: string;
  up: boolean;
}

export interface QueueKPI {
  vq: string;
  offered: number;
  answered: number;
  abandoned: number;
  abandon_rate_pct: number;
  sl_pct: number;
  avg_talk_sec: number;
  wrapup_counts?: Record<string, number>;
}

/** The full live state: the contract snapshot plus sites and queue KPIs. */
export interface OpsSnapshot extends Snapshot {
  sites: Site[];
  queue_kpis: QueueKPI[];
  /** Agent id -> site id. */
  agent_sites?: Record<string, string>;
}

export interface InteractionTrace {
  interaction: Interaction;
  trace: Decision[];
  supervision?: { id: string; mode: string; supervisor_id: string; visible_to_agent: boolean; started_at: string };
}

export type ChaosAction = "site_down" | "site_up" | "surge" | "calm";

export interface ChaosRequest {
  action: ChaosAction;
  site?: string;
  vq?: string;
  factor?: number;
  burst?: number;
}

export const acdApi = {
  snapshot: (o?: RequestOptions) => request<OpsSnapshot>("GET", "/acd/snapshot", undefined, o),
  command: (cmd: Command, dryRun = false, o?: RequestOptions) =>
    request<CommandResult>("POST", `/acd/commands${dryRun ? "?dry_run=1" : ""}`, cmd, o),
  trace: (id: string, o?: RequestOptions) => request<InteractionTrace>("GET", `/acd/interactions/${enc(id)}/trace`, undefined, o),
  chaos: (body: ChaosRequest, o?: RequestOptions) =>
    request<{ sites: Site[]; surge: Record<string, string> }>("POST", "/acd/chaos", body, o),
};

/** Seconds since an RFC 3339 instant, never negative. */
export function secondsSince(iso: string, now = Date.now()): number {
  const t = Date.parse(iso);
  return Number.isFinite(t) ? Math.max(0, Math.round((now - t) / 1000)) : 0;
}

export type { Presence, RoutingStatus };

// ---------- Routing hub ----------

export interface Skill {
  id: string;
  name: string;
  category?: string;
  description?: string;
}

export interface RingRule {
  ring: number;
  label: string;
  wait_threshold_sec: number;
  min_proficiency: number;
  required_skills?: string[];
  relax_skills?: string[];
}

export interface VirtualQueue {
  id: string;
  name: string;
  channel: string;
  method: RoutingMethod;
  sl_target_pct: number;
  sl_target_sec: number;
  acw_sec: number;
  aging: { every_sec: number; step: number; max: number };
  required_skills?: string[];
  languages?: string[];
  wrap_up_codes?: string[];
  rings?: RingRule[];
  schedule_group?: string;
  emergency_group?: string;
  overflow_vq?: string;
}

export interface BusinessHoursWindow {
  weekday: number;
  start: string;
  end: string;
}

export interface Holiday {
  date: string;
  name: string;
  canton?: string;
}

export interface ScheduleGroup {
  id: string;
  name: string;
  timezone: string;
  cantons?: string[];
  business_hours: BusinessHoursWindow[];
  custom_holidays?: Holiday[];
  emergency_group?: string;
}

export interface ChannelCapacityRule {
  max_concurrent: number;
  interruptible: boolean;
  interruptible_by?: string[];
  reserve_for_urgent?: number;
}

export interface EmergencyGroup {
  id: string;
  name: string;
  scope: string;
  queue_ids?: string[];
  active: boolean;
  reason?: string;
  author?: string;
  updated_at?: string;
  banner_label?: string;
}

export interface RoutingConfig {
  skills: Skill[];
  languages: { code: string; name: string }[];
  wrap_up_codes: { id: string; name: string; category?: string; billable?: boolean }[];
  queues: VirtualQueue[];
  schedule_groups: ScheduleGroup[];
  capacity: { voice: ChannelCapacityRule; chat: ChannelCapacityRule; email: ChannelCapacityRule };
  emergency_groups: EmergencyGroup[];
}

export interface VersionRecord {
  version: number;
  sha256: string;
  author: string;
  note?: string;
  published_at: string;
  config: RoutingConfig;
}

export type VersionSummary = Omit<VersionRecord, "config">;

export interface RoutingValidation {
  valid: boolean;
  errors: { field: string; message: string }[];
}

export interface ScheduleStatus {
  group_id: string;
  open: boolean;
  reason: string;
}

export const routingApi = {
  config: (o?: RequestOptions) =>
    request<{ active: VersionRecord; draft: RoutingConfig; versions: VersionSummary[] }>("GET", "/routing/config", undefined, o),
  putDraft: (cfg: RoutingConfig, o?: RequestOptions) =>
    request<{ draft: RoutingConfig; validation: RoutingValidation }>("PUT", "/routing/draft", cfg, o),
  validate: (o?: RequestOptions) => request<RoutingValidation>("POST", "/routing/validate", {}, o),
  publish: (note: string, o?: RequestOptions) => request<VersionRecord>("POST", "/routing/publish", { note }, o),
  rollback: (version: number, note: string, o?: RequestOptions) =>
    request<VersionRecord>("POST", "/routing/rollback", { version, note }, o),
  emergency: (group_id: string, active: boolean, reason: string, o?: RequestOptions) =>
    request<VersionRecord>("POST", "/routing/emergency", { group_id, active, reason }, o),
  schedules: (o?: RequestOptions) =>
    request<{ at: string; groups: { group: ScheduleGroup; status: ScheduleStatus }[] }>("GET", "/routing/schedules", undefined, o),
  holidays: (canton: string, year: number, o?: RequestOptions) =>
    request<{ canton: string; year: number; holidays: Holiday[] }>(
      "GET",
      `/routing/holidays?canton=${enc(canton)}&year=${Math.trunc(year)}`,
      undefined,
      o,
    ),
};

// ---------- Flow Studio ----------

export interface FlowNode {
  id: string;
  type: string;
  x?: number;
  y?: number;
  next?: string;
  on?: Record<string, string>;
  config?: Record<string, unknown>;
}

export interface FlowDocument {
  id: string;
  type: string;
  version: number;
  state: string;
  sha256?: string;
  start: string;
  variables?: { name: string; type: string }[];
  nodes: FlowNode[];
}

export interface FlowSummary {
  id: string;
  type: string;
  has_draft: boolean;
  active_version: number;
  latest_version: number;
  sha256?: string;
}

export interface FlowValidationIssue {
  code: string;
  message: string;
  node_id?: string;
}

export interface FlowValidation {
  valid: boolean;
  issues?: FlowValidationIssue[];
}

export interface FlowDetail {
  id: string;
  draft?: FlowDocument;
  published?: FlowDocument;
  versions: { version: number; sha256: string; state: string }[];
}

export interface FlowMeta {
  node_types: string[];
  references: Record<string, string[]>;
}

export interface DebugStep {
  node: string;
  effects?: string[];
  vars_diff?: Record<string, unknown>;
  next?: string;
  done?: boolean;
  step_number: number;
  node_type: string;
  waiting_for_input?: boolean;
  waiting_in_queue?: boolean;
  action_request?: { action_id: string; inputs?: Record<string, unknown> };
  action_response?: { action_id: string; status: number; outputs?: Record<string, unknown>; latency_ms: number; error?: string };
  prompt_text?: string;
}

export interface DebugView {
  session_id: string;
  version: number;
  current_node: string;
  done: boolean;
  vars: Record<string, unknown>;
  steps: DebugStep[];
  trace: DebugStep[];
  error?: string;
}

export interface FlowDiff {
  start_changed?: boolean;
  added_nodes?: string[];
  removed_nodes?: string[];
  changed_nodes?: { id: string; fields?: string[] }[];
  added_edges?: { from: string; label: string; to: string }[];
  removed_edges?: { from: string; label: string; to: string }[];
}

export const flowsApi = {
  list: (o?: RequestOptions) => request<FlowSummary[]>("GET", "/flows", undefined, o),
  meta: (o?: RequestOptions) => request<FlowMeta>("GET", "/flows/meta", undefined, o),
  get: (id: string, o?: RequestOptions) => request<FlowDetail>("GET", `/flows/${enc(id)}`, undefined, o),
  save: (doc: FlowDocument, o?: RequestOptions) =>
    request<{ draft: FlowDocument; validation: FlowValidation }>("PUT", `/flows/${enc(doc.id)}`, doc, o),
  validate: (id: string, o?: RequestOptions) => request<FlowValidation>("POST", `/flows/${enc(id)}/validate`, {}, o),
  publish: (id: string, o?: RequestOptions) => request<FlowDocument>("POST", `/flows/${enc(id)}/publish`, {}, o),
  rollback: (id: string, version: number, o?: RequestOptions) =>
    request<FlowDocument>("POST", `/flows/${enc(id)}/rollback`, { version }, o),
  diff: (id: string, from: string, to: string, o?: RequestOptions) =>
    request<{ from: number; to: number; diff: FlowDiff }>("GET", `/flows/${enc(id)}/diff?from=${enc(from)}&to=${enc(to)}`, undefined, o),
  debugStart: (id: string, vars?: Record<string, unknown>, o?: RequestOptions) =>
    request<DebugView>("POST", `/flows/${enc(id)}/debug/start`, vars ? { vars } : {}, o),
  debugStep: (id: string, session_id: string, action: "step" | "continue" | "input", input?: string, o?: RequestOptions) =>
    request<DebugView>("POST", `/flows/${enc(id)}/debug/step`, { session_id, action, input: input ?? "" }, o),
};

// ---------- Integrations (mock only) ----------

export interface Blueprint {
  id: string;
  name: string;
  vendor: string;
  description: string;
  base_path: string;
}

export interface DataAction {
  id: string;
  integration_id: string;
  version: number;
  state: string;
  method: string;
  url_template: string;
  headers?: Record<string, string>;
  body_template?: string;
  auth_profile_id?: string;
  input_schema?: { type: string; required?: string[]; properties?: Record<string, { type: string; pattern?: string }> };
  output_map?: Record<string, string>;
  timeout_ms?: number;
  retry?: { max: number; backoff_ms: number };
}

export interface AuthProfile {
  id: string;
  name: string;
  type: string;
  backend: string;
  header_name?: string;
  username?: string;
  fingerprint: string;
  version: number;
}

export interface MockCall {
  method: string;
  url: string;
  headers: Record<string, string>;
  status: number;
  latency_ms: number;
  fault?: string;
  timestamp: string;
}

export interface ActionResponse {
  action_id: string;
  status: number;
  outputs?: Record<string, unknown>;
  latency_ms: number;
  error?: string;
}

export interface WebhookDelivery {
  id: string;
  subscription_id: string;
  event: string;
  sequence: number;
  timestamp: number;
  payload: string;
  signature_header: string;
  attempts: number;
  last_status?: number;
  last_error?: string;
  state: string;
  next_retry_at?: string;
  delivered_at?: string;
}

export interface WebhookSubscription {
  id: string;
  url: string;
  events: string[];
  active: boolean;
  sequence: number;
  secret_fingerprint: string;
}

export interface IntegrationsOverview {
  mode: "mock_only";
  mock_host: string;
  egress: false;
  blueprints: Blueprint[];
  actions: DataAction[];
  breakers: Record<string, string>;
  secrets: AuthProfile[];
  dlq: number;
}

export interface FaultRequest {
  path_prefix: string;
  clear?: boolean;
  latency_ms?: number;
  status?: number;
  timeout?: boolean;
  malformed_json?: boolean;
  fail_first_n?: number;
}

export const integrationsApi = {
  overview: (o?: RequestOptions) => request<IntegrationsOverview>("GET", "/integrations/overview", undefined, o),
  execute: (id: string, inputs: Record<string, unknown>, o?: RequestOptions) =>
    request<{ response: ActionResponse; calls: MockCall[]; breaker: string }>(
      "POST",
      `/integrations/actions/${enc(id)}/execute`,
      { inputs },
      o,
    ),
  fault: (body: FaultRequest, o?: RequestOptions) => request<{ path_prefix: string; cleared: boolean }>("POST", "/integrations/faults", body, o),
  rotate: (id: string, o?: RequestOptions) => request<AuthProfile>("POST", `/integrations/secrets/${enc(id)}/rotate`, {}, o),
  webhooks: (o?: RequestOptions) =>
    request<{ subscriptions: { subscription: WebhookSubscription; label: string }[]; deliveries: WebhookDelivery[] }>(
      "GET",
      "/integrations/webhooks",
      undefined,
      o,
    ),
  testWebhook: (event: string, o?: RequestOptions) => request<WebhookDelivery[]>("POST", "/integrations/webhooks/test", { event }, o),
  dlq: (o?: RequestOptions) => request<WebhookDelivery[]>("GET", "/integrations/dlq", undefined, o),
  replay: (delivery_id?: string, o?: RequestOptions) =>
    request<WebhookDelivery[]>("POST", "/integrations/dlq/replay", delivery_id ? { delivery_id } : {}, o),
  calls: (o?: RequestOptions) => request<MockCall[]>("GET", "/integrations/calls?limit=50", undefined, o),
};

// ---------- Real-time adherence ----------

export type Severity =
  | "in_adherence"
  | "late_login"
  | "late_break_return"
  | "unscheduled_aux"
  | "offline_during_shift"
  | "early_logout"
  | "overtime";

export type ReasonCode = "medical" | "technical_issue" | "coaching_override" | "emergency_cover" | "system_error";

export interface AdherenceMetrics {
  scheduled_sec: number;
  out_of_adherence_sec: number;
  excused_sec: number;
  scheduled_productive_sec: number;
  actual_productive_sec: number;
  adherence_pct: number;
  conformance_pct: number;
}

export interface PlannedSlice {
  start: string;
  end: string;
  activity: string;
}

export interface ActualSlice {
  start: string;
  end: string;
  presence: Presence;
  routing: RoutingStatus;
  written_queue?: boolean;
}

export interface TimelineSlice {
  start: string;
  end: string;
  planned: string;
  actual_presence: Presence;
  actual_routing: RoutingStatus;
  severity: Severity;
  in_adherence: boolean;
  excused?: boolean;
  reason_code?: ReasonCode;
  exception_id?: string;
  duration_seconds: number;
}

export interface AdherenceException {
  id: string;
  agent_id: string;
  severity: Severity;
  start: string;
  end: string;
  duration_sec: number;
  planned_activity: string;
  actual_presence: Presence;
  actual_routing: RoutingStatus;
  excused: boolean;
  reason_code?: ReasonCode;
  note?: string;
  excused_by?: string;
  excused_at?: string;
}

export interface AgentAdherence {
  agent_id: string;
  name: string;
  team_id: string;
  planning_group_id: string;
  current_severity: Severity;
  current_presence: Presence;
  current_routing: RoutingStatus;
  metrics: AdherenceMetrics;
  timeline: { agent_id: string; name: string; planned: PlannedSlice[]; actual: ActualSlice[]; comparison: TimelineSlice[] };
  exceptions: AdherenceException[];
}

export interface AdherenceRollup {
  id: string;
  agent_count: number;
  metrics: AdherenceMetrics;
  exception_count: number;
  excused_count: number;
}

export interface AdherenceSnapshot {
  window_start: string;
  window_end: string;
  pseudonymized: boolean;
  tolerance_sec: number;
  overall: AdherenceMetrics;
  agents: AgentAdherence[];
  by_team: AdherenceRollup[];
  by_planning_group: AdherenceRollup[];
  open_exceptions: number;
  pending_adjustments: number;
}

export interface AdjustmentRequest {
  id: string;
  agent_id: string;
  exception_id: string;
  reason_code: ReasonCode;
  note?: string;
  status: "pending" | "approved" | "rejected";
  requested_at: string;
  reviewed_by?: string;
  reviewed_at?: string;
  review_note?: string;
}

export const rtaApi = {
  snapshot: (pseudonymize: boolean, hours = 6, o?: RequestOptions) =>
    request<AdherenceSnapshot>("GET", `/rta/snapshot?hours=${Math.trunc(hours)}${pseudonymize ? "&pseudonymize=1" : ""}`, undefined, o),
  reasonCodes: (o?: RequestOptions) => request<ReasonCode[]>("GET", "/rta/reason-codes", undefined, o),
  excuse: (exceptionId: string, reason_code: ReasonCode, note: string, o?: RequestOptions) =>
    request<{ exception: AdherenceException }>("POST", `/rta/exceptions/${enc(exceptionId)}/excuse`, { reason_code, note }, o),
  adjustments: (o?: RequestOptions) => request<AdjustmentRequest[]>("GET", "/rta/adjustments", undefined, o),
  requestAdjustment: (
    body: { agent_id: string; exception_id: string; reason_code: ReasonCode; note: string },
    o?: RequestOptions,
  ) => request<{ adjustment: AdjustmentRequest }>("POST", "/rta/adjustments", body, o),
  review: (id: string, approve: boolean, note: string, o?: RequestOptions) =>
    request<{ adjustment: AdjustmentRequest }>("POST", `/rta/adjustments/${enc(id)}/review`, { approve, note }, o),
};
