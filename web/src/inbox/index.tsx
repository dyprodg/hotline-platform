// /inbox: Genesys Omnichannel Written Inbox (VQ_WRITTEN_INBOX).
// 3-pane Swiss Precision Editorial agent workspace with live SLA countdowns,
// multilingual AI triage, 1-click reply drafts, 1-click CRM actions and live
// embedded Customer Mini-360.
import "./inbox.css";

import { useEffect, useMemo, useRef, useState } from "preact/hooks";

import { type AgentProfile, crm, type CustomerOverview, type DiagnosticsResult } from "../api/crm.ts";
import {
  CHANNELS,
  type Channel,
  inboxApi,
  type InboxStats,
  PRIORITIES,
  type Priority,
  SENTIMENTS,
  type Sentiment,
  type Ticket,
  TICKET_STATUSES,
  type TicketStatus,
} from "../api/inbox.ts";
import { formatCHF, formatCount, formatDuration, formatMoment } from "../format.ts";
import { follow, setQuery } from "../nav.ts";
import { loadAgents, usePersona } from "../persona.tsx";
import { Chip, ErrorNote, humanize, Icon, PageHead, type Tone, toneOf, useLoad } from "../workspace/ui.tsx";
import { AutoResolveCard } from "./autoresolve.tsx";

const TICKET_ID_RE = /^TKT-\d{1,8}$/;
const CUSTOMER_ID_RE = /^C-\d{3,6}$/;

const CHANNEL_LABELS: Record<Channel, string> = {
  email: "Email",
  app_chat: "App Chat",
  web_form: "Web Form",
  registered_letter: "Registered Letter",
};

const CHANNEL_SHORT: Record<Channel, string> = {
  email: "Email",
  app_chat: "App Chat",
  web_form: "Web Form",
  registered_letter: "Reg. Letter",
};

const STATUS_LABELS: Record<TicketStatus, string> = {
  new: "New",
  assigned: "Assigned",
  waiting_customer: "Waiting",
  escalated_l2: "Escalated L2",
  resolved: "Resolved",
};

const PRIORITY_LABELS: Record<Priority, string> = {
  vip: "VIP",
  high: "High",
  normal: "Normal",
};

const SENTIMENT_LABELS: Record<Sentiment, string> = {
  angry: "Angry",
  frustrated: "Frustrated",
  neutral: "Neutral",
  positive: "Positive",
};

const FALLBACK_AGENTS: { id: string; label: string }[] = [
  { id: "lea-l1", label: "Lea Muster (L1)" },
  { id: "marco-l2", label: "Marco Beispiel (L2)" },
  { id: "sara-sup", label: "Sara Exempel (Sup)" },
];

export interface SLAState {
  label: string;
  state: "breached" | "risk" | "ok" | "paused";
}

/** Formats the SLA countdown for a ticket against `now` (epoch ms). */
export function formatTicketSLA(ticket: Pick<Ticket, "status" | "sla_due_at" | "sla_target_hours">, now: number): SLAState {
  if (ticket.status === "resolved") return { label: "Resolved", state: "paused" };
  if (ticket.status === "waiting_customer") return { label: "Waiting on customer", state: "paused" };
  const due = Date.parse(ticket.sla_due_at);
  if (!Number.isFinite(due)) return { label: "–", state: "paused" };
  const left = due - now;
  if (left < 0) return { label: `SLA Breached · ${formatDuration(-left)}`, state: "breached" };
  const windowMs = (ticket.sla_target_hours || 24) * 3_600_000;
  if (left <= windowMs / 4) return { label: `${formatDuration(left)} left`, state: "risk" };
  return { label: `${formatDuration(left)} left`, state: "ok" };
}

export function sentimentTone(sentiment: Sentiment): Tone {
  switch (sentiment) {
    case "angry":
      return "bad";
    case "frustrated":
      return "warn";
    case "positive":
      return "good";
    default:
      return "neutral";
  }
}

export function ticketStatusTone(status: TicketStatus): Tone {
  switch (status) {
    case "resolved":
      return "good";
    case "escalated_l2":
      return "bad";
    case "new":
    case "waiting_customer":
      return "warn";
    default:
      return "neutral";
  }
}

function initialTicketParam(): string {
  const id = new URLSearchParams(location.search).get("ticket") ?? "";
  return TICKET_ID_RE.test(id) ? id : "";
}

function useNow(everyMs = 30_000): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), everyMs);
    return () => clearInterval(timer);
  }, [everyMs]);
  return now;
}

