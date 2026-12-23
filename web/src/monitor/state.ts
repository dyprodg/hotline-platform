// Live Ops state: a pure reducer over the ops stream (snapshot + deltas).
import type { Agent, DeltaBatch, Interaction, OpsEvent, QueueStats, Snapshot } from "../api/ops.ts";
import type { QueueKPI, Site } from "../api/v4.ts";

export interface Alert {
  id: string;
  why: string;
  active: boolean;
}

export interface Recent {
  id: string;
  kind: "ended" | "abandoned" | "wrapup";
  vq: string;
  text: string;
}

export interface MonState {
  seq: number;
  agents: Record<string, Agent>;
  interactions: Record<string, Interaction>;
  queues: Record<string, QueueStats>;
  sites: Site[];
  kpis: QueueKPI[];
  agentSites: Record<string, string>;
  alerts: Record<string, Alert>;
  recent: Recent[];
}

export const EMPTY: MonState = { seq: 0, agents: {}, interactions: {}, queues: {}, sites: [], kpis: [], agentSites: {}, alerts: {}, recent: [] };

const MAX_RECENT = 20;
const live = (ix: Interaction) => ix.state !== "ended" && ix.state !== "abandoned";

/** A full snapshot replaces the state; sites and KPIs survive when absent. */
export function fromSnapshot(prev: MonState, snap: Snapshot & { sites?: Site[]; queue_kpis?: QueueKPI[]; agent_sites?: Record<string, string> }): MonState {
  const agents: Record<string, Agent> = {};
  for (const a of snap.agents) agents[a.id] = a;
  const interactions: Record<string, Interaction> = {};
  for (const ix of snap.interactions) if (live(ix)) interactions[ix.id] = ix;
  const queues: Record<string, QueueStats> = {};
  for (const q of snap.queues) queues[q.vq] = q;
  return {
    ...prev,
    seq: snap.seq,
    agents,
    interactions,
    queues,
    sites: snap.sites ?? prev.sites,
    kpis: snap.queue_kpis ?? prev.kpis,
    agentSites: snap.agent_sites ?? prev.agentSites,
  };
}

function pushRecent(list: Recent[], r: Recent): Recent[] {
  return [r, ...list].slice(0, MAX_RECENT);
}

