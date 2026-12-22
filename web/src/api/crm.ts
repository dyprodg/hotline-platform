// Typed client of the telco CRM behind wallboard-api (/api/v1/crm/* is
// crm-service's /v1/*). The types mirror internal/telco/api/types.go one to
// one; that file is the contract, so change both together.
//
// Every figure is synthetic: HelvetiaTel AG does not exist. Money is in
// Rappen (1 CHF = 100 Rappen).
import { toLogin } from "../session.ts";

export type Outcome =
  | "ok"
  | "draft"
  | "confirmed"
  | "escalated"
  | "denied"
  | "approved"
  | "rejected"
  | "verification_required";

export type ErrorCode =
  | "bad_request"
  | "unsupported_media_type"
  | "not_found"
  | "forbidden"
  | "read_only"
  | "four_eyes"
  | "verification_required"
  | "conflict"
  | "rate_limited"
  | "not_implemented"
  | "unavailable"
  | "internal";

export type EventKind =
  | "identity.verified"
  | "customer.viewed"
  | "device.diagnostics"
  | "device.action"
  | "quote.created"
  | "change.drafted"
  | "change.confirmed"
  | "case.escalated"
  | "case.decided"
  | "agent.policy_changed"
  | "mcp.call"
  | "demo.reset";

export const EDGES = [
  "caller->ivr",
  "ivr->queue",
  "queue->agent",
  "queue->abandon",
  "agent->crm",
  "ai_l1->mcp",
  "mcp->crm",
  "crm->l2",
  "l2->crm",
  "crm->audit",
] as const;
export type EdgeID = (typeof EDGES)[number];

export type Severity = "normal" | "anomaly";

export type Role = "ai_voice_l1" | "ai_voice_l2" | "level_1_agent" | "level_2_specialist" | "supervisor";

export type ChangeKind = "credit" | "plan_change" | "add_option" | "sim_swap" | "cancellation" | "optical_dispatch";

export type CheckResult = "pass" | "warn" | "fail";
export type TraceResult = "allow" | "escalate" | "deny";
export type RemoteAction = "reboot_router" | "reset_tv_box" | "optimize_wifi";

/** The five Call Lab presets, in display order (CallLabScenarios). */
export const SCENARIOS = [
  "router_fault",
  "billing_dispute_small",
  "billing_dispute_large",
  "sim_swap",
  "plan_upgrade",
] as const;
export type Scenario = (typeof SCENARIOS)[number];

export const MAX_PAGE_LIMIT = 50;
export const MAX_AUDIT_PAGE_LIMIT = 200;

export interface Page<T> {
  items: T[];
  next?: string;
}

export interface Customer {
  id: string;
  name: string;
  segment: string;
  language: string;
  city: string;
  phone: string;
  email: string;
  iban: string;
  status: string;
  customer_since: string;
}

export interface Contract {
  id: string;
  customer_id: string;
  product: string;
  kind: string;
  status: string;
  start_date: string;
  min_term_end: string;
  monthly_rappen: number;
}

export interface BundleSummary {
  name: string;
  components: string[];
  monthly_rappen: number;
  discount_rappen: number;
}

export interface Invoice {
  id: string;
  customer_id: string;
  period: string;
  amount_rappen: number;
  status: string;
  due_date: string;
}

export interface Device {
  id: string;
  customer_id: string;
  kind: string;
  model: string;
  status: string;
  firmware: string;
  last_seen: string;
}

export interface CustomerOverview {
  customer: Customer;
  contracts: Contract[];
  bundle?: BundleSummary;
  devices: Device[];
  open_cases: SecondLevelCase[];
  invoices: Invoice[];
}

export interface DiagnosticCheck {
  name: string;
  result: CheckResult;
  detail: string;
}

export interface DiagnosticsResult {
  device_id: string;
  status: string;
  checks: DiagnosticCheck[];
  fault?: string;
  recommended_action?: string;
}

export interface RemoteActionRequest {
  action: RemoteAction;
  verification_id?: string;
}

export interface PolicyTraceEntry {
  rule: string;
  limit: number;
  requested: number;
  unit: string;
  result: TraceResult;
}

export interface RemoteActionResult {
  device_id: string;
  action: string;
  outcome: Outcome;
  message: string;
  trace: PolicyTraceEntry[];
}