export function Page() {
  const persona = usePersona();
  const now = useNow();

  const [channel, setChannel] = useState<Channel | "">("");
  const [status, setStatus] = useState<TicketStatus | "">("");
  const [priority, setPriority] = useState<Priority | "">("");
  const [sentiment, setSentiment] = useState<Sentiment | "">("");
  const [searchInput, setSearchInput] = useState("");
  const [query, setQueryText] = useState("");
  const [selectedId, setSelectedId] = useState<string>(initialTicketParam);
  const [overrides, setOverrides] = useState<Record<string, Ticket>>({});
  const [statsOverride, setStatsOverride] = useState<InboxStats | null>(null);
  const [toast, setToast] = useState<string | null>(null);
  const [actionError, setActionError] = useState<unknown>(null);
  const [generating, setGenerating] = useState(false);
  const [agents, setAgents] = useState<AgentProfile[]>([]);

  useEffect(() => {
    const timer = setTimeout(() => setQueryText(searchInput.trim()), 180);
    return () => clearTimeout(timer);
  }, [searchInput]);

  useEffect(() => {
    let live = true;
    loadAgents().then(
      (list) => live && setAgents(list),
      () => {},
    );
    return () => {
      live = false;
    };
  }, []);

  const listState = useLoad(
    (signal) =>
      inboxApi.list(
        {
          channel: channel || undefined,
          status: status || undefined,
          priority: priority || undefined,
          q: query || undefined,
        },
        { signal },
      ),
    [channel, status, priority, query],
  );

  const stats: InboxStats | null = statsOverride ?? listState.data?.stats ?? null;

  const tickets = useMemo(() => {
    const raw = (listState.data?.items ?? []).map((t) => overrides[t.id] ?? t);
    if (!sentiment) return raw;
    return raw.filter((t) => t.triage.sentiment === sentiment);
  }, [listState.data, overrides, sentiment]);

  const selected = useMemo(() => {
    if (selectedId) {
      const found = tickets.find((t) => t.id === selectedId) ?? overrides[selectedId];
      if (found) return found;
    }
    return tickets[0] ?? null;
  }, [tickets, selectedId, overrides]);

  const selectTicket = (id: string) => {
    setSelectedId(id);
    setQuery("ticket", id || null);
  };

  const applyTicketUpdate = (updated: Ticket, message?: string) => {
    setOverrides((prev) => ({ ...prev, [updated.id]: updated }));
    setSelectedId(updated.id);
    setActionError(null);
    if (message) setToast(message);
    void inboxApi.stats().then(
      (fresh) => setStatsOverride(fresh),
      () => {},
    );
  };

  const handleGenerateBatch = async () => {
    setGenerating(true);
    setActionError(null);
    try {
      const res = await inboxApi.generate(3);
      setStatsOverride(res.stats);
      setOverrides({});
      listState.reload();
      const newest = res.items[res.items.length - 1];
      if (newest) selectTicket(newest.id);
      setToast(`Generated ${res.items.length} incoming multilingual tickets into VQ_WRITTEN_INBOX.`);
    } catch (err) {
      setActionError(err);
    } finally {
      setGenerating(false);
    }
  };

  const agentOptions = useMemo(() => {
    const humans = agents.filter((a) => a.kind === "human");
    if (humans.length === 0) return FALLBACK_AGENTS;
    return humans.map((a) => ({ id: a.id, label: `${a.name} (${a.id})` }));
  }, [agents]);

  return (
    <>
      <PageHead title="Written inbox">
        <div class="inbox-head-actions">
          <p>
            Omnichannel queue <code>VQ_WRITTEN_INBOX</code> — live SLA countdowns, multilingual AI triage and one-click CRM actions.
          </p>
          <button
            type="button"
            class="button button-primary"
            disabled={generating}
            data-testid="generate-batch"
            onClick={() => void handleGenerateBatch()}
          >
            {generating ? "Generating…" : "+ Generate Incoming Batch (3)"}
          </button>
        </div>
      </PageHead>

      <KPIStrip stats={stats} />
      <ChannelBar stats={stats} active={channel} onSelect={setChannel} />

      <ErrorNote error={listState.error ?? actionError} />
      {toast && (
        <div class="inbox-toast" role="status" data-testid="inbox-toast">
          <span>{toast}</span>
          <button type="button" class="button button-small" onClick={() => setToast(null)}>
            Dismiss
          </button>
        </div>
      )}

      <div class="inbox-grid" data-testid="inbox-workspace">
        <section class="inbox-pane" aria-label="Written ticket queue">
          <header class="inbox-pane-head">
            <h2>Queue · VQ_WRITTEN_INBOX</h2>
            <span class="muted">{formatCount(tickets.length)} shown</span>
          </header>
          <div class="inbox-filters">
            <div>
              <label for="inbox-search" class="visually-hidden">
                Search tickets
              </label>
              <div class="inbox-search">
                <Icon name="search" size={16} />
                <input
                  id="inbox-search"
                  type="search"
                  placeholder="Search ticket, customer, invoice…"
                  value={searchInput}
                  onInput={(e) => setSearchInput((e.currentTarget as HTMLInputElement).value)}
                />
              </div>
            </div>
            <div class="inbox-status-tabs" role="group" aria-label="Filter by status">
              <button type="button" class="inbox-tab" aria-pressed={status === ""} onClick={() => setStatus("")}>
                All {stats ? `(${formatCount(stats.total)})` : ""}
              </button>
              {TICKET_STATUSES.map((st) => (
                <button
                  key={st}
                  type="button"
                  class="inbox-tab"
                  aria-pressed={status === st}
                  onClick={() => setStatus(st)}
                >
                  {STATUS_LABELS[st]} {stats?.by_status[st] !== undefined ? `(${formatCount(stats.by_status[st])})` : ""}
                </button>
              ))}
            </div>
            <div class="inbox-filter-row">
              <div>
                <label for="inbox-priority">Priority</label>
                <select
                  id="inbox-priority"
                  value={priority}
                  onChange={(e) => setPriority((e.currentTarget as HTMLSelectElement).value as Priority | "")}
                >
                  <option value="">All priorities</option>
                  {PRIORITIES.map((p) => (
                    <option key={p} value={p}>
                      {PRIORITY_LABELS[p]}
                    </option>
                  ))}
                </select>
              </div>
              <div>
                <label for="inbox-sentiment">Sentiment</label>
                <select
                  id="inbox-sentiment"
                  value={sentiment}
                  onChange={(e) => setSentiment((e.currentTarget as HTMLSelectElement).value as Sentiment | "")}
                >
                  <option value="">All sentiments</option>
                  {SENTIMENTS.map((s) => (
                    <option key={s} value={s}>
                      {SENTIMENT_LABELS[s]}
                    </option>
                  ))}
                </select>
              </div>
            </div>
          </div>

          <ul class="inbox-list" aria-label="Tickets" data-testid="ticket-list">
            {tickets.map((t) => {
              const sla = formatTicketSLA(t, now);
              return (
                <li key={t.id}>
                  <button
                    type="button"
                    class="inbox-item"
                    aria-current={selected?.id === t.id ? "true" : undefined}
                    data-testid={`ticket-row-${t.id}`}
                    onClick={() => selectTicket(t.id)}
                  >
                    <div class="inbox-item-top">
                      <span class="inbox-badges">
                        <span class="inbox-badge">{CHANNEL_SHORT[t.channel]}</span>
                        <span class="inbox-badge inbox-badge-lang">{t.language.toUpperCase()}</span>
                        {t.priority === "vip" && <span class="inbox-badge inbox-badge-vip">VIP</span>}
                        {t.priority === "high" && <span class="inbox-badge inbox-badge-high">High</span>}
                      </span>
                      <span class={`inbox-sla inbox-sla-${sla.state}`}>{sla.label}</span>
                    </div>
                    <div class="inbox-item-customer">
                      <strong>{t.customer_name || "Unknown sender"}</strong>{" "}
                      <span>
                        {t.customer_id} · {t.id}
                      </span>
                    </div>
                    <div class="inbox-item-subject">{t.subject}</div>
                    <div class="inbox-item-bottom">
                      <span class="tag">{humanize(t.category)}</span>
                      <Chip tone={sentimentTone(t.triage.sentiment)}>{SENTIMENT_LABELS[t.triage.sentiment]}</Chip>
                    </div>
                  </button>
                </li>
              );
            })}
            {listState.data && tickets.length === 0 && (
              <li class="inbox-empty-pane">No tickets match the active filters.</li>
            )}
            {listState.loading && !listState.data && (
              <li class="inbox-empty-pane" role="status">
                Loading written queue…
              </li>
            )}
          </ul>
        </section>

        <section class="inbox-pane" aria-label="Conversation thread and reply composer">
          {selected ? (
            <ThreadPane
              key={selected.id}
              ticket={selected}
              persona={persona}
              agents={agentOptions}
              now={now}
              onUpdated={applyTicketUpdate}
              onError={setActionError}
            />
          ) : (
            <div class="inbox-empty-pane">Select a ticket from the queue to inspect the thread.</div>
          )}
        </section>

        <aside class="inbox-pane-right" aria-label="AI triage and customer mini-360">
          {selected ? (
            <IntelligencePane
              key={selected.id}
              ticket={selected}
              onUpdated={applyTicketUpdate}
              onToast={setToast}
              onError={setActionError}
            />
          ) : (
            <div class="inbox-pane inbox-empty-pane">AI triage and customer context appear here.</div>
          )}
        </aside>
      </div>
    </>
  );
}

