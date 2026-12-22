// /agents: who may do what. A read-only matrix of tools and change kinds per
// agent, the guardrails that hold for everyone, and the two caps plus the
// suspension a supervisor may change.
import { useEffect, useState } from "preact/hooks";

import { type AgentPolicyPatch, type AgentProfile, ALL_TOOLS, type ChangeKind, crm, READ_ONLY_TOOLS } from "../api/crm.ts";
import { formatCHF } from "../format.ts";
import { loadAgents, ROLE_LABELS, usePersona } from "../persona.tsx";
import { Section, TableBox } from "../ui.tsx";
import { Chip, ErrorNote, humanize, Icon, PageHead, useLoad } from "../workspace/ui.tsx";

const CHANGE_KINDS: ChangeKind[] = ["credit", "plan_change", "add_option", "sim_swap", "cancellation", "optical_dispatch"];

export function Page() {
  const loaded = useLoad(() => loadAgents(), []);
  const [agents, setAgents] = useState<AgentProfile[]>([]);
  useEffect(() => {
    if (loaded.data) setAgents(loaded.data);
  }, [loaded.data]);
  const persona = usePersona();
  const supervisor = agents.find((a) => a.id === persona)?.role === "supervisor";

  const update = (id: string, patch: AgentPolicyPatch, answer: AgentProfile) =>
    setAgents((list) =>
      list.map((a) => {
        if (a.id !== id) return a;
        // The answer is the new profile; apply the patch if it is someone else's.
        if (answer.id === id) return answer;
        return {
          ...a,
          suspended: patch.suspended ?? a.suspended,
          policy: {
            ...a.policy,
            max_credit_rappen: patch.max_credit_rappen ?? a.policy.max_credit_rappen,
            max_discount_percent: patch.max_discount_percent ?? a.policy.max_discount_percent,
          },
        };
      }),
    );

  return (
    <>
      <PageHead title="Agents and permissions">
        <p>Five agents, human and AI, each with a policy the CRM enforces on every tool call.</p>
      </PageHead>
      <ErrorNote error={loaded.error} />
      <Section id="guardrails" title="Guardrails for everyone">
        <ul class="list guardrails">
          <li>
            <Icon name="shield" size={16} /> <strong>Four-eyes rule:</strong> whoever decides a second-level case must not be
            the agent who asked for it.
          </li>
          <li>
            <Icon name="shield" size={16} /> <strong>Human only:</strong> SIM swaps, cancellations and technician dispatches
            need a human level-2 specialist or supervisor.
          </li>
          <li>
            <Icon name="shield" size={16} /> <strong>Voice AI level 2</strong> may approve credits up to CHF 100.
          </li>
          <li>
            <Icon name="shield" size={16} /> <strong>Every change</strong> is a draft first and lands in the hash-chained audit
            trail when confirmed.
          </li>
        </ul>
      </Section>
      {agents.length > 0 && <Matrix agents={agents} />}
      <Section id="policies" title="Limits" aside={supervisor ? "You act as a supervisor" : "Act as a supervisor to change limits"}>
        <ul class="cards">
          {agents.map((a) => (
            <PolicyCard key={a.id} agent={a} editable={supervisor} onSaved={(patch, answer) => update(a.id, patch, answer)} />
          ))}
        </ul>
      </Section>
    </>
  );
}

const Yes = () => (
  <span class="yes">
    <Icon name="check" size={16} />
    Yes
  </span>
);
const No = () => <span class="no">No</span>;

