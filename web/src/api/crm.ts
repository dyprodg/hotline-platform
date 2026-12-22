// Typed client of the telco CRM behind wallboard-api (/api/v1/crm/* is
// crm-service's /v1/*). The types mirror internal/telco/api/types.go one to
// one; that file is the contract, so change both together.
//
// Every figure is synthetic: HelvetiaTel AG does not exist. Money is in
// Rappen (1 CHF = 100 Rappen).
import { type PlatformRole, toLogin, withViewAs } from "../session.ts";

export type { PlatformRole };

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
  | "demo.reset"
  // v3: accounts, the editable catalog, master data, lifecycle and billing.
  | "user.created"
  | "user.updated"
  | "user.password_reset"
  | "user.deleted"
  | "catalog.product_saved"
  | "catalog.product_archived"
  | "catalog.bundle_saved"
  | "catalog.retention_saved"
  | "catalog.price_announced"
  | "customer.created"
  | "customer.updated"
  | "contract.cancellation_scheduled"
  | "contract.retained"
  | "lifecycle.advanced"
  | "invoice.created"
  | "invoice.item_added"
  | "invoice.paid"
  | "invoice.dunning";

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
  street?: string;
  /** Only on the 360° view and master data answers, never on search results. */
  postal_code?: string;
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
  /** Catalog code. */
  code?: string;
  notice_days?: number;
  cancellation_reason?: string;
  cancelled_by?: "customer" | "provider";
  cancelled_at?: string;
  effective_date?: string;
  early_termination_fee_rappen?: number;
  retention_offer_code?: string;
  retention_discount_percent?: number;
  retention_until?: string;
  /** Last day of the fee-free cancellation right of a price announcement. */
  special_cancellation_until?: string;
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
  line_items?: InvoiceLineItem[];
  /** Without VAT; the VAT is contained in amount_rappen. */
  subtotal_rappen?: number;
  vat_rappen?: number;
  dunning_level?: number;
  dunning_fee_rappen?: number;
  /** 27 digits, synthetic. */
  qr_reference?: string;
  creditor_iban?: string;
  paid_at?: string;
  payment_method?: PaymentMethod;
}

/** One position of an invoice; amounts include VAT, a credit is negative. */
export interface InvoiceLineItem {
  description: string;
  quantity: number;
  unit_rappen: number;
  total_rappen?: number;
  /** Basis points: 0, 260 or 810. */
  vat_rate_bps?: number;
}

export const PAYMENT_METHODS = ["qr_bill", "lsv", "card", "twint"] as const;
export type PaymentMethod = (typeof PAYMENT_METHODS)[number];

export const CANCELLATION_MODES = ["ordinary", "extraordinary", "provider_dunning", "provider_fraud"] as const;
export type CancellationMode = (typeof CANCELLATION_MODES)[number];

/** Billing constants (VATRateBps, CreditorIBAN, reminder fees). */
export const VAT_RATE_BPS = 810;
export const CREDITOR_IBAN = "CH00 0070 0110 0061 1600 2";
export const MIN_PASSWORD_LENGTH = 10;

export interface Device {
  id: string;
  customer_id: string;
  kind: string;
  model: string;
  status: string;
  firmware: string;
  last_seen: string;
  contract_id?: string;
}

