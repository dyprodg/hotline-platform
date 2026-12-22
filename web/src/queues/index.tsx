// /queues: the second-level verification console. A specialist checks what
// level 1 (human or AI) asked for against the evidence, then approves or
// rejects with a reason. The approver must differ from the requester
// (four-eyes rule). Below, the tamper-evident audit chain and its check.
import { useEffect, useState } from "preact/hooks";

import { type AgentProfile, type AuditVerifyResult, crm, type SecondLevelCase } from "../api/crm.ts";
import { formatCHF, formatDuration, formatMoment } from "../format.ts";
import { follow } from "../nav.ts";
import { loadAgents, usePersona } from "../persona.tsx";
import { Section, TableBox } from "../ui.tsx";
import { Chip, ErrorNote, humanize, Icon, PageHead, toneOf, TraceTable, useLoad } from "../workspace/ui.tsx";

const HUMAN_ONLY = new Set(["sim_swap", "cancellation", "optical_dispatch"]);

export function riskTags(c: SecondLevelCase): string[] {
  const tags: string[] = [];
  if (HUMAN_ONLY.has(c.kind)) tags.push("Human decision only");
  if ((c.amount_rappen ?? 0) > 10_000) tags.push("Above CHF 100");
  if (c.requested_by.startsWith("ai-")) tags.push("Requested by AI");
  return tags;
}

/** "due in 3h 12m" or "overdue by 5m", against now. */
export function slaText(dueAt: string, now: number): string {
  const due = Date.parse(dueAt);
  if (!Number.isFinite(due)) return "–";
  const left = due - now;
  return left >= 0 ? `due in ${formatDuration(left)}` : `overdue by ${formatDuration(-left)}`;
}

