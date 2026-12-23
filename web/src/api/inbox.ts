// Typed client for the omnichannel written inbox (/api/v1/crm/tickets/*) and
// the My HelvetiaTel customer self-service portal (/api/v1/crm/portal/*).
// Types mirror internal/omni/inbox.go, internal/omni/triage.go and
// internal/app/crm/inbox.go one to one.
import {
  type CustomerOverview,
  type RemoteAction,
  type RemoteActionResult,
  request,
  type RequestOptions,
} from "./crm.ts";

export type Channel = "email" | "app_chat" | "web_form" | "registered_letter";
export type PortalChannel = "web_form" | "app_chat" | "registered_letter";

export const CHANNELS: readonly Channel[] = ["email", "app_chat", "web_form", "registered_letter"];

export type Category = "cancellation" | "billing" | "technical" | "move" | "complaint" | "general";

export const CATEGORIES: readonly Category[] = ["cancellation", "billing", "technical", "move", "complaint", "general"];

export type TicketStatus = "new" | "assigned" | "waiting_customer" | "escalated_l2" | "resolved";

export const TICKET_STATUSES: readonly TicketStatus[] = [
  "new",
  "assigned",
  "waiting_customer",
  "escalated_l2",
  "resolved",
];

export type Priority = "normal" | "high" | "vip";
export const PRIORITIES: readonly Priority[] = ["vip", "high", "normal"];

export type Sender = "customer" | "agent" | "system" | "internal_note";
export type Sentiment = "positive" | "neutral" | "frustrated" | "angry";
export const SENTIMENTS: readonly Sentiment[] = ["angry", "frustrated", "neutral", "positive"];

export type ActionKind =
  | "schedule_cancellation"
  | "apply_retention"
  | "credit_draft"
  | "run_diagnostics"
  | "address_move"
  | "escalate_l2"
  | "none";

export interface SuggestedAction {
  kind: ActionKind;
  label: string;
  params: Record<string, string>;
}

export interface AITriage {
  detected_intent: string;
  detected_language: string;
  sentiment: Sentiment;
  confidence: number;
  extracted_refs: string[];
  summary: string;
  suggested_reply: string;
  suggested_action: SuggestedAction;
  category: Category;
}

export interface TicketMessage {
  id: string;
  sender: Sender;
  author_name: string;
  body: string;
  created_at: string;
}

export interface Ticket {
  id: string;
  customer_id: string;
  customer_name: string;
  segment: string;
  channel: Channel;
  language: string;
  subject: string;
  category: Category;
  priority: Priority;
  vq: string;
  assigned_agent: string;
  status: TicketStatus;
  sla_target_hours: number;
  sla_due_at: string;
  created_at: string;
  updated_at: string;
  messages: TicketMessage[];
  triage: AITriage;
  linked_case_id: string;
}

export interface InboxStats {
  total: number;
  open: number;
  by_status: Partial<Record<TicketStatus, number>>;
  by_channel: Partial<Record<Channel, number>>;
  by_category: Partial<Record<Category, number>>;
  by_priority: Partial<Record<Priority, number>>;
  by_language: Record<string, number>;
  sla_breached: number;
  sla_at_risk: number;
  avg_confidence: number;
  unassigned_backlog: number;
  generated_at: string;
}

export interface TicketListResponse {
  items: Ticket[];
  stats: InboxStats;
}

export interface TicketFilter {
  status?: TicketStatus | "" | undefined;
  channel?: Channel | "" | undefined;
  category?: Category | "" | undefined;
  priority?: Priority | "" | undefined;
  customer_id?: string | undefined;
  assigned_agent?: string | undefined;
  q?: string | undefined;
}

export interface CreateTicketRequest {
  customer_id?: string;
  customer_name?: string;
  segment?: string;
  channel: Channel;
  language?: string;
  subject: string;
  body: string;
}

export interface ReplyRequest {
  agent_id?: string;
  author_name?: string;
  body: string;
  internal_note?: boolean;
  status?: TicketStatus;
}

export interface UpdateStatusRequest {
  status: TicketStatus;
  linked_case_id?: string;
}

export interface PortalCustomerBundle {
  overview: CustomerOverview;
  tickets: Ticket[];
}

export interface PortalSubmitRequest {
  channel: PortalChannel;
  category?: Category;
  subject: string;
  body: string;
  language?: string;
}

export interface PortalSelfServiceActionRequest {
  device_id: string;
  action: RemoteAction;
}