export interface QuoteRequest {
  customer_id: string;
  bundle: string;
  options?: string[];
}

export interface QuoteLine {
  label: string;
  monthly_rappen: number;
}

export interface QuoteResult {
  customer_id: string;
  bundle: string;
  lines: QuoteLine[];
  monthly_rappen: number;
  one_off_rappen: number;
  valid_until: string;
}

export interface ChangeRequest {
  customer_id: string;
  kind: ChangeKind;
  amount_rappen?: number;
  target?: string;
  reason: string;
  verification_id?: string;
}

export interface ChangeDraft {
  id: string;
  customer_id: string;
  kind: ChangeKind;
  outcome: Outcome;
  summary: string;
  amount_rappen?: number;
  case_id?: string;
  expires_at?: string;
  trace: PolicyTraceEntry[];
}

export interface Receipt {
  id: string;
  change_id: string;
  customer_id: string;
  kind: ChangeKind;
  summary: string;
  confirmed_by: string;
  confirmed_at: string;
  audit_seq: number;
  audit_hash: string;
}

export interface SecondLevelCase {
  id: string;
  customer_id: string;
  kind: ChangeKind;
  status: string;
  summary: string;
  amount_rappen?: number;
  requested_by: string;
  requested_at: string;
  due_at: string;
  evidence: string[];
  trace: PolicyTraceEntry[];
  decided_by?: string;
  decided_at?: string;
  reason?: string;
}

export interface DecisionRequest {
  decision: "approve" | "reject";
  reason: string;
}

export interface AgentPolicy {
  max_credit_rappen: number;
  max_discount_percent: number;
  allowed_changes: ChangeKind[];
  can_decide_cases: boolean;
  tools: string[];
}

export interface AgentProfile {
  id: string;
  name: string;
  role: Role;
  kind: "human" | "ai";
  suspended: boolean;
  policy: AgentPolicy;
}

export interface AgentPolicyPatch {
  max_credit_rappen?: number;
  max_discount_percent?: number;
  suspended?: boolean;
}

export interface AuditEntry {
  seq: number;
  ts: string;
  actor: string;
  kind: EventKind;
  payload: unknown;
  prev: string;
  hash: string;
}

export interface AuditVerifyResult {
  ok: boolean;
  entries: number;
  head: string;
  failed_at_seq?: number;
  error?: string;
}

export interface CRMEvent {
  seq: number;
  ts: string;
  kind: EventKind;
  actor: string;
  customer_id?: string;
  case_id?: string;
  edge: EdgeID;
  severity: Severity;
}

export interface CallLabStep {
  seq: number;
  actor: string;
  edge: EdgeID;
  say?: string;
  tool?: string;
  request?: unknown;
  response?: unknown;
  trace?: PolicyTraceEntry[];
}

export interface CallLabRunResult {
  scenario: string;
  outcome: Outcome;
  steps: CallLabStep[];
}

export interface MonitoringStatus {
  configured: boolean;
  targets: { up: number; down: number };
  alerts: { name: string; severity: string; since: string }[];
}

// The 14 MCP tools (internal/telco/api/tools.go), in tools/list order.
export const ALL_TOOLS = [
  "find_customer",
  "verify_customer_identity",
  "get_customer_overview",
  "list_invoices",
  "run_diagnostics",
  "run_remote_action",
  "quote_bundle",
  "request_change",
  "confirm_change",
  "escalate_case",
  "get_case",
  "list_l2_queue",
  "decide_case",
  "get_my_policy",
] as const;
export const L1_TOOLS: readonly string[] = ALL_TOOLS.filter((t) => t !== "list_l2_queue" && t !== "decide_case");
export const READ_ONLY_TOOLS: readonly string[] = [
  "find_customer",
  "get_customer_overview",
  "list_invoices",
  "quote_bundle",
  "get_case",
  "list_l2_queue",
  "get_my_policy",
];

// ---------------------------------------------------------------- persona

const PERSONA_KEY = "hotline.persona";
const PERSONA_ID = /^[a-z0-9-]{1,64}$/;

/**
 * The agent the visitor acts as. A simulation, not authorisation: any
 * visitor may pick any persona, and crm-service decides by its policy.
 */
