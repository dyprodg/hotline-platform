// /edu: what the suite is, where the learner stands and the way into the
// desk, the quests and the studio.
import { Bar, type Ctx, meanMastery, Panel } from "./ui.tsx";
import { tx } from "./api.ts";
import { Link } from "./link.tsx";

export function Hub({ pack, lang, progress, learner }: Ctx) {
  const mastery = meanMastery(pack, progress);
  const next = pack.quests.find((q) => (progress?.mastery[q.id] ?? 0) < 100);
  return (
    <>
      <section class="edu-hero" aria-labelledby="edu-title">
        <p class="edu-eyebrow">Agent Edu Suite · {pack.client}</p>
        <h1 id="edu-title">Practise the hard calls before they are real</h1>
        <p class="edu-lead">
          New agents take simulated inbound calls, pause for a two-minute lesson when they are stuck, and carry on with a hint card. Every score
          can be traced back to a rule.
        </p>
        <ul class="edu-pitch">
          <li>
            <strong>0 personal data</strong>
            <span>Every caller, account and price is synthetic.</span>
          </li>
          <li>
            <strong>Works-council friendly</strong>
            <span>A pseudonym instead of a name and no ranking. Transcripts stay with you; a team leader sees readiness under an alias.</span>
          </li>
          <li>
            <strong>Help is free</strong>
            <span>Pausing to learn stops the clock and never costs points.</span>
          </li>
          <li>
            <strong>One pack per client</strong>
            <span>Products, rules and calls live in one JSON document.</span>
          </li>
        </ul>
      </section>

      <dl class="edu-kpis" data-testid="edu-kpis">
        <div>
          <dt>XP</dt>
          <dd>{progress?.xp ?? "–"}</dd>
        </div>
        <div>
          <dt>Call streak</dt>
          <dd>{progress?.streak ?? "–"}</dd>
          <dd class="edu-note">best {progress?.best_streak ?? 0} · counts calls, not days</dd>
        </div>
        <div>
          <dt>Mastery</dt>
          <dd>{progress ? `${mastery} %` : "–"}</dd>
          <dd>
            <Bar value={mastery} label="Mean mastery of all quests" />
          </dd>
        </div>
        <div>
          <dt>Calls passed</dt>
          <dd>{progress ? `${progress.sessions_passed} / ${progress.sessions_finished}` : "–"}</dd>
        </div>
      </dl>

      <nav class="edu-launch" aria-label="Quick launch">
        <Link href="/edu/workspace">
          <strong>Agent Workspace</strong>
          <span>Go ready for simulated calls, or idle and let a short lesson come to you.</span>
          <em>Open the workspace →</em>
        </Link>
        <Link href="/edu/desk">
          <strong>Practice Desk</strong>
          <span>{pack.scenarios.length} calls in {pack.languages.length} languages. Pause, learn, resume, get a score.</span>
          <em>Take a call →</em>
        </Link>
        <Link href="/edu/quests">
          <strong>Catalog Quests</strong>
          <span>
            {next ? (
              <>
                Next up: <span lang={lang}>{tx(next.title, lang)}</span> ({progress?.mastery[next.id] ?? 0} %).
              </>
            ) : (
              "Every quest of this pack is mastered."
            )}
          </span>
          <em>Open the tracks →</em>
        </Link>
        <Link href="/edu/transcripts">
          <strong>Transcripts & Missions</strong>
          <span>Replay your calls turn by turn and work on what they have shown.</span>
          <em>Look back →</em>
        </Link>
        <Link href="/edu/board">
          <strong>Suitability Board</strong>
          <span>Readiness for retention, 2nd level, tech escalation and B2B.</span>
          <em>See the mandates →</em>
        </Link>
        <Link href="/edu/studio">
          <strong>Authoring Studio</strong>
          <span>Edit products, callers, calls and lessons, or import a complete client pack.</span>
          <em>Build a pack →</em>
        </Link>
      </nav>

      <div class="edu-two">
        <Panel id="edu-pack-h" title="Training pack">
          <h3 lang={lang}>{tx(pack.title, lang)}</h3>
          <p lang={lang}>{tx(pack.description, lang)}</p>
          <p class="edu-note">
            {pack.id} · v{pack.version} · {pack.products.length} products · {pack.wbt_modules.length} modules · {pack.quests.length} quests
          </p>
          <p class="edu-note">
            Your pseudonym in this browser: <code>{learner.slice(0, 12)}…</code> Progress is kept in memory and ends with a restart or a demo reset.
          </p>
        </Panel>
        <Panel id="edu-ai-h" title="AI skeleton readiness">
          <ul class="edu-check">
            <li data-on="true">
              <strong>● Pack format and JSON Schema</strong>
              <span>A model can fill edu-pack.v1; the import checks every field.</span>
            </li>
            <li data-on="true">
              <strong>● Generator prompt</strong>
              <span>Copy it in the studio and add the client's product sheet.</span>
            </li>
            <li data-on="true">
              <strong>● Scripted caller</strong>
              <span>Deterministic, 0 CHF per call. This is what answers today.</span>
            </li>
            <li data-on="false">
              <strong>○ Voice or LLM caller</strong>
              <span>Not connected. No model is called while you practise.</span>
            </li>
          </ul>
        </Panel>
      </div>
    </>
  );
}