function KPIStrip({ stats }: { stats: InboxStats | null }) {
  const breached = stats?.sla_breached ?? 0;
  const atRisk = stats?.sla_at_risk ?? 0;
  return (
    <dl class="inbox-kpi-strip" data-testid="inbox-kpis">
      <div class="inbox-kpi">
        <dt>Unassigned backlog</dt>
        <dd data-testid="kpi-unassigned">{stats ? formatCount(stats.unassigned_backlog) : "–"}</dd>
      </div>
      <div class="inbox-kpi">
        <dt>Total open</dt>
        <dd data-testid="kpi-open">
          {stats ? formatCount(stats.open) : "–"}
          <span class="inbox-kpi-sub">{stats ? `${formatCount(stats.total)} total in queue` : ""}</span>
        </dd>
      </div>
      <div class="inbox-kpi">
        <dt>VIP tickets</dt>
        <dd data-testid="kpi-vip">
          {stats ? formatCount(stats.by_priority.vip ?? 0) : "–"}
          <span class="inbox-kpi-sub">4h SLA target</span>
        </dd>
      </div>
      <div class="inbox-kpi">
        <dt>SLA at risk / breached</dt>
        <dd class={breached > 0 ? "inbox-kpi-alert" : ""} data-testid="kpi-sla">
          {stats ? `${formatCount(breached)} / ${formatCount(atRisk)}` : "–"}
          <span class="inbox-kpi-sub">
            {stats ? `${formatCount(breached)} breached · ${formatCount(atRisk)} at risk` : ""}
          </span>
        </dd>
      </div>
      <div class="inbox-kpi">
        <dt>Avg AI confidence</dt>
        <dd data-testid="kpi-confidence">
          {stats ? `${formatCount(stats.avg_confidence)}%` : "–"}
          <span class="inbox-kpi-sub">Deterministic triage</span>
        </dd>
      </div>
    </dl>
  );
}

