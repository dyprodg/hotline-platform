// /call-lab: five scripted calls, replayed by crm-service on a throw-away
// copy of the CRM. Shows what the caller and the voice agents say, every MCP
// tool call with its arguments, answer and policy trace, and how the setup
// maps onto ElevenLabs. Nothing here calls ElevenLabs or costs credits.
import { useState } from "preact/hooks";

import { type CallLabRunResult, type CallLabStep, crm, L1_TOOLS, ALL_TOOLS, type Scenario, SCENARIOS } from "../api/crm.ts";
import { follow } from "../nav.ts";
import { Section } from "../ui.tsx";
import { Chip, ErrorNote, humanize, Icon, PageHead, toneOf, TraceTable } from "../workspace/ui.tsx";

export const SCENARIO_INFO: Record<Scenario, { title: string; text: string }> = {
  router_fault: { title: "Router fault", text: "Internet drops for days: diagnostics, remote reboot, a credit beyond the level-1 limit." },
  billing_dispute_small: { title: "Small billing dispute", text: "A wrong charge of a few francs the level-1 AI may credit itself." },
  billing_dispute_large: { title: "Large billing dispute", text: "A disputed amount above the AI's limit, escalated to the second level." },
  sim_swap: { title: "SIM swap", text: "A lost phone. SIM swaps always need a human specialist." },
  plan_upgrade: { title: "Plan upgrade", text: "A bundle quote and a plan change, confirmed after the caller agrees." },
};

export function speaker(actor: string): string {
  if (actor === "caller") return "Caller";
  if (actor.includes("l2")) return "AI L2 specialist";
  if (actor.startsWith("ai-")) return "AI L1";
  return actor;
}

const json = (value: unknown) => (value === undefined ? "–" : JSON.stringify(value, null, 2));

/** Ids worth a link, picked from the requests and answers of a run. */
export function linksOf(run: CallLabRunResult): { customer?: string; caseId?: string } {
  const out: { customer?: string; caseId?: string } = {};
  const scan = (value: unknown) => {
    if (typeof value !== "object" || value === null) return;
    const v = value as Record<string, unknown>;
    if (!out.customer && typeof v["customer_id"] === "string" && /^C-\d+$/.test(v["customer_id"])) out.customer = v["customer_id"];
    if (!out.caseId && typeof v["case_id"] === "string" && /^L2-\d+$/.test(v["case_id"])) out.caseId = v["case_id"];
  };
  for (const s of run.steps) {
    scan(s.request);
    scan(s.response);
  }
  return out;
}