export interface CustomerOverview {
  customer: Customer;
  contracts: Contract[];
  bundle?: BundleSummary;
  devices: Device[];
  open_cases: SecondLevelCase[];
  invoices: Invoice[];
  /** Fibre availability at the address; set on the answer to an onboarding. */
  coverage?: Coverage;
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

// ------------------------------------------------------------- v3: accounts

export interface UserAccount {
  username: string;
  display_name: string;
  email: string;
  role: PlatformRole;
  active: boolean;
  /** Linked agent profile, for example marco-l2. */
  agent_id?: string;
  created_at: string;
  updated_at: string;
  source: "bootstrap" | "crm";
  has_password: boolean;
}

export interface UserCreateRequest {
  username: string;
  display_name: string;
  email: string;
  role: PlatformRole;
  password: string;
  agent_id?: string;
}

export interface UserPatch {
  display_name?: string;
  email?: string;
  role?: PlatformRole;
  active?: boolean;
  agent_id?: string;
}

// -------------------------------------------------------------- v3: catalog

export const PRODUCT_KINDS = ["mobile", "internet", "tv", "landline", "addon", "hardware"] as const;
export type ProductKind = (typeof PRODUCT_KINDS)[number];

/** A catalog entry; prices are list prices including VAT, in Rappen. */
export interface Product {
  code: string;
  name: string;
  kind: ProductKind;
  /** The contract kind it is booked as (add-ons: their parent). */
  contract_kind: ProductKind | "";
  monthly_rappen: number;
  one_off_rappen: number;
  /** Hardware code that comes with the product. */
  includes?: string;
  description: string;
  min_term_months: number;
  notice_days: number;
  /** False for an archived product. */
  active: boolean;
}

export interface ProductInput {
  code: string;
  name: string;
  kind: ProductKind;
  contract_kind?: ProductKind;
  monthly_rappen: number;
  one_off_rappen?: number;
  includes?: string;
  description: string;
  min_term_months?: number;
  notice_days?: number;
  active?: boolean;
}

/** Absent fields stay as they are; code and kind cannot change. */
export type ProductPatch = Partial<Omit<ProductInput, "code" | "kind">>;

export interface Bundle {
  code: string;
  name: string;
  /** Monthly. */
  discount_rappen: number;
  free_hardware?: string;
  requires: ProductKind[];
  any_of?: ProductKind[];
}

export interface BundlePatch {
  name?: string;
  discount_rappen?: number;
  free_hardware?: string;
  requires?: ProductKind[];
  any_of?: ProductKind[];
}

export interface RetentionOffer {
  code: string;
  name: string;
  discount_percent: number;
  duration_months: number;
  description: string;
  active: boolean;
  one_off_credit_rappen?: number;
  free_hardware?: string;
}

export interface PriceAnnouncement {
  id: string;
  product_code: string;
  old_monthly_rappen: number;
  new_monthly_rappen: number;
  effective_date: string;
  special_cancellation_until: string;
  affected_customers: number;
  announced_at: string;
}

export interface PriceAnnouncementRequest {
  product_code: string;
  new_monthly_rappen: number;
  effective_date?: string;
  special_cancellation_until?: string;
}

export interface CatalogView {
  products: Product[];
  bundles: Bundle[];
  family_discount_percent: number;
  retention_offers: RetentionOffer[];
  price_announcements: PriceAnnouncement[];
}

// ------------------------------------------- v3: customers, lifecycle, billing

/** Fibre availability at a Swiss postcode. */
export interface Coverage {
  postal_code: string;
  city: string;
  fiber_10g: boolean;
  fiber_1g: boolean;
  home_5g: boolean;
  max_down_mbit: number;
  recommended_product: string;
  note: string;
}

export interface CustomerCreateRequest {
  name: string;
  segment: string;
  language: string;
  street: string;
  postal_code: string;
  city: string;
  /** YYYY-MM-DD */
  birth_date: string;
  phone?: string;
  email?: string;
  /** Catalog codes. */
  products: string[];
}

export interface CustomerPatch {
  name?: string;
  email?: string;
  phone?: string;
  language?: string;
  segment?: string;
  street?: string;
  postal_code?: string;
  city?: string;
  status?: string;
}

export interface CustomerUpdateResult {
  customer: Customer;
  coverage: Coverage;
  /** Set when the internet product does not reach the new address. */
  move_warning?: string;
}

export interface CancellationRequest {
  mode: CancellationMode;
  reason: string;
  verification_id?: string;
}

export interface RetentionRequest {
  offer_code: string;
  reason: string;
  verification_id?: string;
}

export interface PendingCancellation {
  customer_id: string;
  customer_name: string;
  contract_id: string;
  product: string;
  status: string;
  effective_date: string;
  cancelled_by?: string;
  cancellation_reason?: string;
  early_termination_fee_rappen?: number;
  days_left: number;
}

export interface LifecycleStatus {
  /** The business date the ticker has reached. */
  lifecycle_date: string;
  pending_cancellations: PendingCancellation[];
  terminated_count: number;
  suspended_customers_count: number;
  dunning_invoices_count: number;
}

export interface LifecycleAdvanceResult {
  lifecycle_date: string;
  terminated_contracts: Contract[];
  deprovisioned_devices: Device[];
  generated_invoices: Invoice[];
}

export interface InvoiceCreateRequest {
  /** YYYY-MM */
  period: string;
  /** YYYY-MM-DD */
  due_date: string;
  line_items: InvoiceLineItem[];
}

export interface PaymentRequest {
  method: PaymentMethod;
  reference?: string;
}

export interface TimelineEvent {
  /** Journal sequence; 0 for history older than the journal. */
  seq: number;
  ts: string;
  kind: EventKind;
  actor: string;
  via?: string;
  summary: string;
}

// The 19 MCP tools (internal/telco/api/tools.go), in tools/list order.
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
  "list_catalog",
  "check_fiber_availability",
  "get_customer_timeline",
  "schedule_cancellation",
  "apply_retention_offer",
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
  "list_catalog",
  "check_fiber_availability",
  "get_customer_timeline",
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
      if (error.message.startsWith(ROLE_NEEDED)) {
        return `Your platform role may not do this. It needs ${error.message.slice(ROLE_NEEDED.length)}.`;
      }
      return `The persona you act as is not allowed to do this${said(error) ? `: ${error.message}` : ""}.`;
    case "verification_required":
      return "Verify the caller's identity first.";
    case "not_found":
      return "Not found.";
    case "rate_limited":
      return "Too many changes in a short time. Wait a moment.";
    case "conflict":
      return said(error) ? sentence(error.message) : "Someone changed this meanwhile. Reload and try again.";
    default:
      break;
  }
  if (error.status === 503 || error.status === 502) return "The CRM is not connected on this server.";
  return said(error) ? sentence(error.message) : "Something went wrong. Please try again.";
}