// L1 auto-resolve (Decision Preview + Accept / Deny).
export type AutoResolveTier = "private" | "business" | "vip";
export type AutoResolveTemper = "calm_standard" | "sla_focused" | "proactive_warm";
export type AutoResolveVerdict = "auto_resolve_l1" | "escalate_l2";
export type AutoResolveAction = "resolve_with_reply" | "credit_and_resolve" | "escalate_l2";
export type AutoResolveRisk = "low" | "medium" | "high";
export type AutoResolveMode = "simulated" | "live_llm";
export type AutoResolveStatus = "pending" | "executing" | "accepted" | "denied" | "superseded";

export interface AutoResolvePreview {
  id: string;
  ticket_id: string;
  customer_id: string;
  segment: string;
  tier: AutoResolveTier;
  tier_label: string;
  tier_cap_rappen: number;
  temper: AutoResolveTemper;
  mode: AutoResolveMode;
  model: string;
  gate_reason: string;
  gate_message: string;
  cost_micro_chf: number;
  summary: string;
  intent: string;
  category: Category;
  sentiment: Sentiment;
  language: string;
  confidence: number;
  min_confidence: number;
  risk: AutoResolveRisk;
  verdict: AutoResolveVerdict;
  action: AutoResolveAction;
  requested_credit_rappen: number;
  proposed_credit_rappen: number;
  proposed_reply: string;
  reasons: string[];
  status: AutoResolveStatus;
  created_at: string;
  expires_at: string;
  decided_by?: string;
  decision_reason?: string;
  decided_at?: string;
  audit_seq?: number;
  audit_hash?: string;
}

export interface AutoResolveDecisionRequest {
  decision: "accept" | "deny";
  reason?: string;
  preview_id?: string;
}

export interface AutoResolveDecisionResponse {
  preview: AutoResolvePreview;
  ticket: Ticket;
  audit: { seq: number; ts: string; actor: string; kind: string; hash: string; prev: string };
}

const enc = (value: string) => encodeURIComponent(value);

function ticketQuery(filter: TicketFilter = {}): string {
  const params = new URLSearchParams();
  if (filter.status) params.set("status", filter.status);
  if (filter.channel) params.set("channel", filter.channel);
  if (filter.category) params.set("category", filter.category);
  if (filter.priority) params.set("priority", filter.priority);
  if (filter.customer_id) params.set("customer_id", filter.customer_id);
  if (filter.assigned_agent) params.set("assigned_agent", filter.assigned_agent);
  if (filter.q && filter.q.trim()) params.set("q", filter.q.trim());
  const qs = params.toString();
  return qs ? `?${qs}` : "";
}

export const inboxApi = {
  list: (filter?: TicketFilter, o?: RequestOptions) =>
    request<TicketListResponse>("GET", `/tickets${ticketQuery(filter)}`, undefined, o),
  stats: (o?: RequestOptions) => request<InboxStats>("GET", "/tickets/stats", undefined, o),
  get: (ticketId: string, o?: RequestOptions) => request<Ticket>("GET", `/tickets/${enc(ticketId)}`, undefined, o),
  create: (body: CreateTicketRequest, o?: RequestOptions) => request<Ticket>("POST", "/tickets", body, o),
  reply: (ticketId: string, body: ReplyRequest, o?: RequestOptions) =>
    request<Ticket>("POST", `/tickets/${enc(ticketId)}/reply`, body, o),
  assign: (ticketId: string, agentId?: string, o?: RequestOptions) =>
    request<Ticket>("POST", `/tickets/${enc(ticketId)}/assign`, agentId ? { agent_id: agentId } : {}, o),
  updateStatus: (ticketId: string, body: UpdateStatusRequest, o?: RequestOptions) =>
    request<Ticket>("PATCH", `/tickets/${enc(ticketId)}/status`, body, o),
  generate: (count = 3, o?: RequestOptions) =>
    request<TicketListResponse>("POST", "/tickets/generate", { count }, o),
  autoResolvePreview: (ticketId: string, o?: RequestOptions) =>
    request<AutoResolvePreview>("POST", `/tickets/${enc(ticketId)}/auto-resolve/preview`, {}, o),
  autoResolveDecision: (ticketId: string, body: AutoResolveDecisionRequest, o?: RequestOptions) =>
    request<AutoResolveDecisionResponse>("POST", `/tickets/${enc(ticketId)}/auto-resolve/decision`, body, o),
};

export const portalApi = {
  customer: (customerId: string, o?: RequestOptions) =>
    request<PortalCustomerBundle>("GET", `/portal/customers/${enc(customerId)}`, undefined, o),
  submit: (customerId: string, body: PortalSubmitRequest, o?: RequestOptions) =>
    request<Ticket>("POST", `/portal/customers/${enc(customerId)}/submit`, body, o),
  selfServiceAction: (customerId: string, body: PortalSelfServiceActionRequest, o?: RequestOptions) =>
    request<RemoteActionResult>("POST", `/portal/customers/${enc(customerId)}/self-service-action`, body, o),
};
