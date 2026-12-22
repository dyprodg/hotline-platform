// "Act as": the agent persona the CRM pages send as X-Hotline-Persona. It is
// a simulation for the demo, not authorisation; crm-service applies the
// persona's policy, and wallboard-api decides who may sign in.
import { useEffect, useState } from "preact/hooks";

import { type AgentProfile, crm, getPersona, onPersona, setPersona } from "./api/crm.ts";

let agents: Promise<AgentProfile[]> | undefined;

/** The agent profiles, loaded once per visit. */
export function loadAgents(refresh = false): Promise<AgentProfile[]> {
  if (refresh || !agents) {
    agents = crm.agents().then(
      (page) => page.items,
      (error: unknown) => {
        agents = undefined;
        throw error;
      },
    );
  }
  return agents;
}

export const ROLE_LABELS: Record<AgentProfile["role"], string> = {
  ai_voice_l1: "Voice AI, level 1",
  ai_voice_l2: "Voice AI, level 2",
  level_1_agent: "Level 1",
  level_2_specialist: "Level 2 specialist",
  supervisor: "Supervisor",
};

/** The persona in use, kept up to date. */
export function usePersona(): string {
  const [persona, set] = useState(getPersona);
  useEffect(() => onPersona(set), []);
  return persona;
}

export function PersonaBar() {
  const persona = usePersona();
  const [list, setList] = useState<AgentProfile[] | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let live = true;
    loadAgents().then(
      (items) => {
        if (!live) return;
        setList(items);
        // Start as the first level-1 human, the usual first contact.
        if (!getPersona() || !items.some((a) => a.id === getPersona())) {
          const first = items.find((a) => a.role === "level_1_agent") ?? items[0];
          if (first) setPersona(first.id);
        }
      },
      () => live && setFailed(true),
    );
    return () => {
      live = false;
    };
  }, []);

  return (
    <div class="persona" data-testid="persona-bar">
      <label for="persona">
        Act as <span class="persona-note">(simulation persona)</span>
      </label>
      <select
        id="persona"
        value={persona}
        disabled={!list}
        onChange={(event) => setPersona((event.currentTarget as HTMLSelectElement).value)}
      >
        {!list && <option value={persona}>{failed ? "CRM not reachable" : persona || "Loading…"}</option>}
        {list?.map((a) => (
          <option key={a.id} value={a.id}>
            {a.name} · {ROLE_LABELS[a.role]}
            {a.suspended ? " · suspended" : ""}
          </option>
        ))}
      </select>
      {/* Same text whatever is picked, so nothing moves when the list arrives. */}
      <p class="persona-help">Not a login: the CRM applies this persona's policy.</p>
    </div>
  );
}