export function getPersona(): string {
  try {
    const value = sessionStorage.getItem(PERSONA_KEY) ?? "";
    return PERSONA_ID.test(value) ? value : "";
  } catch {
    return "";
  }
}

const personaListeners = new Set<(persona: string) => void>();

export function setPersona(persona: string): void {
  if (persona !== "" && !PERSONA_ID.test(persona)) return;
  try {
    if (persona) sessionStorage.setItem(PERSONA_KEY, persona);
    else sessionStorage.removeItem(PERSONA_KEY);
  } catch {
    // Private mode without storage: the choice lasts for this page only.
  }
  for (const listener of personaListeners) listener(persona);
}

export function onPersona(listener: (persona: string) => void): () => void {
  personaListeners.add(listener);
  return () => personaListeners.delete(listener);
}

// ----------------------------------------------------------------- client

/** An answer that is not a success, with what the page should tell. */
export class ApiError extends Error {
  readonly status: number;
  readonly code: ErrorCode | "network";

  constructor(status: number, code: ErrorCode | "network", message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }

  /** Shared state cannot be changed by this visitor (403 read_only, forbidden). */
  get readOnly(): boolean {
    return this.status === 403;
  }

  /** The route exists in the contract but not yet in this build (501). */
  get notImplemented(): boolean {
    return this.status === 501 || this.code === "not_implemented";
  }
}

const BASE = "/api/v1/crm";

/** What the page tells the visitor for an error, without echoing input. */
export function describeError(error: unknown): string {
  if (!(error instanceof ApiError)) return "Something went wrong. Please try again.";
  if (error.code === "network") return "The CRM cannot be reached right now. Please try again.";
  if (error.notImplemented) return "This part of the CRM is not available in this build yet.";
  switch (error.code) {
    case "read_only":
      return "Read-only mode: sign in to change the shared demo state.";
    case "four_eyes":
      return "Four-eyes rule: the approver must not be the agent who asked.";
    case "forbidden":
      return "The persona you act as is not allowed to do this.";
    case "verification_required":
      return "Verify the caller's identity first.";
    case "not_found":
      return "Not found.";
    case "rate_limited":
      return "Too many changes in a short time. Wait a moment.";
    case "conflict":
      return "Someone changed this meanwhile. Reload and try again.";
    default:
      break;
  }
  if (error.status === 503 || error.status === 502) return "The CRM is not connected on this server.";
  return error.message || "Something went wrong. Please try again.";
}

function isErrorBody(value: unknown): value is { error: string; code?: ErrorCode } {
  return typeof value === "object" && value !== null && typeof (value as { error?: unknown }).error === "string";
}

type Method = "GET" | "POST" | "PATCH";

export interface RequestOptions {
  signal?: AbortSignal;
  /** For tests: the fetch to use. */
  fetcher?: typeof fetch;
  /** For tests: what to do on 401. */
  onUnauthorized?: () => void;
}

/** One call. Throws ApiError; on 401 the browser goes to the login. */
export async function request<T>(method: Method, path: string, body?: unknown, options: RequestOptions = {}): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" };
  const persona = getPersona();
  if (persona) headers["X-Hotline-Persona"] = persona;
  const init: RequestInit = { method, headers, cache: "no-store" };
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    init.body = JSON.stringify(body);
  }
  if (options.signal) init.signal = options.signal;
  let response: Response;
  try {
    response = await (options.fetcher ?? fetch)(BASE + path, init);
  } catch (error) {
    if (error instanceof DOMException && error.name === "AbortError") throw error;
    throw new ApiError(0, "network", "network error");
  }
  if (response.status === 401) {
    (options.onUnauthorized ?? toLogin)();
    throw new ApiError(401, "forbidden", "authentication required");
  }
  let parsed: unknown = null;
  const text = await response.text();
  if (text) {
    try {
      parsed = JSON.parse(text);
    } catch {
      parsed = null;
    }
  }
  if (!response.ok) {
    const code: ErrorCode = isErrorBody(parsed) && parsed.code ? parsed.code : statusCode(response.status);
    const message = isErrorBody(parsed) ? parsed.error : `HTTP ${response.status}`;
    throw new ApiError(response.status, code, message);
  }
  if (parsed === null) throw new ApiError(response.status, "internal", "not JSON");
  return parsed as T;
}