function ChannelBar({
  stats,
  active,
  onSelect,
}: {
  stats: InboxStats | null;
  active: Channel | "";
  onSelect: (ch: Channel | "") => void;
}) {
  return (
    <div class="inbox-channels" role="group" aria-label="Filter by channel">
      <span class="inbox-channels-label">Channels</span>
      <button type="button" class="inbox-pill" aria-pressed={active === ""} onClick={() => onSelect("")}>
        All <span class="inbox-pill-count">{stats ? formatCount(stats.total) : "–"}</span>
      </button>
      {CHANNELS.map((ch) => (
        <button
          key={ch}
          type="button"
          class="inbox-pill"
          aria-pressed={active === ch}
          onClick={() => onSelect(active === ch ? "" : ch)}
        >
          {CHANNEL_LABELS[ch]}{" "}
          <span class="inbox-pill-count">{stats ? formatCount(stats.by_channel[ch] ?? 0) : "–"}</span>
        </button>
      ))}
    </div>
  );
}

function ThreadPane({
  ticket,
  persona,
  agents,
  now,
  onUpdated,
  onError,
}: {
  ticket: Ticket;
  persona: string;
  agents: { id: string; label: string }[];
  now: number;
  onUpdated: (t: Ticket, toast?: string) => void;
  onError: (err: unknown) => void;
}) {
  const [body, setBody] = useState("");
  const [internalNote, setInternalNote] = useState(false);
  const [busy, setBusy] = useState(false);
  const textareaRef = useRef<HTMLTextAreaElement>(null);

  const sla = formatTicketSLA(ticket, now);
  const myAgentId = persona || "lea-l1";
  const isResolvedPublicBlocked = ticket.status === "resolved" && !internalNote;

  const assignTo = async (agentId: string) => {
    if (!agentId) return;
    setBusy(true);
    try {
      const updated = await inboxApi.assign(ticket.id, agentId);
      onUpdated(updated, `Assigned ${ticket.id} to ${agentId}.`);
    } catch (err) {
      onError(err);
    } finally {
      setBusy(false);
    }
  };

  const changeStatus = async (nextStatus: TicketStatus) => {
    setBusy(true);
    try {
      const updated = await inboxApi.updateStatus(ticket.id, { status: nextStatus });
      onUpdated(updated, `${ticket.id} marked ${STATUS_LABELS[nextStatus]}.`);
    } catch (err) {
      onError(err);
    } finally {
      setBusy(false);
    }
  };

  const sendReply = async (nextStatus?: TicketStatus) => {
    const trimmed = body.trim();
    if (!trimmed) return;
    setBusy(true);
    try {
      const req = internalNote
        ? { body: trimmed, internal_note: true }
        : nextStatus
          ? { body: trimmed, internal_note: false, status: nextStatus }
          : { body: trimmed, internal_note: false };
      const updated = await inboxApi.reply(ticket.id, req);
      setBody("");
      onUpdated(
        updated,
        internalNote
          ? `Internal note added to ${ticket.id}.`
          : nextStatus === "resolved"
            ? `Reply sent and ${ticket.id} resolved.`
            : `Reply sent to ${ticket.customer_name || "customer"}; awaiting reply.`,
      );
    } catch (err) {
      onError(err);
    } finally {
      setBusy(false);
    }
  };

  const insertDraft = () => {
    setInternalNote(false);
    setBody(ticket.triage.suggested_reply);
    textareaRef.current?.focus();
  };

  return (
    <div data-testid="ticket-thread">
      <header class="inbox-thread-head">
        <div class="inbox-thread-meta">
          <code>{ticket.id}</code>
          <span class="inbox-badge">{CHANNEL_LABELS[ticket.channel]}</span>
          <span class="inbox-badge inbox-badge-lang">{ticket.language.toUpperCase()}</span>
          <code>{ticket.vq}</code>
          <Chip tone={ticketStatusTone(ticket.status)}>{STATUS_LABELS[ticket.status]}</Chip>
          <span class={`inbox-sla inbox-sla-${sla.state}`}>{sla.label}</span>
        </div>
        <h2 class="inbox-thread-title">{ticket.subject}</h2>
        <div class="inbox-thread-meta">
          <span>
            {ticket.customer_name || "Unknown customer"} ({ticket.customer_id || "no ID"} · {humanize(ticket.segment)})
          </span>
          {ticket.customer_id && (
            <a href={`/crm?customer=${ticket.customer_id}`} onClick={(e) => follow(e, `/crm?customer=${ticket.customer_id}`)}>
              Open full Customer 360
            </a>
          )}
          {ticket.linked_case_id && (
            <a href="/queues" onClick={(e) => follow(e, "/queues")}>
              Linked L2 case {ticket.linked_case_id}
            </a>
          )}
        </div>
        <div class="inbox-thread-controls">
          <div class="inbox-control-group">
            <label for="ticket-assignee">Assigned agent</label>
            <select
              id="ticket-assignee"
              value={ticket.assigned_agent}
              disabled={busy}
              onChange={(e) => void assignTo((e.currentTarget as HTMLSelectElement).value)}
            >
              <option value="">Unassigned</option>
              {agents.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.label}
                </option>
              ))}
              {ticket.assigned_agent && !agents.some((a) => a.id === ticket.assigned_agent) && (
                <option value={ticket.assigned_agent}>{ticket.assigned_agent}</option>
              )}
            </select>
          </div>
          <button
            type="button"
            class="button button-small"
            disabled={busy || ticket.assigned_agent === myAgentId}
            onClick={() => void assignTo(myAgentId)}
          >
            Assign to me
          </button>
          <div class="inbox-control-group">
            <label for="ticket-status">Status</label>
            <select
              id="ticket-status"
              value={ticket.status}
              disabled={busy}
              onChange={(e) => void changeStatus((e.currentTarget as HTMLSelectElement).value as TicketStatus)}
            >
              {TICKET_STATUSES.map((st) => (
                <option key={st} value={st}>
                  {STATUS_LABELS[st]}
                </option>
              ))}
            </select>
          </div>
        </div>
      </header>

      <ol class="inbox-messages" aria-label="Message thread" data-testid="message-list">
        {ticket.messages.map((m) => (
          <li key={m.id} class={`inbox-msg inbox-msg-${m.sender}`}>
            <div class="inbox-msg-head">
              <span>
                <span class="inbox-msg-author">{m.author_name}</span>
                <span class="inbox-msg-role">
                  {m.sender === "internal_note"
                    ? "Internal note"
                    : m.sender === "agent"
                      ? "Agent reply"
                      : m.sender === "system"
                        ? "System"
                        : "Customer"}
                </span>
              </span>
              <time class="muted">{formatMoment(m.created_at)}</time>
            </div>
            <div class="inbox-msg-body">{m.body}</div>
          </li>
        ))}
      </ol>

      <div class={`inbox-composer${internalNote ? " is-note" : ""}`}>
        <div class="inbox-composer-bar">
          <div class="inbox-mode-group" role="group" aria-label="Reply mode">
            <button
              type="button"
              class="inbox-mode-btn"
              aria-pressed={!internalNote}
              onClick={() => setInternalNote(false)}
            >
              Public Reply to Customer
            </button>
            <button
              type="button"
              class="inbox-mode-btn inbox-mode-note"
              aria-pressed={internalNote}
              onClick={() => setInternalNote(true)}
            >
              Internal Note
            </button>
          </div>
          <button
            type="button"
            class="button button-small"
            data-testid="insert-ai-draft"
            disabled={!ticket.triage.suggested_reply}
            onClick={insertDraft}
          >
            Insert AI Multilingual Draft ({ticket.triage.detected_language.toUpperCase()})
          </button>
        </div>

        <label for="inbox-reply-body" class="visually-hidden">
          {internalNote ? "Internal note" : "Reply to customer"}
        </label>
        <textarea
          id="inbox-reply-body"
          ref={textareaRef}
          value={body}
          disabled={busy || isResolvedPublicBlocked}
          placeholder={
            isResolvedPublicBlocked
              ? "Ticket is resolved — switch to Internal Note or reopen the status above to send a public reply."
              : internalNote
                ? "Write an internal note visible only to HelvetiaTel agents…"
                : `Write reply in ${ticket.language.toUpperCase()} or insert the AI multilingual draft…`
          }
          onInput={(e) => setBody((e.currentTarget as HTMLTextAreaElement).value)}
        />

        <div class="inbox-composer-actions">
          <span class="muted">
            {internalNote
              ? "Yellow internal note — never sent to customer."
              : `Sending as ${myAgentId} in ${ticket.language.toUpperCase()}.`}
          </span>
          <div class="actions">
            {internalNote ? (
              <button
                type="button"
                class="button button-primary"
                disabled={busy || !body.trim()}
                onClick={() => void sendReply()}
              >
                Add Internal Note
              </button>
            ) : (
              <>
                <button
                  type="button"
                  class="button"
                  disabled={busy || !body.trim() || isResolvedPublicBlocked}
                  onClick={() => void sendReply("waiting_customer")}
                >
                  Send &amp; Wait for Customer
                </button>
                <button
                  type="button"
                  class="button button-primary"
                  disabled={busy || !body.trim() || isResolvedPublicBlocked}
                  onClick={() => void sendReply("resolved")}
                >
                  Send Reply &amp; Resolve
                </button>
              </>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}

function IntelligencePane({
  ticket,
  onUpdated,
  onToast,
  onError,
}: {
  ticket: Ticket;
  onUpdated: (t: Ticket, toast?: string) => void;
  onToast: (msg: string) => void;
  onError: (err: unknown) => void;
}) {
  const mini360 = useLoad<CustomerOverview | null>(
    (signal) => (ticket.customer_id ? crm.customer(ticket.customer_id, { signal }) : Promise.resolve(null)),
    [ticket.customer_id],
  );
  const [actionBusy, setActionBusy] = useState(false);
  const [actionOutcome, setActionOutcome] = useState<string | null>(null);
  const [diag, setDiag] = useState<DiagnosticsResult | null>(null);

  const triage = ticket.triage;
  const act = triage.suggested_action;

  const runDiagnostics = async (deviceId?: string) => {
    const ov = mini360.data;
    if (!ov) return;
    const preferredKind = act.params["device"] ?? "router";
    const target =
      (deviceId ? ov.devices.find((d) => d.id === deviceId) : undefined) ??
      ov.devices.find((d) => d.kind === preferredKind && d.status !== "online") ??
      ov.devices.find((d) => d.kind === preferredKind) ??
      ov.devices.find((d) => d.status !== "online") ??
      ov.devices[0];
    if (!target) {
      setActionOutcome("No customer device found to diagnose.");
      return;
    }
    setActionBusy(true);
    try {
      const res = await crm.diagnostics(ov.customer.id, target.id);
      setDiag(res);
      const summary = res.fault
        ? `Diagnostics on ${target.model} (${target.id}): Fault ${res.fault} (recommended: ${humanize(res.recommended_action ?? "review")}).`
        : `Diagnostics on ${target.model} (${target.id}): healthy (${res.checks.length} checks passed).`;
      setActionOutcome(summary);
      onToast(summary);
    } catch (err) {
      onError(err);
    } finally {
      setActionBusy(false);
    }
  };

  const executeSuggestedAction = async () => {
    if (!ticket.customer_id && act.kind !== "escalate_l2") {
      setActionOutcome("No customer ID linked to this ticket.");
      return;
    }
    setActionBusy(true);
    setActionOutcome(null);
    try {
      switch (act.kind) {
        case "run_diagnostics": {
          await runDiagnostics();
          return;
        }
        case "credit_draft": {
          const amount = Number(act.params["amount_rappen"]) || 2000;
          const invoiceId = act.params["invoice_id"];
          const req = invoiceId
            ? {
                customer_id: ticket.customer_id,
                kind: "credit" as const,
                amount_rappen: amount,
                target: invoiceId,
                reason: `Credit drafted from written ticket ${ticket.id}.`,
              }
            : {
                customer_id: ticket.customer_id,
                kind: "credit" as const,
                amount_rappen: amount,
                reason: `Credit drafted from written ticket ${ticket.id}.`,
              };
          const draft = await crm.requestChange(req);
          if (draft.outcome === "escalated" && draft.case_id) {
            const updated = await inboxApi.updateStatus(ticket.id, {
              status: "escalated_l2",
              linked_case_id: draft.case_id,
            });
            const msg = `Credit ${formatCHF(amount)} escalated to L2 case ${draft.case_id}.`;
            setActionOutcome(msg);
            onUpdated(updated, msg);
          } else {
            const msg = `Credit draft ${draft.id} created (${formatCHF(amount)}, ${draft.outcome}). Confirm in Customer 360.`;
            setActionOutcome(msg);
            onToast(msg);
          }
          mini360.reload();
          return;
        }
        case "schedule_cancellation": {
          const draft = await crm.requestChange({
            customer_id: ticket.customer_id,
            kind: "cancellation",
            reason: `Written cancellation request from ${ticket.id} (${ticket.channel}).`,
          });
          const updated = await inboxApi.updateStatus(
            ticket.id,
            draft.case_id ? { status: "escalated_l2", linked_case_id: draft.case_id } : { status: "escalated_l2" },
          );
          const msg = draft.case_id
            ? `Cancellation routed to 4-eyes L2 case ${draft.case_id} and linked to ${ticket.id}.`
            : `Cancellation drafted (${draft.id}) and ticket escalated to L2.`;
          setActionOutcome(msg);
          onUpdated(updated, msg);
          mini360.reload();
          return;
        }
        case "escalate_l2": {
          let linkedCaseId = "";
          if (ticket.customer_id && act.params["reason"] === "sim_swap_four_eyes") {
            const draft = await crm.requestChange({
              customer_id: ticket.customer_id,
              kind: "sim_swap",
              reason: `Stolen/lost SIM reported in ${ticket.id}.`,
            });
            linkedCaseId = draft.case_id ?? "";
          } else if (ticket.customer_id && Number(act.params["amount_rappen"]) > 0) {
            const draft = await crm.requestChange({
              customer_id: ticket.customer_id,
              kind: "credit",
              amount_rappen: Number(act.params["amount_rappen"]),
              reason: `Disputed charge above L1 limit from ${ticket.id}.`,
            });
            linkedCaseId = draft.case_id ?? "";
          }
          const updated = await inboxApi.updateStatus(
            ticket.id,
            linkedCaseId ? { status: "escalated_l2", linked_case_id: linkedCaseId } : { status: "escalated_l2" },
          );
          const msg = linkedCaseId
            ? `${ticket.id} escalated to 2nd level with case ${linkedCaseId}.`
            : `${ticket.id} escalated to 2nd-level specialists.`;
          setActionOutcome(msg);
          onUpdated(updated, msg);
          mini360.reload();
          return;
        }
        case "apply_retention": {
          const pct = act.params["discount_percent"] ?? "20";
          const updated = await inboxApi.reply(ticket.id, {
            body: `Retention action logged: ${pct}% loyalty discount offered to prevent cancellation.`,
            internal_note: true,
          });
          const msg = `Logged ${pct}% retention offer note on ${ticket.id}.`;
          setActionOutcome(msg);
          onUpdated(updated, msg);
          return;
        }
        case "address_move": {
          const plz = act.params["new_postal_code"] ?? "destination PLZ";
          const updated = await inboxApi.reply(ticket.id, {
            body: `Address move initiated to Swiss PLZ ${plz}. Fiber 10G availability verified for move-in.`,
            internal_note: true,
          });
          const msg = `Address move workflow noted for PLZ ${plz}.`;
          setActionOutcome(msg);
          onUpdated(updated, msg);
          return;
        }
        case "none":
          return;
      }
    } catch (err) {
      onError(err);
    } finally {
      setActionBusy(false);
    }
  };

  const ov = mini360.data;
  return (
    <>
      <AutoResolveCard ticket={ticket} onUpdated={onUpdated} onError={onError} />

      <section class="inbox-pane" aria-label="AI triage intelligence" data-testid="ai-triage-card">
        <header class="inbox-pane-head">
          <h2>AI Triage</h2>
          <Chip tone={sentimentTone(triage.sentiment)}>{SENTIMENT_LABELS[triage.sentiment]}</Chip>
        </header>
        <div class="inbox-card-body">
          <dl class="inbox-triage-grid">
            <div>
              <dt>Category</dt>
              <dd>{humanize(triage.category)}</dd>
            </div>
            <div>
              <dt>Language</dt>
              <dd>{triage.detected_language.toUpperCase()}</dd>
            </div>
            <div>
              <dt>Detected intent</dt>
              <dd>{humanize(triage.detected_intent)}</dd>
            </div>
            <div>
              <dt>Priority</dt>
              <dd>{PRIORITY_LABELS[ticket.priority]}</dd>
            </div>
          </dl>

          <div class="inbox-confidence">
            <div class="inbox-confidence-head">
              <span>Triage confidence</span>
              <strong>{formatCount(triage.confidence)}%</strong>
            </div>
            <div
              role="meter"
              aria-label="AI triage confidence"
              aria-valuenow={triage.confidence}
              aria-valuemin={0}
              aria-valuemax={100}
            >
              <svg class="inbox-confidence-svg" viewBox="0 0 100 6" preserveAspectRatio="none" aria-hidden="true">
                <rect class="bar-track" width="100" height="6" />
                <rect class="bar-fill" width={Math.max(0, Math.min(100, triage.confidence))} height="6" />
              </svg>
            </div>
          </div>

          {triage.extracted_refs.length > 0 && (
            <div>
              <div class="muted">Extracted IDs &amp; PLZs</div>
              <div class="inbox-refs" data-testid="extracted-refs">
                {triage.extracted_refs.map((ref) =>
                  CUSTOMER_ID_RE.test(ref) ? (
                    <a
                      key={ref}
                      class="tag"
                      href={`/crm?customer=${ref}`}
                      onClick={(e) => follow(e, `/crm?customer=${ref}`)}
                    >
                      <code>{ref}</code>
                    </a>
                  ) : (
                    <span key={ref} class="tag">
                      <code>{ref}</code>
                    </span>
                  ),
                )}
              </div>
            </div>
          )}

          <p class="inbox-summary">{triage.summary}</p>

          <div class="inbox-action-box">
            {act.kind !== "none" ? (
              <button
                type="button"
                class="button button-primary"
                disabled={actionBusy}
                data-testid="suggested-action"
                onClick={() => void executeSuggestedAction()}
              >
                {actionBusy ? "Running…" : act.label}
              </button>
            ) : (
              <p class="muted">No automated CRM action suggested for this ticket.</p>
            )}
            {actionOutcome && (
              <div class="inbox-action-result" role="status" data-testid="action-outcome">
                {actionOutcome}
              </div>
            )}
            {diag && (
              <ul class="checks" aria-label="Latest device diagnostics">
                {diag.checks.map((c) => (
                  <li key={c.name}>
                    <Chip tone={toneOf(c.result)}>{humanize(c.result)}</Chip> <strong>{humanize(c.name)}</strong>{" "}
                    {c.detail}
                  </li>
                ))}
              </ul>
            )}
          </div>
        </div>
      </section>

      <section class="inbox-pane" aria-label="Customer mini 360" data-testid="mini-360">
        <header class="inbox-pane-head">
          <h2>Customer Mini-360</h2>
          {ticket.customer_id && (
            <a href={`/crm?customer=${ticket.customer_id}`} onClick={(e) => follow(e, `/crm?customer=${ticket.customer_id}`)}>
              Full 360°
            </a>
          )}
        </header>
        <div class="inbox-card-body">
          {mini360.error ? (
            <ErrorNote error={mini360.error} />
          ) : !ticket.customer_id ? (
            <p class="muted">No customer profile linked to this ticket.</p>
          ) : !ov ? (
            <p class="muted" role="status">
              Loading {ticket.customer_id}…
            </p>
          ) : (
            <>
              <div class="inbox-mini-row">
                <div>
                  <strong>{ov.customer.name}</strong>
                  <div class="muted">
                    {ov.customer.id} · {ov.customer.city} · {humanize(ov.customer.segment)}
                  </div>
                </div>
                <Chip tone={toneOf(ov.customer.status)}>{humanize(ov.customer.status)}</Chip>
              </div>

              {ov.bundle && (
                <div class="inbox-mini-section">
                  <h3>Kombi bundle</h3>
                  <div class="inbox-mini-row">
                    <span>{ov.bundle.name}</span>
                    <strong>{formatCHF(ov.bundle.monthly_rappen)}/mo</strong>
                  </div>
                  <small class="muted">Saves {formatCHF(ov.bundle.discount_rappen)}/mo</small>
                </div>
              )}

              <div class="inbox-mini-section">
                <h3>Contracts ({ov.contracts.length})</h3>
                <ul class="inbox-mini-list">
                  {ov.contracts.map((k) => (
                    <li key={k.id} class="inbox-mini-row">
                      <span>
                        {k.product} <small>{k.id}</small>
                      </span>
                      <Chip tone={toneOf(k.status)}>{humanize(k.status)}</Chip>
                    </li>
                  ))}
                </ul>
              </div>

              <div class="inbox-mini-section">
                <h3>Devices ({ov.devices.length})</h3>
                <ul class="inbox-mini-list">
                  {ov.devices.map((d) => (
                    <li key={d.id} class="inbox-mini-row">
                      <span>
                        {d.model} <small>{d.id}</small>
                      </span>
                      <Chip tone={toneOf(d.status)}>{humanize(d.status)}</Chip>
                    </li>
                  ))}
                </ul>
              </div>

              <div class="inbox-mini-section">
                <h3>Recent invoices</h3>
                <ul class="inbox-mini-list">
                  {ov.invoices.slice(0, 4).map((inv) => (
                    <li key={inv.id} class="inbox-mini-row">
                      <span>
                        <code>{inv.id}</code> <small>{formatCHF(inv.amount_rappen)}</small>
                      </span>
                      <Chip tone={toneOf(inv.status)}>{humanize(inv.status)}</Chip>
                    </li>
                  ))}
                </ul>
              </div>

              {ov.open_cases.length > 0 && (
                <div class="inbox-mini-section">
                  <h3>Open 2nd-level cases</h3>
                  <ul class="inbox-mini-list">
                    {ov.open_cases.map((cs) => (
                      <li key={cs.id} class="inbox-mini-row">
                        <a href="/queues" onClick={(e) => follow(e, "/queues")}>
                          {cs.id} · {humanize(cs.kind)}
                        </a>
                        <Chip tone="warn">Pending L2</Chip>
                      </li>
                    ))}
                  </ul>
                </div>
              )}
            </>
          )}
        </div>
      </section>
    </>
  );
}