function apply(s: MonState, ev: OpsEvent): MonState {
  const id = ev.id ?? "";
  switch (ev.k) {
    case "agent.state_changed": {
      const a = s.agents[id];
      if (!a) return s;
      return {
        ...s,
        agents: { ...s.agents, [id]: { ...a, presence: ev.presence ?? a.presence, routing: ev.routing ?? a.routing, since: ev.since ?? a.since } },
      };
    }
    case "interaction.created":
    case "interaction.queued": {
      const prev = s.interactions[id];
      const ix: Interaction = {
        id,
        channel: ev.ch ?? prev?.channel ?? "voice",
        customer_id: ev.cust ?? prev?.customer_id ?? "",
        language: ev.lang ?? prev?.language ?? "",
        vq_id: ev.vq ?? prev?.vq_id ?? "",
        state: "queued",
        base_priority: ev.prio ?? prev?.base_priority ?? 0,
        ring: prev?.ring ?? 1,
        enqueued_at: prev?.enqueued_at ?? new Date().toISOString(),
        mood: prev?.mood ?? 0,
      };
      if (prev?.attributes) ix.attributes = prev.attributes;
      return { ...s, interactions: { ...s.interactions, [id]: ix } };
    }
    case "interaction.ring_changed": {
      const ix = s.interactions[id];
      return ix ? { ...s, interactions: { ...s.interactions, [id]: { ...ix, ring: ev.ring ?? ix.ring } } } : s;
    }
    case "interaction.assigned":
    case "interaction.answered": {
      const ix = s.interactions[id];
      const agentId = ev.agent ?? ix?.agent_id;
      const next = { ...s };
      if (ix) {
        const upd: Interaction = { ...ix, state: ev.k === "interaction.answered" ? "connected" : "alerting" };
        if (agentId) upd.agent_id = agentId;
        if (ev.ring) upd.ring = ev.ring;
        next.interactions = { ...s.interactions, [id]: upd };
      }
      const a = agentId ? s.agents[agentId] : undefined;
      if (a && !a.interactions.includes(id)) {
        next.agents = { ...s.agents, [a.id]: { ...a, interactions: [...a.interactions, id] } };
      }
      return next;
    }
    case "interaction.ended":
    case "interaction.abandoned": {
      const ix = s.interactions[id];
      const interactions = { ...s.interactions };
      delete interactions[id];
      const agentId = ev.agent ?? ix?.agent_id;
      const agents = { ...s.agents };
      const a = agentId ? agents[agentId] : undefined;
      if (a) agents[a.id] = { ...a, interactions: a.interactions.filter((x) => x !== id) };
      const abandoned = ev.k === "interaction.abandoned";
      const text = abandoned ? `abandoned after ${Math.round((ev.waited_ms ?? 0) / 1000)} s` : `ended${ev.why ? ` (${ev.why})` : ""}`;
      return {
        ...s,
        interactions,
        agents,
        recent: pushRecent(s.recent, { id, kind: abandoned ? "abandoned" : "ended", vq: ev.vq ?? ix?.vq_id ?? "", text }),
      };
    }
    case "call.wrapup":
      return { ...s, recent: pushRecent(s.recent, { id, kind: "wrapup", vq: ev.vq ?? "", text: `wrap-up ${ev.why ?? ""}` }) };
    case "queue.stats": {
      const vq = ev.vq ?? "";
      const q: QueueStats = s.queues[vq] ?? { vq, waiting: 0, longest_wait_ms: 0, sl_pct: 100, heat: 0, active_agents: 0, idle_agents: 0 };
      return {
        ...s,
        queues: {
          ...s.queues,
          [vq]: {
            ...q,
            waiting: ev.waiting ?? q.waiting,
            longest_wait_ms: ev.longest_wait_ms ?? q.longest_wait_ms,
            sl_pct: ev.sl_pct ?? q.sl_pct,
            heat: ev.heat ?? q.heat,
          },
        },
      };
    }
    case "queue.emergency_changed": {
      const vq = ev.vq ?? "";
      const q = s.queues[vq];
      return q ? { ...s, queues: { ...s.queues, [vq]: { ...q, emergency: Boolean(ev.data?.["active"]) } } } : s;
    }
    case "alert.fired":
    case "alert.resolved": {
      const active = ev.k === "alert.fired";
      const site = typeof ev.data?.["site"] === "string" ? (ev.data["site"] as string) : "";
      const sites = site ? s.sites.map((x) => (x.id === site ? { ...x, up: !active } : x)) : s.sites;
      return { ...s, sites, alerts: { ...s.alerts, [id]: { id, why: ev.why ?? id, active } } };
    }
    default:
      return s;
  }
}

/** Applies one delta batch; batches at or below the current sequence are ignored. */
export function reduce(s: MonState, batch: DeltaBatch): MonState {
  if (batch.seq <= s.seq) return s;
  let next = s;
  for (const ev of batch.ev) next = apply(next, ev);
  return { ...next, seq: batch.seq };
}

/** The site of an agent, from its ID (a-zh-01) or the AI pool. */
export function siteOf(agentId: string, sites?: Record<string, string>): string {
  const known = sites?.[agentId];
  if (known && !agentId.startsWith("ai-")) return known;
  const m = /^a-(zh|be|ge|ti)-/.exec(agentId);
  return m ? `site_${m[1]}` : "ai";
}

/** Which entry channel feeds a queue. */
export function channelOf(vq: string): "voice" | "chat" | "mail" {
  if (vq.includes("WRITTEN")) return "mail";
  if (vq.includes("CHAT")) return "chat";
  return "voice";
}

export function fmtWait(ms: number): string {
  const s = Math.round(ms / 1000);
  return s < 60 ? `${s} s` : `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}