function statusCode(status: number): ErrorCode {
  if (status === 400) return "bad_request";
  if (status === 403) return "forbidden";
  if (status === 404) return "not_found";
  if (status === 409) return "conflict";
  if (status === 415) return "unsupported_media_type";
  if (status === 429) return "rate_limited";
  if (status === 501) return "not_implemented";
  if (status === 502 || status === 503) return "unavailable";
  return "internal";
}

const id = (value: string) => encodeURIComponent(value);
const clamp = (n: number, max: number) => Math.max(1, Math.min(Math.trunc(n), max));

export const crm = {
  searchCustomers: (q: string, limit = 20, o?: RequestOptions) =>
    request<Page<Customer>>("GET", `/customers?q=${encodeURIComponent(q)}&limit=${clamp(limit, MAX_PAGE_LIMIT)}`, undefined, o),
  customer: (customerId: string, o?: RequestOptions) =>
    request<CustomerOverview>("GET", `/customers/${id(customerId)}`, undefined, o),
  invoices: (customerId: string, o?: RequestOptions) =>
    request<Page<Invoice>>("GET", `/customers/${id(customerId)}/invoices`, undefined, o),
  diagnostics: (customerId: string, deviceId: string, o?: RequestOptions) =>
    request<DiagnosticsResult>("POST", `/customers/${id(customerId)}/devices/${id(deviceId)}/diagnostics`, {}, o),
  remoteAction: (customerId: string, deviceId: string, body: RemoteActionRequest, o?: RequestOptions) =>
    request<RemoteActionResult>("POST", `/customers/${id(customerId)}/devices/${id(deviceId)}/actions`, body, o),
  quote: (body: QuoteRequest, o?: RequestOptions) => request<QuoteResult>("POST", "/quotes", body, o),
  requestChange: (body: ChangeRequest, o?: RequestOptions) => request<ChangeDraft>("POST", "/changes", body, o),
  confirmChange: (changeId: string, o?: RequestOptions) =>
    request<Receipt>("POST", `/changes/${id(changeId)}/confirm`, {}, o),
  cases: (status = "pending_l2", o?: RequestOptions) =>
    request<Page<SecondLevelCase>>("GET", `/cases?status=${encodeURIComponent(status)}`, undefined, o),
  case: (caseId: string, o?: RequestOptions) => request<SecondLevelCase>("GET", `/cases/${id(caseId)}`, undefined, o),
  decide: (caseId: string, body: DecisionRequest, o?: RequestOptions) =>
    request<SecondLevelCase>("POST", `/cases/${id(caseId)}/decision`, body, o),
  agents: (o?: RequestOptions) => request<Page<AgentProfile>>("GET", "/agents", undefined, o),
  patchPolicy: (agentId: string, body: AgentPolicyPatch, o?: RequestOptions) =>
    request<AgentProfile>("PATCH", `/agents/${id(agentId)}/policy`, body, o),
  audit: (limit = 50, o?: RequestOptions) =>
    request<Page<AuditEntry>>("GET", `/audit?limit=${clamp(limit, MAX_AUDIT_PAGE_LIMIT)}`, undefined, o),
  verifyAudit: (o?: RequestOptions) => request<AuditVerifyResult>("GET", "/audit/verify", undefined, o),
  runScenario: (scenario: Scenario, o?: RequestOptions) =>
    request<CallLabRunResult>("POST", "/calllab/runs", { scenario }, o),
};

/** The reduced Prometheus summary of wallboard-api. */
export async function monitoringStatus(signal?: AbortSignal): Promise<MonitoringStatus | null> {
  try {
    const init: RequestInit = { cache: "no-store" };
    if (signal) init.signal = signal;
    const response = await fetch("/api/v1/monitoring/status", init);
    if (!response.ok) return null;
    const body = (await response.json()) as Partial<MonitoringStatus>;
    if (typeof body.configured !== "boolean") return null;
    return {
      configured: body.configured,
      targets: { up: body.targets?.up ?? 0, down: body.targets?.down ?? 0 },
      alerts: Array.isArray(body.alerts) ? body.alerts : [],
    };
  } catch {
    return null;
  }
}