function Matrix({ agents }: { agents: AgentProfile[] }) {
  return (
    <Section id="matrix" title="Permission matrix" aside="MCP tools apply to the voice AI; humans work in this workspace">
      <TableBox label="Permission matrix table">
        <table class="matrix" data-testid="rbac-matrix">
          <caption class="visually-hidden">What each agent may do</caption>
          <thead>
            <tr>
              <th scope="col">Permission</th>
              {agents.map((a) => (
                <th key={a.id} scope="col">
                  {a.name}
                  <span class="muted block">{ROLE_LABELS[a.role]}</span>
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            <tr class="group">
              <th scope="rowgroup" colSpan={agents.length + 1}>
                Changes
              </th>
            </tr>
            {CHANGE_KINDS.map((k) => (
              <tr key={k}>
                <th scope="row">{humanize(k)}</th>
                {agents.map((a) => (
                  <td key={a.id}>{a.policy.allowed_changes.includes(k) ? <Yes /> : <No />}</td>
                ))}
              </tr>
            ))}
            <tr>
              <th scope="row">Decide second-level cases</th>
              {agents.map((a) => (
                <td key={a.id}>{a.policy.can_decide_cases ? <Yes /> : <No />}</td>
              ))}
            </tr>
            <tr class="group">
              <th scope="rowgroup" colSpan={agents.length + 1}>
                MCP tools
              </th>
            </tr>
            {ALL_TOOLS.map((t) => (
              <tr key={t}>
                <th scope="row">
                  <code>{t}</code>
                  {READ_ONLY_TOOLS.includes(t) && <span class="muted"> read-only</span>}
                </th>
                {agents.map((a) => (
                  <td key={a.id}>{a.kind === "human" ? <span class="muted">n/a</span> : a.policy.tools.includes(t) ? <Yes /> : <No />}</td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      </TableBox>
    </Section>
  );
}

function PolicyCard({
  agent,
  editable,
  onSaved,
}: {
  agent: AgentProfile;
  editable: boolean;
  onSaved: (patch: AgentPolicyPatch, answer: AgentProfile) => void;
}) {
  const [credit, setCredit] = useState((agent.policy.max_credit_rappen / 100).toFixed(2));
  const [discount, setDiscount] = useState(String(agent.policy.max_discount_percent));
  const [suspended, setSuspended] = useState(agent.suspended);
  const [error, setError] = useState<unknown>(null);
  const [saved, setSaved] = useState(false);
  const [busy, setBusy] = useState(false);
  const creditRappen = Math.round(Number(credit) * 100);
  const discountPct = Math.trunc(Number(discount));
  const valid = Number.isFinite(creditRappen) && creditRappen >= 0 && Number.isFinite(discountPct) && discountPct >= 0 && discountPct <= 100;

  const save = async (event: Event) => {
    event.preventDefault();
    if (!valid) return;
    const patch: AgentPolicyPatch = { max_credit_rappen: creditRappen, max_discount_percent: discountPct, suspended };
    setBusy(true);
    setError(null);
    setSaved(false);
    try {
      onSaved(patch, await crm.patchPolicy(agent.id, patch));
      setSaved(true);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  const id = (field: string) => `${agent.id}-${field}`;
  return (
    <li class="card" data-testid={`policy-${agent.id}`}>
      <header class="card-head">
        <Icon name={agent.kind === "ai" ? "phone" : "shield"} size={22} />
        <div>
          <h3>{agent.name}</h3>
          <p class="muted">
            {agent.id} · {ROLE_LABELS[agent.role]} · {agent.kind === "ai" ? "AI" : "Human"}
          </p>
        </div>
        <Chip tone={agent.suspended ? "bad" : "good"}>{agent.suspended ? "Suspended" : "Active"}</Chip>
      </header>
      <form class="form-grid" onSubmit={(e) => void save(e)}>
        <div>
          <label for={id("credit")}>Max credit, CHF</label>
          <input
            id={id("credit")}
            inputMode="decimal"
            value={credit}
            disabled={!editable}
            onInput={(e) => setCredit((e.currentTarget as HTMLInputElement).value)}
          />
        </div>
        <div>
          <label for={id("discount")}>Max discount, %</label>
          <input
            id={id("discount")}
            inputMode="numeric"
            value={discount}
            disabled={!editable}
            onInput={(e) => setDiscount((e.currentTarget as HTMLInputElement).value)}
          />
        </div>
        <label class="check">
          <input type="checkbox" checked={suspended} disabled={!editable} onChange={(e) => setSuspended((e.currentTarget as HTMLInputElement).checked)} />
          Suspended
        </label>
        <div>
          <button type="submit" class="button" disabled={!editable || busy || !valid}>
            Save policy of {agent.name}
          </button>
        </div>
      </form>
      <p class="muted">
        Now: credits up to {formatCHF(agent.policy.max_credit_rappen)}, discounts up to {agent.policy.max_discount_percent}%.
      </p>
      {saved && (
        <p class="muted" role="status">
          Saved and audited.
        </p>
      )}
      <ErrorNote error={error} />
    </li>
  );
}