export function Page() {
  const [scenario, setScenario] = useState<Scenario>("router_fault");
  const [run, setRun] = useState<CallLabRunResult | null>(null);
  const [step, setStep] = useState<number | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);

  const start = async () => {
    setBusy(true);
    setError(null);
    try {
      const result = await crm.runScenario(scenario);
      setRun(result);
      setStep(result.steps.find((s) => s.tool)?.seq ?? null);
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  const tools = run?.steps.filter((s) => s.tool) ?? [];
  const inspected = tools.find((s) => s.seq === step) ?? null;
  const links = run ? linksOf(run) : {};
  return (
    <>
      <PageHead title="Call Lab">
        <p>Scripted calls against a copy of the CRM: the same transcript every time, no voice service, no cost.</p>
      </PageHead>
      <Section id="scenarios" title="Scenario">
        <fieldset class="scenarios">
          <legend class="visually-hidden">Pick a scenario</legend>
          {SCENARIOS.map((s) => (
            <label key={s} class={`scenario${s === scenario ? " scenario-on" : ""}`}>
              <input type="radio" name="scenario" value={s} checked={s === scenario} onChange={() => setScenario(s)} />
              <strong>{SCENARIO_INFO[s].title}</strong>
              <span>{SCENARIO_INFO[s].text}</span>
            </label>
          ))}
        </fieldset>
        <div class="actions">
          <button type="button" class="button button-primary" disabled={busy} onClick={() => void start()}>
            <Icon name="phone" size={18} /> Run {SCENARIO_INFO[scenario].title}
          </button>
        </div>
        <ErrorNote error={error} />
      </Section>
      {run && (
        <div class="lab" data-testid="call-lab-run">
          <Section
            id="transcript"
            title="Transcript"
            aside={
              <>
                Outcome <Chip tone={toneOf(run.outcome)}>{humanize(run.outcome)}</Chip>
              </>
            }
          >
            <ol class="transcript">
              {run.steps.map((s) => (
                <Bubble key={s.seq} step={s} selected={s.seq === step} onInspect={() => setStep(s.seq)} />
              ))}
            </ol>
            {(links.customer || links.caseId) && (
              <p class="links">
                {links.customer && (
                  <a href={`/crm?customer=${links.customer}`} onClick={(e) => follow(e, `/crm?customer=${links.customer}`)}>
                    Open {links.customer} in Customer 360
                  </a>
                )}
                {links.caseId && (
                  <a href="/queues" onClick={(e) => follow(e, "/queues")}>
                    Review {links.caseId} in the second-level queue
                  </a>
                )}
              </p>
            )}
          </Section>
          <Section id="inspector" title="MCP inspector" aside={`${tools.length} tool call${tools.length === 1 ? "" : "s"}`}>
            {inspected ? <Inspector step={inspected} /> : <p class="empty">This run made no tool call.</p>}
          </Section>
        </div>
      )}
      <Readiness />
    </>
  );
}

function Bubble({ step: s, selected, onInspect }: { step: CallLabStep; selected: boolean; onInspect: () => void }) {
  const who = speaker(s.actor);
  const side = s.actor === "caller" ? "caller" : "agent";
  return (
    <li class={`bubble bubble-${side}${s.tool ? " bubble-tool" : ""}`}>
      <span class="bubble-who">{who}</span>
      {s.say && <p>{s.say}</p>}
      {s.tool && (
        <button type="button" class="tool-call" aria-pressed={selected} onClick={onInspect}>
          <Icon name="tool" size={16} />
          <code>{s.tool}</code>
          <span class="muted"> step {s.seq}</span>
          <span class="visually-hidden">, inspect</span>
          {s.trace?.some((t) => t.result !== "allow") && <Chip tone="warn">Policy</Chip>}
        </button>
      )}
    </li>
  );
}

function Inspector({ step: s }: { step: CallLabStep }) {
  return (
    <div class="inspector-grid" data-testid="mcp-inspector">
      <dl class="facts">
        <div>
          <dt>Tool</dt>
          <dd>
            <code>{s.tool}</code>
          </dd>
        </div>
        <div>
          <dt>Called by</dt>
          <dd>{s.actor}</dd>
        </div>
        <div>
          <dt>Flow edge</dt>
          <dd>
            <code>{s.edge}</code>
          </dd>
        </div>
        <div>
          <dt>Visible to</dt>
          <dd>{s.tool && L1_TOOLS.includes(s.tool) ? "Level 1 and level 2 tokens" : "Level 2 token only"}</dd>
        </div>
      </dl>
      <div class="code-pair">
        <figure>
          <figcaption>Arguments</figcaption>
          <pre tabIndex={0}>{json(s.request)}</pre>
        </figure>
        <figure>
          <figcaption>Structured result</figcaption>
          <pre tabIndex={0}>{json(s.response)}</pre>
        </figure>
      </div>
      {s.trace ? <TraceTable trace={s.trace} caption={`Policy trace of ${s.tool ?? "the call"}`} /> : <p class="muted">No policy rule on this call.</p>}
    </div>
  );
}

function Readiness() {
  return (
    <Section id="elevenlabs" title="Voice agent readiness" aside="ElevenLabs Agents, not connected from here">
      <ul class="cards">
        <li class="card">
          <header class="card-head">
            <Icon name="tool" size={22} />
            <div>
              <h3>MCP server</h3>
              <p class="muted">Streamable HTTP at /mcp, stateless, bearer token per agent</p>
            </div>
            <Chip tone="good">Ready</Chip>
          </header>
          <p>
            Level 1 sees {L1_TOOLS.length} tools, level 2 all {ALL_TOOLS.length}. Business outcomes such as escalations are
            answers, not errors, so the agent can say them.
          </p>
        </li>
        <li class="card">
          <header class="card-head">
            <Icon name="phone" size={22} />
            <div>
              <h3>Level 1 to level 2 transfer</h3>
              <p class="muted">transfer_to_agent, with a different voice for the specialist</p>
            </div>
            <Chip tone="warn">Blueprint</Chip>
          </header>
          <p>The blueprint is in the repository. Connecting it needs the owner: an https address and a token.</p>
        </li>
        <li class="card">
          <header class="card-head">
            <Icon name="shield" size={22} />
            <div>
              <h3>Cost</h3>
              <p class="muted">Call Lab replays scripts on a copy of the CRM</p>
            </div>
            <Chip tone="good">CHF 0</Chip>
          </header>
          <p>No speech synthesis, no model calls, no ElevenLabs credits. The shared demo state stays untouched.</p>
        </li>
      </ul>
    </Section>
  );
}
