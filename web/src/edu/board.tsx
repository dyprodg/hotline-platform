// /edu/board: who could take on which mandate. A team leader sees the team,
// and learners by an alias; everyone else sees the own row, which is exactly
// what the team leader sees of them.
import { useCallback, useEffect, useState } from "preact/hooks";

import { type Badge, type Board, type BoardRow, type CampaignView, eduApi, type Mandate, MANDATES, tx } from "./api.ts";
import { MANDATE_LABEL } from "./aptitude.tsx";
import { Bar, Chip, type Ctx, Failure, messageOf, Panel } from "./ui.tsx";

const BADGE: Record<Badge, { label: string; tone: "ok" | "info" | "warn" }> = {
  ready: { label: "✓ Ready", tone: "ok" },
  recommended: { label: "◆ Recommended", tone: "info" },
  developing: { label: "○ Developing", tone: "warn" },
};

const Score = ({ mandate, score, badge, evidence }: { mandate: Mandate; score: number; badge: Badge; evidence: boolean }) =>
  evidence ? (
    <span class="edu-ready">
      <strong>{score}</strong>
      <Bar value={score} label={`${MANDATE_LABEL[mandate]}: ${score} of 100`} />
      <Chip tone={BADGE[badge].tone}>{BADGE[badge].label}</Chip>
    </span>
  ) : (
    <span class="edu-note">– no data yet</span>
  );

