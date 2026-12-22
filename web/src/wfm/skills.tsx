import { useMemo, useState } from "preact/hooks";

import { type Skill, type SkillCategory, wfm, type WFMAgent, type WFMSnapshot } from "../api/wfm.ts";
import { Section, TableBox } from "../ui.tsx";
import { ErrorNote } from "../workspace/ui.tsx";

const CATEGORY_ORDER: readonly SkillCategory[] = ["language", "product", "governance"];
const CATEGORY_LABEL: Record<SkillCategory, string> = {
  language: "Language",
  product: "Product",
  governance: "Governance",
};

const SHORT_SKILL: Record<string, string> = {
  "lang:de": "DE",
  "lang:fr": "FR",
  "lang:it": "IT",
  "lang:en": "EN",
  tech_fiber: "Fiber",
  tech_tv: "TV",
  mobile_ops: "Mobile",
  billing: "Billing",
  dunning: "Dunning",
  retention: "Retent.",
  business_vip: "VIP",
  onboarding: "Onboard",
  written_mail: "Written",
  l2_approval: "L2 Appr.",
};

export interface SkillsTabProps {
  snapshot: WFMSnapshot;
  onMutated: (note: string) => Promise<void>;
}

export function SkillsTab({ snapshot, onMutated }: SkillsTabProps) {
  const [teamFilter, setTeamFilter] = useState("");
  const [search, setSearch] = useState("");
  const [pendingKey, setPendingKey] = useState<string | null>(null);
  const [overrides, setOverrides] = useState<Record<string, number>>({});
  const [status, setStatus] = useState("");
  const [error, setError] = useState<unknown>(null);

  const groupedSkills = useMemo(() => {
    const groups: { category: SkillCategory; skills: Skill[] }[] = [];
    for (const cat of CATEGORY_ORDER) {
      const items = snapshot.skills.filter((s) => s.category === cat);
      if (items.length > 0) groups.push({ category: cat, skills: items });
    }
    return groups;
  }, [snapshot.skills]);

  const orderedSkills = useMemo(() => groupedSkills.flatMap((g) => g.skills), [groupedSkills]);

  const filteredAgents = useMemo(() => {
    const q = search.trim().toLowerCase();
    return snapshot.agents.filter((a) => {
      if (teamFilter && a.team_id !== teamFilter) return false;
      if (q && !a.name.toLowerCase().includes(q) && !a.id.toLowerCase().includes(q)) return false;
      return true;
    });
  }, [snapshot.agents, teamFilter, search]);

  const levelOf = (agent: WFMAgent, skillId: string): number => {
    const key = `${agent.id}::${skillId}`;
    return overrides[key] ?? agent.skills[skillId] ?? 0;
  };

  const skilledCounts = useMemo(() => {
    const counts = new Map<string, number>();
    for (const sk of orderedSkills) {
      let n = 0;
      for (const a of filteredAgents) {
        if (levelOf(a, sk.id) > 0) n++;
      }
      counts.set(sk.id, n);
    }
    return counts;
  }, [orderedSkills, filteredAgents, overrides]);

  const setLevel = async (agent: WFMAgent, skill: Skill, next: number) => {
    const key = `${agent.id}::${skill.id}`;
    setPendingKey(key);
    setError(null);
    setOverrides((prev) => ({ ...prev, [key]: next }));
    try {
      await wfm.updateAgentSkills(agent.id, { [skill.id]: next });
      setStatus(`Saved ${agent.name} · ${skill.name} = ${next === 0 ? "removed (0)" : `${next}/5`}`);
      await onMutated(`Updated skill ${skill.name} for ${agent.name} to ${next}/5.`);
      setOverrides((prev) => {
        const copy = { ...prev };
        delete copy[key];
        return copy;
      });
    } catch (err) {
      setOverrides((prev) => {
        const copy = { ...prev };
        delete copy[key];
        return copy;
      });
      setError(err);
    } finally {
      setPendingKey(null);
    }
  };

  return (
    <div data-testid="wfm-skills-tab">
      <Section
        id="wfm-skills-heading"
        title="Agent × skills proficiency matrix (0–5)"
        aside="Click any cell to cycle proficiency 0→5 (or press keys 0–5 while focused); changes save immediately"
      >
        <div class="wfm-filter-bar">
          <div class="wfm-field">
            <label for="wfm-skills-search">Search agent</label>
            <input
              id="wfm-skills-search"
              type="search"
              placeholder="Name or ID…"
              value={search}
              onInput={(e) => setSearch((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div class="wfm-field">
            <label for="wfm-skills-team">Team</label>
            <select
              id="wfm-skills-team"
              value={teamFilter}
              onChange={(e) => setTeamFilter((e.currentTarget as HTMLSelectElement).value)}
            >
              <option value="">All teams ({snapshot.agents.length} agents)</option>
              {snapshot.teams.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name} ({t.site})
                </option>
              ))}
            </select>
          </div>
          <p class="wfm-filter-count" role="status" aria-live="polite" data-testid="skills-save-status">
            {status || `${filteredAgents.length} agents × ${orderedSkills.length} telco skills`}
          </p>
        </div>

        <ErrorNote error={error} />

        <TableBox label="Agent skills proficiency matrix">
          <table class="wfm-skills-table" data-testid="skills-matrix">
            <caption class="visually-hidden">
              Proficiency ratings from 0 to 5 for each agent across all 14 skills grouped by language, product and governance
            </caption>
            <thead>
              <tr>
                <th scope="col" rowSpan={2}>
                  Agent &amp; Site
                </th>
                {groupedSkills.map((g) => (
                  <th key={g.category} scope="colgroup" colSpan={g.skills.length} class="wfm-cat-head">
                    {CATEGORY_LABEL[g.category]}
                  </th>
                ))}
              </tr>
              <tr>
                {orderedSkills.map((sk) => (
                  <th key={sk.id} scope="col" title={`${sk.name}: ${sk.description}`}>
                    <span>{SHORT_SKILL[sk.id] ?? sk.name}</span>
                    <span class="wfm-skill-count" data-testid={`skill-count-${sk.id}`}>
                      {skilledCounts.get(sk.id) ?? 0}/{filteredAgents.length}
                    </span>
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {filteredAgents.map((agent) => (
                <tr key={agent.id}>
                  <th scope="row">
                    <span>{agent.name}</span>
                    <span class="muted block">
                      {agent.team_id} · {agent.site}
                    </span>
                  </th>
                  {orderedSkills.map((sk) => {
                    const lvl = levelOf(agent, sk.id);
                    const cellKey = `${agent.id}::${sk.id}`;
                    const busy = pendingKey === cellKey;
                    return (
                      <td key={sk.id}>
                        <button
                          type="button"
                          class={`wfm-skill-btn${lvl > 0 ? ` wfm-lvl-${lvl}` : ""}`}
                          disabled={busy}
                          data-testid={`skill-${agent.id}-${sk.id}`}
                          aria-label={`${agent.name}, ${sk.name}, proficiency ${lvl} of 5. Click to set to ${(lvl + 1) % 6}`}
                          onClick={() => void setLevel(agent, sk, (lvl + 1) % 6)}
                          onKeyDown={(e) => {
                            if (/^[0-5]$/.test(e.key)) {
                              e.preventDefault();
                              void setLevel(agent, sk, Number(e.key));
                            }
                          }}
                        >
                          {lvl === 0 ? "–" : lvl}
                        </button>
                      </td>
                    );
                  })}
                </tr>
              ))}
            </tbody>
          </table>
        </TableBox>
      </Section>
    </div>
  );
}
