// Typed client contracts for the v4 live ops stream and ACD API behind
// wallboard-api (/api/v1/crm/v1/ops/* -> crm-service /v1/ops/*).
// Mirrors internal/ops/api one to one; keep both files in sync.

export const OPS_SCHEMA_VERSION = "ops.v1" as const;

export const OPS_MOCK_HOST = "mock.hotline.internal" as const;

export type OpsTopic =
  | "agents"
  | "queues"
  | "interactions"
  | "adherence"
  | "alerts"
  | "integrations"
  | "ops";

export type OpsEventKind =
  | "interaction.created"
  | "interaction.queued"
  | "interaction.ring_changed"
  | "interaction.assigned"
  | "interaction.answered"
  | "interaction.transferred"
  | "interaction.abandoned"
  | "interaction.callback_scheduled"
  | "interaction.ended"
  | "call.wrapup"
  | "agent.state_changed"
  | "agent.queue_membership_changed"
  | "agent.skill_changed"
  | "queue.stats"
  | "queue.sla_breach"
  | "queue.emergency_changed"
  | "adherence.exception"
  | "adherence.excused"
  | "supervision.started"
  | "supervision.stopped"
  | "command.applied"
  | "alert.fired"
  | "alert.resolved"
  | "config.published"
  | "case.escalated"
  | "integration.action_executed"
  | "webhook.delivery_failed"
  | "webhook.dead_lettered";

export type Presence =
  | "OFFLINE"
  | "AVAILABLE"
  | "ON_QUEUE"
  | "BREAK"
  | "MEAL"
  | "TRAINING"
  | "MEETING"
  | "OFF_QUEUE";

export type RoutingStatus =
  | "OFF_QUEUE"
  | "IDLE"
  | "ALERTING"
  | "INTERACTING"
  | "ACW"
  | "NOT_RESPONDING";

export type AgentKind = "human" | "ai";

export type Channel = "voice" | "chat" | "mail" | "portal";

export type InteractionState =
  | "flow"
  | "queued"
  | "alerting"
  | "connected"
  | "acw"
  | "callback_pending"
  | "ended"
  | "abandoned";

export type RoutingMethod =
  | "all_skills_matching"
  | "best_available"
  | "ring_routing"
  | "predictive"
  | "preferred_agent";

export type CommandType =
  | "agent.set_presence"
  | "agent.force_logoff"
  | "agent.queue_assign"
  | "agent.queue_remove"
  | "agent.set_proficiency"
  | "interaction.transfer"
  | "interaction.set_priority"
  | "interaction.end"
  | "supervision.start"
  | "supervision.stop"
  | "queue.set_emergency";

export interface Agent {
  id: string;
  name: string;
  team_id: string;
  kind: AgentKind;
  presence: Presence;
  routing: RoutingStatus;
  since: string;
  queues: string[];
  skills: Record<string, number>;
  capacity: Record<string, number>;
  interactions: string[];
  last_acd_end: string;
}

export interface Decision {
  t: string;
  ring: number;
  agent_id?: string;
  score?: number;
  accepted: boolean;
  reason: string;
}

export interface Interaction {
  id: string;
  channel: Channel;
  customer_id: string;
  language: string;
  vq_id: string;
  state: InteractionState;
  base_priority: number;
  ring: number;
  enqueued_at: string;
  agent_id?: string;
  flow_id?: string;
  flow_version?: number;
  attributes?: Record<string, string>;
  mood: number;
  trace?: Decision[];
}

export interface Command {
  type: CommandType;
  agent_ids?: string[];
  interaction_id?: string;
  args?: Record<string, unknown>;
  reason?: string;
  idempotency_key?: string;
  dry_run?: boolean;
}

export interface Rejection {
  id: string;
  code: string;
  message: string;
}

export interface QueueImpact {
  vq_id: string;
  before_sl_pct: number;
  after_sl_pct: number;
  delta_sl_pct: number;
  before_ewt_sec: number;
  after_ewt_sec: number;
}

export interface Impact {
  queues: QueueImpact[];
}

export interface CommandResult {
  id: string;
  applied: string[];
  rejected?: Rejection[];
  impact?: Impact;
  audit_seq: number;
}

export interface QueueStats {
  vq: string;
  waiting: number;
  longest_wait_ms: number;
  sl_pct: number;
  heat: number;
  active_agents: number;
  idle_agents: number;
  emergency?: boolean;
}

export interface OpsEvent {
  k: OpsEventKind;
  id?: string;
  vq?: string;
  ch?: Channel;
  prio?: number;
  cust?: string;
  lang?: string;
  agent?: string;
  ring?: number;
  waited_ms?: number;
  why?: string;
  presence?: Presence;
  routing?: RoutingStatus;
  since?: string;
  waiting?: number;
  longest_wait_ms?: number;
  sl_pct?: number;
  heat?: number;
  data?: Record<string, unknown>;
}

export interface DeltaBatch {
  seq: number;
  t: string;
  ev: OpsEvent[];
}

export interface StreamHello {
  schema: string;
  seq: number;
  server_time: string;
  sim_time: string;
  speed: number;
}

export interface Snapshot {
  seq: number;
  server_time: string;
  sim_time: string;
  agents: Agent[];
  interactions: Interaction[];
  queues: QueueStats[];
}

export interface OpsStreamOptions {
  /** Base stream URL. Defaults to `/api/v1/crm/v1/ops/stream`. */
  url?: string;
  /** Optional topic filter list. Omit for all topics. */
  topics?: OpsTopic[];
  onHello?: (hello: StreamHello) => void;
  onSnapshot?: (snapshot: Snapshot) => void;
  onDelta?: (batch: DeltaBatch) => void;
  onOpen?: () => void;
  onError?: (err: Event) => void;
}

export interface OpsStreamHandle {
  close: () => void;
}

/**
 * Connects to the v4 live ops SSE stream.
 *
 * This is the Wave E0 client helper stub wired to browser `EventSource`.
 * Wave E2 will attach state reducers and reconnect backoff on top of it.
 */
export function connectOpsStream(options: OpsStreamOptions): OpsStreamHandle {
  const baseUrl = options.url ?? "/api/v1/crm/v1/ops/stream";
  const params = new URLSearchParams();
  if (options.topics && options.topics.length > 0) {
    params.set("topics", options.topics.join(","));
  }
  const query = params.toString();
  const fullUrl = query ? `${baseUrl}?${query}` : baseUrl;

  const source = new EventSource(fullUrl);

  if (options.onOpen) {
    source.addEventListener("open", () => options.onOpen?.());
  }
  if (options.onHello) {
    source.addEventListener("hello", (ev: MessageEvent<string>) => {
      options.onHello?.(JSON.parse(ev.data) as StreamHello);
    });
  }
  if (options.onSnapshot) {
    source.addEventListener("snapshot", (ev: MessageEvent<string>) => {
      options.onSnapshot?.(JSON.parse(ev.data) as Snapshot);
    });
  }
  if (options.onDelta) {
    source.addEventListener("delta", (ev: MessageEvent<string>) => {
      options.onDelta?.(JSON.parse(ev.data) as DeltaBatch);
    });
  }
  if (options.onError) {
    source.addEventListener("error", (ev: Event) => options.onError?.(ev));
  }

  return {
    close: () => source.close(),
  };
}