export function BoardPage(ctx: Ctx) {
  const { pack, learner, lead } = ctx;
  const [board, setBoard] = useState<Board | null>(null);
  const [view, setView] = useState<"team" | "learners">("team");
  const [error, setError] = useState("");
  const load = useCallback(() => {
    if (lead === null) return; // the role is not known yet
    eduApi.board(pack.id, lead ? "" : learner).then(
      (b) => {
        setBoard(b);
        setError("");
      },
      (err: unknown) => setError(messageOf(err)),
    );
  }, [pack.id, learner, lead]);
  useEffect(load, [load]);

  return (
    <>
      <header class="edu-title">
        <h1>Suitability Board</h1>
        <p>{lead ? "Which mandates the team could take on next." : "Your own row, exactly as a team leader sees it."}</p>
      </header>
      <aside class="edu-banner" aria-label="Transparency for the works council (Betriebsrat)">
        <strong>◈ Betriebsrat transparency · Zero PII</strong>
        <ul>
          <li>No names, no accounts, no real customers. Learners appear under an alias that is made for this board.</li>
          <li>Transcripts and answers are never shown here, only how many calls there are.</li>
          <li>Sorted by alias, not by score. It suggests training and is not made for personnel decisions.</li>
          <li>In a small team an alias can still be guessed. Agree on the use before a pilot.</li>
        </ul>
      </aside>
      <Failure error={error} />
      {!board && !error && <p role="status">Loading…</p>}
      {board && lead && (
        <div class="edu-row">
          <div class="edu-tabs" role="group" aria-label="View">
            <button type="button" aria-pressed={view === "team"} onClick={() => setView("team")}>
              Team overview
            </button>
            <button type="button" aria-pressed={view === "learners"} onClick={() => setView("learners")}>
              Pseudonymised learners
            </button>
          </div>
          <button type="button" class="edu-btn" onClick={load}>
            Refresh
          </button>
          <span class="edu-note">
            {board.learners.length} learners · mandatory lessons {board.wbt_compliance} %
          </span>
        </div>
      )}
      {board && lead && view === "team" && (
        <Panel id="edu-team-h" title="Mandates across the team">
          <div class="edu-scroll" role="region" aria-label="Mandates across the team, table" tabIndex={0}>
            <table class="edu-table" data-testid="edu-team">
              <thead>
                <tr>
                  <th scope="col">Mandate</th>
                  <th scope="col">Average readiness</th>
                  <th scope="col">With data</th>
                  <th scope="col">Ready</th>
                  <th scope="col">Recommended</th>
                  <th scope="col">Developing</th>
                </tr>
              </thead>
              <tbody>
                {board.team.map((t) => (
                  <tr key={t.mandate}>
                    <th scope="row">{MANDATE_LABEL[t.mandate]}</th>
                    <td>
                      {t.learners > 0 ? (
                        <span class="edu-ready">
                          <strong>{t.average}</strong>
                          <Bar value={t.average} label={`${MANDATE_LABEL[t.mandate]}, average: ${t.average} of 100`} />
                        </span>
                      ) : (
                        <span class="edu-note">– no data yet</span>
                      )}
                    </td>
                    <td>{t.learners}</td>
                    <td>{t.ready}</td>
                    <td>{t.recommended}</td>
                    <td>{t.developing}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
      {board && (!lead || view === "learners") && (
        <Panel id="edu-learners-h" title={lead ? "Mandate matrix" : "My mandates"}>
          <Matrix rows={board.learners} />
        </Panel>
      )}
      <Panel id="edu-legend-h" title="How the readiness is made up">
        <p>
          0 to 100: half from the aptitude questions of the mandate, half from the best scores of the practice calls that train it. What was not tried
          counts as 0.
        </p>
        <p class="edu-row">
          <Chip tone="ok">✓ Ready</Chip> from 80 <Chip tone="info">◆ Recommended</Chip> from 50, a good candidate to train next{" "}
          <Chip tone="warn">○ Developing</Chip> below
        </p>
      </Panel>
      {ctx.author && <Campaigns {...ctx} onChange={load} />}
    </>
  );
}

function Matrix({ rows }: { rows: BoardRow[] }) {
  if (rows.length === 0) return <p class="edu-note">Nobody has trained with this pack yet.</p>;
  return (
    <div class="edu-scroll" role="region" aria-label="Mandate matrix, table" tabIndex={0}>
      <table class="edu-table" data-testid="edu-matrix">
        <thead>
          <tr>
            <th scope="col">Alias</th>
            {MANDATES.map((m) => (
              <th key={m} scope="col">
                {MANDATE_LABEL[m]}
              </th>
            ))}
            <th scope="col">Open missions</th>
            <th scope="col">Recordings</th>
            <th scope="col">Mandatory lessons</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={row.alias}>
              <th scope="row">{row.alias}</th>
              {row.mandates.map((r) => (
                <td key={r.mandate}>
                  <Score {...r} />
                </td>
              ))}
              <td>{row.open_missions}</td>
              <td>{row.recordings}</td>
              <td>{row.wbt_compliance} %</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Campaigns({ pack, lang, onChange }: Ctx & { onChange: () => void }) {
  const [list, setList] = useState<CampaignView[] | null>(null);
  const [wbt, setWbt] = useState("");
  const [due, setDue] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const load = () => eduApi.campaigns("", pack.id).then(setList);
  useEffect(() => {
    load().catch((err: unknown) => setError(messageOf(err)));
  }, [pack.id]);
  const free = pack.wbt_modules.filter((m) => !list?.some((c) => c.wbt_id === m.id));

  const create = async (event: Event) => {
    event.preventDefault();
    if (busy || !wbt) return;
    setBusy(true);
    setError("");
    try {
      // Due at the end of the day here, sent as the same moment in UTC.
      await eduApi.createCampaign(pack.id, wbt, due ? new Date(`${due}T23:59:59`).toISOString() : "");
      setWbt("");
      setDue("");
      await load();
      onChange();
    } catch (err) {
      setError(messageOf(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Panel id="edu-campaigns-h" title="Mandatory lessons">
      <p class="edu-note">A mandatory lesson is pushed to every agent of this pack who is in Sim Idle and has not passed it.</p>
      <ul class="edu-check">
        {list?.map((c) => (
          <li key={c.id}>
            <strong>{c.title}</strong>
            <span>
              <code>{c.wbt_id}</code>
              {c.due_at ? ` · due ${c.due_at.slice(0, 10)}` : " · no due date"}
            </span>
          </li>
        ))}
      </ul>
      {list && free.length > 0 && (
        <form class="edu-fields" onSubmit={create}>
          <label>
            Lesson
            <select required value={wbt} onChange={(e) => setWbt(e.currentTarget.value)}>
              <option value="">Choose…</option>
              {free.map((m) => (
                <option key={m.id} value={m.id}>
                  {tx(m.title, lang)}
                </option>
              ))}
            </select>
          </label>
          <label>
            Due (optional)
            <input type="date" value={due} onInput={(e) => setDue(e.currentTarget.value)} />
          </label>
          <button type="submit" class="edu-btn edu-btn-main" disabled={busy || !wbt}>
            Make mandatory
          </button>
        </form>
      )}
      <Failure error={error} />
    </Panel>
  );
}