const ROLE_NEEDED = "this needs the role ";

/** Whether the server gave one of its own fixed sentences. */
const said = (error: ApiError) => error.message !== "" && !error.message.startsWith("HTTP ");

const sentence = (text: string) => text.charAt(0).toUpperCase() + text.slice(1) + (/[.!?]$/.test(text) ? "" : ".");

function isErrorBody(value: unknown): value is { error: string; code?: ErrorCode } {
  return typeof value === "object" && value !== null && typeof (value as { error?: unknown }).error === "string";
}

type Method = "GET" | "POST" | "PATCH" | "PUT" | "DELETE";

export interface RequestOptions {
  signal?: AbortSignal;
  /** For tests: the fetch to use. */
  fetcher?: typeof fetch;
  /** For tests: what to do on 401. */
  onUnauthorized?: () => void;
}

/** One call. Throws ApiError; on 401 the browser goes to the login. */
export async function request<T>(method: Method, path: string, body?: unknown, options: RequestOptions = {}): Promise<T> {
  const headers = withViewAs({ Accept: "application/json" });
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

  // v3: accounts (administrators only).
  listUsers: (o?: RequestOptions) => request<Page<UserAccount>>("GET", "/users", undefined, o),
  createUser: (body: UserCreateRequest, o?: RequestOptions) => request<UserAccount>("POST", "/users", body, o),
  patchUser: (username: string, body: UserPatch, o?: RequestOptions) =>
    request<UserAccount>("PATCH", `/users/${id(username)}`, body, o),
  resetPassword: (username: string, password: string, o?: RequestOptions) =>
    request<UserAccount>("POST", `/users/${id(username)}/password`, { password }, o),
  deleteUser: (username: string, o?: RequestOptions) => request<UserAccount>("DELETE", `/users/${id(username)}`, undefined, o),

  // v3: the editable catalog (product management).
  catalog: (o?: RequestOptions) => request<CatalogView>("GET", "/catalog", undefined, o),
  createProduct: (body: ProductInput, o?: RequestOptions) => request<Product>("POST", "/catalog/products", body, o),
  patchProduct: (code: string, body: ProductPatch, o?: RequestOptions) =>
    request<Product>("PATCH", `/catalog/products/${id(code)}`, body, o),
  archiveProduct: (code: string, o?: RequestOptions) =>
    request<Product>("DELETE", `/catalog/products/${id(code)}`, undefined, o),
  patchBundle: (code: string, body: BundlePatch, o?: RequestOptions) =>
    request<Bundle>("PATCH", `/catalog/bundles/${id(code)}`, body, o),
  saveRetentionOffer: (body: RetentionOffer, o?: RequestOptions) =>
    request<RetentionOffer>("POST", "/catalog/retention-offers", body, o),
  deleteRetentionOffer: (code: string, o?: RequestOptions) =>
    request<RetentionOffer>("DELETE", `/catalog/retention-offers/${id(code)}`, undefined, o),
  announcePrice: (body: PriceAnnouncementRequest, o?: RequestOptions) =>
    request<PriceAnnouncement>("POST", "/catalog/price-announcement", body, o),

  // v3: coverage, onboarding, master data and the customer's history.
  coverage: (postalCode: string, o?: RequestOptions) =>
    request<Coverage>("GET", `/coverage?postal_code=${encodeURIComponent(postalCode)}`, undefined, o),
  createCustomer: (body: CustomerCreateRequest, o?: RequestOptions) =>
    request<CustomerOverview>("POST", "/customers", body, o),
  patchCustomer: (customerId: string, body: CustomerPatch, o?: RequestOptions) =>
    request<CustomerUpdateResult>("PATCH", `/customers/${id(customerId)}`, body, o),
  timeline: (customerId: string, order: "asc" | "desc" = "desc", o?: RequestOptions) =>
    request<Page<TimelineEvent>>("GET", `/customers/${id(customerId)}/timeline?order=${order}`, undefined, o),

  // v3: the contract lifecycle.
  cancelContract: (customerId: string, contractId: string, body: CancellationRequest, o?: RequestOptions) =>
    request<Contract>("POST", `/customers/${id(customerId)}/contracts/${id(contractId)}/cancel`, body, o),
  retainContract: (customerId: string, contractId: string, body: RetentionRequest, o?: RequestOptions) =>
    request<Contract>("POST", `/customers/${id(customerId)}/contracts/${id(contractId)}/retain`, body, o),
  lifecycleStatus: (o?: RequestOptions) => request<LifecycleStatus>("GET", "/lifecycle/status", undefined, o),
  advanceLifecycle: (days: number, o?: RequestOptions) =>
    request<LifecycleAdvanceResult>("POST", "/lifecycle/advance", { days }, o),

  // v3: billing.
  createInvoice: (customerId: string, body: InvoiceCreateRequest, o?: RequestOptions) =>
    request<Invoice>("POST", `/customers/${id(customerId)}/invoices`, body, o),
  addInvoiceItem: (customerId: string, invoiceId: string, body: InvoiceLineItem, o?: RequestOptions) =>
    request<Invoice>("POST", `/customers/${id(customerId)}/invoices/${id(invoiceId)}/items`, body, o),
  payInvoice: (customerId: string, invoiceId: string, body: PaymentRequest, o?: RequestOptions) =>
    request<Invoice>("POST", `/customers/${id(customerId)}/invoices/${id(invoiceId)}/pay`, body, o),
  dunInvoice: (customerId: string, invoiceId: string, reason = "", o?: RequestOptions) =>
    request<Invoice>("POST", `/customers/${id(customerId)}/invoices/${id(invoiceId)}/dunning`, reason ? { reason } : {}, o),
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