/** Why the persona may not decide this case, or null when it may. */
export function blockedReason(c: SecondLevelCase, persona: string, agent: AgentProfile | undefined): string | null {
  if (!persona) return "Pick a persona to act as.";
  if (persona === c.requested_by) return `Four-eyes rule: ${persona} asked for this change, so another agent must decide.`;
  if (agent && !agent.policy.can_decide_cases) return `${agent.name} may not decide second-level cases. Act as a level-2 specialist or supervisor.`;
  if (agent?.role === "ai_voice_l2" && HUMAN_ONLY.has(c.kind)) return `${humanize(c.kind)} needs a human level-2 specialist or supervisor.`;
  if (agent?.suspended) return `${agent.name} is suspended.`;
  return null;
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
  const cases = useLoad((signal) => crm.cases("pending_l2", { signal }), []);
  const [selected, setSelected] = useState<string | null>(null);
  const [decided, setDecided] = useState<Record<string, SecondLevelCase>>({});
  const now = useNow();
  const items = (cases.data?.items ?? []).map((c) => decided[c.id] ?? c);
  const current = items.find((c) => c.id === selected) ?? null;
  return (
    <>
      <PageHead title="Second-level queue">
        <p>Requests level 1 may not decide alone. Check, then approve or reject with a reason.</p>
      </PageHead>
      <Section id="pending" title="Pending cases" aside={cases.data ? `${items.filter((c) => c.status === "pending_l2").length} waiting` : ""}>
        <ErrorNote error={cases.error} />
        <TableBox label="Pending cases table">
          <table data-testid="cases">
            <caption class="visually-hidden">Cases waiting for a second-level decision</caption>
            <thead>
              <tr>
                <th scope="col">Case</th>
                <th scope="col">Customer</th>
                <th scope="col">Kind</th>
                <th scope="col">Amount</th>
                <th scope="col">Requested by</th>
                <th scope="col">Service level</th>
                <th scope="col">Risk</th>
                <th scope="col">Status</th>
                <th scope="col">
                  <span class="visually-hidden">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {items.map((c) => (
                <tr key={c.id} class={c.id === selected ? "selected" : ""}>
                  <th scope="row">{c.id}</th>
                  <td>
                    <a href={`/crm?customer=${c.customer_id}`} onClick={(e) => follow(e, `/crm?customer=${c.customer_id}`)}>
                      {c.customer_id}
                    </a>
                  </td>
                  <td>{humanize(c.kind)}</td>
                  <td>{c.amount_rappen ? formatCHF(c.amount_rappen) : "–"}</td>
                  <td>{c.requested_by}</td>
                  <td>{slaText(c.due_at, now)}</td>
                  <td class="tags">
                    {riskTags(c).map((t) => (
                      <span key={t} class="tag">
                        {t}
                      </span>
                    ))}
                  </td>
                  <td>
                    <Chip tone={toneOf(c.status)}>{humanize(c.status)}</Chip>
                  </td>
                  <td>
                    <button type="button" class="button button-small" onClick={() => setSelected(c.id)}>
                      Review case {c.id}
                    </button>
                  </td>
                </tr>
              ))}
              {cases.data && items.length === 0 && (
                <tr>
                  <td colSpan={9} class="empty">
                    No case is waiting.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </TableBox>
      </Section>
      {current && <CounterCheck key={current.id} item={current} onDecided={(c) => setDecided((d) => ({ ...d, [c.id]: c }))} />}
      <Audit />
    </>
  );
}

function CounterCheck({ item, onDecided }: { item: SecondLevelCase; onDecided: (c: SecondLevelCase) => void }) {
  const persona = usePersona();
  const agents = useLoad(() => loadAgents(), []);
  const overview = useLoad((signal) => crm.customer(item.customer_id, { signal }), [item.customer_id]);
  const [reason, setReason] = useState("");
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const agent = agents.data?.find((a) => a.id === persona);
  const blocked = blockedReason(item, persona, agent);
  const open = item.status === "pending_l2";
  const reasonOk = reason.trim().length >= 10;

  const decide = async (decision: "approve" | "reject") => {
    setBusy(true);
    setError(null);
    try {
      onDecided(await crm.decide(item.id, { decision, reason: reason.trim() }));
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  const o = overview.data;
  return (
    <Section id="counter-check" title={`Counter-check ${item.id}`} aside={<Chip tone={toneOf(item.status)}>{humanize(item.status)}</Chip>}>
      <div class="split" data-testid="counter-check">
        <div>
          <h3>What level 1 asked for</h3>
          <p>{item.summary}</p>
          <p class="muted">
            By {item.requested_by}, {formatMoment(item.requested_at)}
          </p>
          <h3>Evidence</h3>
          <ul class="list">
            {item.evidence.map((e) => (
              <li key={e}>{e}</li>
            ))}
          </ul>
          <TraceTable trace={item.trace} caption={`Policy trace of ${item.id}`} />
        </div>
        <div>
          <h3>Customer context</h3>
          <ErrorNote error={overview.error} />
          {o ? (
            <dl class="facts">
              <div>
                <dt>Customer</dt>
                <dd>
                  {o.customer.name} · {o.customer.id}
                </dd>
              </div>
              <div>
                <dt>Bundle</dt>
                <dd>{o.bundle ? `${o.bundle.name}, ${formatCHF(o.bundle.monthly_rappen)}/mo` : "None"}</dd>
              </div>
              <div>
                <dt>Devices</dt>
                <dd>
                  {o.devices.map((d) => (
                    <span key={d.id} class="device-line">
                      <Icon name={d.kind} size={16} /> {d.model}: <Chip tone={toneOf(d.status)}>{humanize(d.status)}</Chip>
                    </span>
                  ))}
                </dd>
              </div>
              <div>
                <dt>Last invoice</dt>
                <dd>
                  {o.invoices[0] ? `${o.invoices[0].id}, ${formatCHF(o.invoices[0].amount_rappen)}, ${humanize(o.invoices[0].status)}` : "None"}
                </dd>
              </div>
            </dl>
          ) : (
            !overview.error && <p class="empty">Loading the customer…</p>
          )}
          {open ? (
            <form class="decision" onSubmit={(e) => e.preventDefault()} aria-label={`Decision on ${item.id}`}>
              {blocked && (
                <p class="note note-warn" data-testid="four-eyes">
                  <Icon name="shield" size={16} /> {blocked}
                </p>
              )}
              <label for="decision-reason">Reason (required, at least 10 characters)</label>
              <textarea
                id="decision-reason"
                rows={3}
                value={reason}
                onInput={(e) => setReason((e.currentTarget as HTMLTextAreaElement).value)}
              />
              <div class="actions">
                <button
                  type="button"
                  class="button button-primary"
                  disabled={busy || !reasonOk || blocked !== null}
                  onClick={() => void decide("approve")}
                >
                  Approve case {item.id}
                </button>
                <button type="button" class="button" disabled={busy || !reasonOk || blocked !== null} onClick={() => void decide("reject")}>
                  Reject case {item.id}
                </button>
              </div>
              <ErrorNote error={error} />
            </form>
          ) : (
            <p class="note" role="status">
              {humanize(item.status)} by {item.decided_by ?? "–"}
              {item.reason ? `: ${item.reason}` : ""}
            </p>
          )}
        </div>
      </div>
    </Section>
  );
}

function Audit() {
  const audit = useLoad((signal) => crm.audit(20, { signal }), []);
  const [check, setCheck] = useState<AuditVerifyResult | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const verify = async () => {
    setBusy(true);
    setError(null);
    try {
      setCheck(await crm.verifyAudit());
      audit.reload();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  const entries = [...(audit.data?.items ?? [])].reverse();
  return (
    <Section id="audit" title="Audit trail" aside="Hash-chained: every entry carries the hash of the one before">
      <div class="verify">
        <button type="button" class="button" disabled={busy} onClick={() => void verify()}>
          <Icon name="chain" size={18} /> Verify audit chain
        </button>
        <div role="status" data-testid="audit-verify">
          {check &&
            (check.ok ? (
              <p>
                <Chip tone="good">Chain valid</Chip> {check.entries} entries, head <code class="hash">{check.head.slice(0, 16)}…</code>
              </p>
            ) : (
              <p>
                <Chip tone="bad">Chain broken</Chip> at entry #{check.failed_at_seq ?? "?"}
                {check.error ? `: ${check.error}` : ""}
              </p>
            ))}
        </div>
      </div>
      <ErrorNote error={error ?? audit.error} />
      <TableBox label="Audit table">
        <table data-testid="audit">
          <caption class="visually-hidden">The latest audit entries, newest first</caption>
          <thead>
            <tr>
              <th scope="col">#</th>
              <th scope="col">Time</th>
              <th scope="col">Actor</th>
              <th scope="col">Event</th>
              <th scope="col">Previous hash</th>
              <th scope="col">Hash</th>
            </tr>
          </thead>
          <tbody>
            {entries.map((e) => (
              <tr key={e.seq}>
                <th scope="row">{e.seq}</th>
                <td>{formatMoment(e.ts)}</td>
                <td>{e.actor}</td>
                <td>
                  <code>{e.kind}</code>
                </td>
                <td>
                  <code class="hash">{e.prev.slice(0, 10)}…</code>
                </td>
                <td>
                  <code class="hash">{e.hash.slice(0, 10)}…</code>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableBox>
    </Section>
  );
}
