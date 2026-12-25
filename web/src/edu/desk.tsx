// /edu/desk: a practice call. Pick a scenario, answer the scripted caller,
// pause to learn while the clock stands still, resume with a hint card and
// get a score that explains itself.
import { useEffect, useRef, useState } from "preact/hooks";

import {
  type ActionResult,
  type Delta,
  type Difficulty,
  EduError,
  eduApi,
  type Lang,
  LEVELS,
  type Pack,
  type PracticeSession,
  recall,
  remember,
  type Scenario,
  type Scorecard,
  type Temper,
  tx,
} from "./api.ts";
import { Link } from "./link.tsx";
import { ModulePlayer } from "./module.tsx";
import { Bar, Chip, type Ctx, Failure, LEVEL_LABEL, messageOf, Panel, Rewards, TEMPER_LABEL } from "./ui.tsx";

const LANG_LABEL: Record<Lang, string> = { de: "DE · Deutsch", fr: "FR · Français", it: "IT · Italiano", en: "EN · English" };

const ACTION_NOTE: Record<ActionResult, string> = {
  accepted: "done",
  out_of_order: "blocked: a step before it is missing",
  forbidden: "blocked: not allowed in this call",
};

export function clock(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  return `${String(Math.floor(s / 60)).padStart(2, "0")}:${String(s % 60).padStart(2, "0")}`;
}

/** Call time: the server's figure plus the time since it arrived, while the call runs. */
function useCallTime(session: PracticeSession, received: number): number {
  const running = session.state === "active" && !session.call_ended;
  const [now, setNow] = useState(received);
  useEffect(() => {
    setNow(performance.now());
    if (!running) return;
    const timer = setInterval(() => setNow(performance.now()), 500);
    return () => clearInterval(timer);
  }, [running, received]);
  return session.active_seconds + (running ? Math.max(0, (now - received) / 1000) : 0);
}

interface Live {
  session: PracticeSession;
  received: number;
}

const tabStorage = () => sessionStorage;

export function Desk(ctx: Ctx) {
  const { pack, refresh } = ctx;
  const key = `edu.session.${pack.id}`;
  const [live, setLive] = useState<Live | null>(null);
  const [delta, setDelta] = useState<Delta | null>(null);
  const [restoring, setRestoring] = useState(() => recall(key, tabStorage) !== "");
  const [error, setError] = useState("");

  const show = (session: PracticeSession) => {
    remember(key, session.id, tabStorage);
    setLive({ session, received: performance.now() });
  };

  // A reload in the middle of a call finds its way back.
  useEffect(() => {
    const id = recall(key, tabStorage);
    if (!id) return;
    let gone = false;
    eduApi
      .session(id)
      .then((session) => !gone && show(session))
      .catch((err: unknown) => {
        if (gone) return;
        if (err instanceof EduError && err.status === 404) remember(key, "", tabStorage);
        else setError(messageOf(err));
      })
      .finally(() => !gone && setRestoring(false));
    return () => {
      gone = true;
    };
  }, []);

  const scenario = live && pack.scenarios.find((s) => s.id === live.session.scenario_id);
  const leave = () => {
    remember(key, "", tabStorage);
    setLive(null);
    setDelta(null);
  };

  return (
    <>
      <header class="edu-title">
        <h1>Practice Desk</h1>
        <p>Simulated inbound calls. The caller is scripted, so the same steps always give the same score.</p>
      </header>
      <Failure error={error} />
      {restoring && <p role="status">Loading your call…</p>}
      {!restoring && !(live && scenario) && <Picker {...ctx} onStart={show} />}
      {live && scenario && live.session.state !== "finished" && (
        <Call
          pack={pack}
          scenario={scenario}
          live={live}
          onSession={show}
          onLearned={() => void refresh()}
          onFinish={(session, d) => {
            show(session);
            setDelta(d);
            void refresh();
          }}
        />
      )}
      {live && scenario && live.session.state === "finished" && live.session.scorecard && (
        <Score pack={pack} scenario={scenario} session={live.session} card={live.session.scorecard} delta={delta} onAgain={leave} />
      )}
    </>
  );
}

function Picker({ pack, lang, learner, progress, onStart }: Ctx & { onStart: (session: PracticeSession) => void }) {
  const [picked, setPicked] = useState(() => {
    const asked = new URLSearchParams(location.search).get("scenario");
    return (pack.scenarios.find((s) => s.id === asked) ?? pack.scenarios[0])?.id ?? "";
  });
  const [language, setLanguage] = useState<Lang | "">("");
  const [temper, setTemper] = useState<Temper | "">("");
  const [level, setLevel] = useState<Difficulty | "">("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const scenario = pack.scenarios.find((s) => s.id === picked);
  const persona = pack.personas.find((p) => p.id === scenario?.persona_id);
  const locked = (s: Scenario) => s.difficulty === "boss" && !progress?.unlocked_boss_scenarios.includes(s.id);

  const start = async (event: Event) => {
    event.preventDefault();
    if (!scenario || busy) return;
    setBusy(true);
    setError("");
    try {
      onStart(
        await eduApi.start({
          learner_id: learner,
          pack_id: pack.id,
          scenario_id: scenario.id,
          ...(language && { language }),
          ...(temper && { temper }),
          ...(level && scenario.difficulty !== "boss" && { difficulty: level }),
        }),
      );
    } catch (err) {
      setError(messageOf(err));
      setBusy(false);
    }
  };

  return (
    <form class="edu-picker" onSubmit={start}>
      <fieldset class="edu-calls">
        <legend>Choose a call</legend>
        {pack.scenarios.map((s) => (
          <label key={s.id} class="edu-call" data-locked={locked(s)}>
            <input type="radio" name="scenario" value={s.id} checked={picked === s.id} onChange={() => setPicked(s.id)} />
            <span class="edu-call-main">
              <strong lang={lang}>{tx(s.title, lang)}</strong>
              <span class="edu-note">
                {s.category} · target {clock(s.target_seconds)} · {s.xp_reward} XP
                {progress?.best_scores[s.id] !== undefined && ` · best ${progress.best_scores[s.id]}`}
              </span>
            </span>
            <Chip tone={s.difficulty === "boss" ? "sim" : undefined}>
              {locked(s) ? "Locked · " : ""}
              {LEVEL_LABEL[s.difficulty]}
            </Chip>
          </label>
        ))}
      </fieldset>
      {scenario && persona && (
        <Panel id="edu-brief" title="Briefing" cls="edu-brief">
          <p lang={lang}>{tx(scenario.briefing, lang)}</p>
          <p>
            <strong>{persona.name}</strong> · {persona.segment} · {persona.account_ref}
            <br />
            <span lang={lang}>{tx(persona.background, lang)}</span>
          </p>
          <div class="edu-fields">
            <label>
              Language
              <select value={language} onChange={(e) => setLanguage(e.currentTarget.value as Lang | "")}>
                <option value="">As the caller ({persona.language.toUpperCase()})</option>
                {pack.languages.map((l) => (
                  <option key={l} value={l}>
                    {LANG_LABEL[l]}
                  </option>
                ))}
              </select>
            </label>
            <label>
              Temper
              <select value={temper} onChange={(e) => setTemper(e.currentTarget.value as Temper | "")}>
                <option value="">As the caller ({TEMPER_LABEL[persona.temper]})</option>
                {pack.temper_profiles.map((t) => (
                  <option key={t.temper} value={t.temper}>
                    {TEMPER_LABEL[t.temper]}
                  </option>
                ))}
              </select>
            </label>
            <label>
              Difficulty
              <select
                value={scenario.difficulty === "boss" ? "" : level}
                disabled={scenario.difficulty === "boss"}
                onChange={(e) => setLevel(e.currentTarget.value as Difficulty | "")}
              >
                <option value="">As written ({LEVEL_LABEL[scenario.difficulty]})</option>
                {LEVELS.map((d) => (
                  <option key={d} value={d}>
                    {LEVEL_LABEL[d]}
                  </option>
                ))}
              </select>
            </label>
          </div>
          <p class="edu-note">
            {scenario.difficulty === "boss"
              ? "A boss call has a fixed difficulty."
              : "Difficulty changes how fast the caller loses patience and the target time, never the grading."}
          </p>
          <Failure error={error} />
          {locked(scenario) ? (
            <p class="edu-lock">
              ◆ This boss call is locked. <Link href="/edu/quests">See what opens it</Link>
            </p>
          ) : (
            <button type="submit" class="edu-btn edu-btn-main" disabled={busy}>
              Answer the call
            </button>
          )}
        </Panel>
      )}
    </form>
  );
}

function Call(props: {
  pack: Pack;
  scenario: Scenario;
  live: Live;
  onSession: (session: PracticeSession) => void;
  onLearned: () => void;
  onFinish: (session: PracticeSession, delta: Delta) => void;
}) {
  const { pack, scenario, live, onSession } = props;
  const { session } = live;
  const lang = session.language;
  const seconds = useCallTime(session, live.received);
  const persona = pack.personas.find((p) => p.id === scenario.persona_id);
  const modules = pack.wbt_modules.filter((m) => scenario.wbt_ids.includes(m.id));
  const paused = session.state === "paused_learning";
  const module = pack.wbt_modules.find((m) => m.id === session.paused_wbt_id);

  const [reply, setReply] = useState("");
  const [action, setAction] = useState("");
  const [lesson, setLesson] = useState(modules[0]?.id ?? "");
  const [learned, setLearned] = useState(false);
  const [hint, setHint] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const log = useRef<HTMLDivElement>(null);
  const field = useRef<HTMLTextAreaElement>(null);

  useEffect(() => {
    if (log.current) log.current.scrollTop = log.current.scrollHeight;
  }, [session.transcript.length, paused]);

  const run = async (work: () => Promise<void>) => {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await work();
    } catch (err) {
      setError(messageOf(err));
    } finally {
      setBusy(false);
    }
  };

  const send = (event?: Event) => {
    event?.preventDefault();
    if (!reply.trim() && !action) return;
    void run(async () => {
      const result = await eduApi.turn(session.id, reply, action);
      setHint(result.hint ?? "");
      setReply("");
      setAction("");
      onSession(result.session);
      field.current?.focus();
    });
  };
  const pause = () =>
    void run(async () => {
      setLearned(false);
      onSession(await eduApi.pause(session.id, lesson));
    });
  const resume = () => void run(async () => onSession(await eduApi.resume(session.id)));
  const finish = () =>
    void run(async () => {
      const result = await eduApi.finish(session.id);
      props.onFinish(result.session, result.delta);
    });

  const label = (code: string) => tx(pack.actions.find((a) => a.code === code)?.label, lang) || code;
  const last = new Map(session.actions.map((a) => [a.code, a.result]));

  return (
    <div class="edu-desk" data-state={session.state}>
      <section class="edu-status" aria-label="Call status">
        <div class="edu-timer" data-testid="edu-timer" data-frozen={paused || session.call_ended}>
          <span>{paused ? "❚❚ Clock frozen" : session.call_ended ? "Call ended" : "● On call"}</span>
          <strong role="timer" aria-label="Call time">
            {clock(seconds)}
          </strong>
          <span>target {clock(session.target_seconds)}</span>
        </div>
        <div class="edu-caller">
          <strong>{persona?.name}</strong>
          <span>
            {persona?.segment} · {persona?.account_ref}
          </span>
          <span class="edu-row">
            <Chip>{lang.toUpperCase()}</Chip>
            <Chip>{TEMPER_LABEL[session.temper]}</Chip>
            <Chip>{LEVEL_LABEL[session.difficulty]}</Chip>
          </span>
        </div>
        <div class="edu-gauge">
          <span>Patience {session.patience} %</span>
          <Bar value={session.patience} label="Patience of the caller" tone={session.patience > 50 ? "ok" : session.patience > 25 ? "warn" : "breach"} />
          <span>
            Step {session.turn_index} of {session.turns_total}
          </span>
        </div>
        {!paused && !session.call_ended && (
          <div class="edu-pause">
            {modules.length > 1 && (
              <label>
                Lesson
                <select value={lesson} lang={lang} onChange={(e) => setLesson(e.currentTarget.value)}>
                  {modules.map((m) => (
                    <option key={m.id} value={m.id}>
                      {tx(m.title, lang)}
                    </option>
                  ))}
                </select>
              </label>
            )}
            <button type="button" class="edu-btn edu-btn-learn" disabled={busy || !lesson} onClick={pause}>
              ❚❚ Pause & Learn
            </button>
            <span class="edu-note">Stops the clock. No penalty.</span>
          </div>
        )}
      </section>

      <Failure error={error} />

      {paused && module ? (
        <Panel id="edu-learn" title="Pause & Learn" cls="edu-learn" aside={<Chip tone="info">Caller on hold</Chip>}>
          <ModulePlayer
            key={module.id}
            module={module}
            pack={pack}
            lang={lang}
            submit={(answers) => eduApi.quiz(session.id, module.id, answers)}
            onResult={(result) => {
              if (!result.passed) return;
              setLearned(true);
              props.onLearned();
            }}
          />
          <div class="edu-row edu-learn-foot">
            <button type="button" class={learned ? "edu-btn edu-btn-main" : "edu-btn"} disabled={busy} onClick={resume}>
              {learned ? "▶ Resume with Hint Card" : "▶ Resume without the quiz"}
            </button>
            {!learned && <span class="edu-note">Pass the quiz to take a hint card into the call.</span>}
          </div>
        </Panel>
      ) : (
        <div class="edu-call-grid">
          <section class="edu-panel edu-talk" aria-labelledby="edu-talk-h">
            <header class="edu-panel-head">
              <h2 id="edu-talk-h">Call</h2>
              <Chip tone="sim">Simulated caller</Chip>
            </header>
            <div class="edu-log" ref={log} role="log" aria-label="Transcript" tabIndex={0}>
              <ol>
              {session.transcript.map((line, i) => (
                <li key={i} data-who={line.speaker}>
                  <span class="edu-note">
                    {line.speaker === "caller" ? persona?.name : "You"} · {clock(line.at_second)}
                  </span>
                  {line.text && <p lang={lang}>{line.text}</p>}
                  {line.action_code && (
                    <p class="edu-did">
                      ⚙ <span lang={lang}>{label(line.action_code)}</span>
                    </p>
                  )}
                </li>
              ))}
              </ol>
            </div>
            {hint && !session.call_ended && (
              <p class="edu-tip" role="status">
                <strong>Tip:</strong> <span lang={lang}>{hint}</span>
              </p>
            )}
            {session.call_ended ? (
              <div class="edu-ended" role="status">
                <strong>{session.end_reason === "resolved" ? "✓ The call is resolved." : "■ The caller has hung up."}</strong>
                <button type="button" class="edu-btn edu-btn-main" disabled={busy} onClick={finish}>
                  Show my scorecard
                </button>
              </div>
            ) : (
              <form class="edu-composer" onSubmit={send}>
                <label for="edu-reply">Your reply</label>
                <textarea
                  id="edu-reply"
                  ref={field}
                  rows={3}
                  maxLength={2000}
                  value={reply}
                  onInput={(e) => setReply(e.currentTarget.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && !e.shiftKey && !e.isComposing) send(e);
                  }}
                />
                <div class="edu-row">
                  <button type="submit" class="edu-btn edu-btn-main" disabled={busy || (!reply.trim() && !action)}>
                    {action ? (reply.trim() ? "Send reply and action" : "Run action") : "Send reply"}
                  </button>
                  <span class="edu-note">
                    {action ? (
                      <>
                        With action: <span lang={lang}>{label(action)}</span>
                      </>
                    ) : (
                      "Enter sends, Shift+Enter starts a new line."
                    )}
                  </span>
                  <button type="button" class="edu-btn edu-end" disabled={busy} onClick={finish}>
                    End call now
                  </button>
                </div>
              </form>
            )}
          </section>
          <div class="edu-side">
            {session.hint_card && (
              <section class="edu-panel edu-hint" aria-labelledby="edu-hint-h" data-testid="edu-hint">
                <h2 id="edu-hint-h">Hint card</h2>
                <strong lang={lang}>{session.hint_card.title}</strong>
                <p lang={lang}>{session.hint_card.text}</p>
              </section>
            )}
            <Panel id="edu-actions-h" title="CRM actions">
              <p class="edu-note">Pick one, then send it with your reply. Nothing here touches the real CRM.</p>
              <ul class="edu-actions">
                {pack.actions.map((a) => {
                  const result = last.get(a.code);
                  return (
                    <li key={a.code}>
                      <button
                        type="button"
                        aria-pressed={action === a.code}
                        disabled={busy || session.call_ended}
                        data-result={result}
                        onClick={() => setAction(action === a.code ? "" : a.code)}
                      >
                        <span lang={lang}>{tx(a.label, lang)}</span>
                        {result && <small>{ACTION_NOTE[result]}</small>}
                      </button>
                    </li>
                  );
                })}
              </ul>
            </Panel>
          </div>
        </div>
      )}
    </div>
  );
}

function Score(props: {
  pack: Pack;
  scenario: Scenario;
  session: PracticeSession;
  card: Scorecard;
  delta: Delta | null;
  onAgain: () => void;
}) {
  const { pack, session, card } = props;
  const lang = session.language;
  const head = useRef<HTMLHeadingElement>(null);
  useEffect(() => head.current?.focus(), []);
  const label = (code: string) => tx(pack.actions.find((a) => a.code === code)?.label, lang) || code;
  return (
    <section class="edu-panel edu-score" aria-labelledby="edu-score-h" data-testid="edu-scorecard">
      <div class="edu-score-top" data-passed={card.passed}>
        <p class="edu-score-value">
          {card.score}
          <small> / 100</small>
        </p>
        <div>
          <h2 id="edu-score-h" ref={head} tabIndex={-1}>
            {card.passed ? "✓ Passed" : "▲ Not passed yet"}
          </h2>
          <p>
            <span lang={lang}>{tx(props.scenario.title, lang)}</span> · needs {card.pass_score} · {clock(session.active_seconds)} on call
          </p>
          <p class="edu-aid">
            {session.used_learning_aid ? (
              <>
                <strong>With learning aid — no penalty</strong> · {clock(session.learning_seconds)} of learning time not counted
              </>
            ) : (
              "Without learning aid. Using it would not have cost points."
            )}
          </p>
        </div>
      </div>
      <table class="edu-table">
        <caption>How the score is made up</caption>
        <thead>
          <tr>
            <th scope="col">Criterion</th>
            <th scope="col">Result</th>
            <th scope="col">Weight</th>
            <th scope="col">Points</th>
          </tr>
        </thead>
        <tbody>
          {card.criteria.map((c) => (
            <tr key={c.id}>
              <th scope="row" lang={lang}>
                {c.label}
              </th>
              <td>
                <Bar value={c.score} label={`${c.label}: ${c.score} of 100`} tone={c.score >= 80 ? "ok" : c.score >= 50 ? "warn" : "breach"} />
                {c.score}
              </td>
              <td>{c.weight} %</td>
              <td>{((c.score * c.weight) / 100).toFixed(1)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {card.violations.length > 0 && (
        <>
          <h3>Blocked actions</h3>
          <ul>
            {card.violations.map((v, i) => (
              <li key={i}>
                <span lang={lang}>{label(v.code)}</span>: {ACTION_NOTE[v.result]}
              </li>
            ))}
          </ul>
        </>
      )}
      {card.coaching.length > 0 && (
        <>
          <h3>Coaching for the next call</h3>
          <ul lang={lang}>
            {card.coaching.map((line, i) => (
              <li key={i}>{line}</li>
            ))}
          </ul>
        </>
      )}
      {props.delta && <Rewards delta={props.delta} pack={pack} lang={lang} />}
      <div class="edu-row">
        <button type="button" class="edu-btn edu-btn-main" onClick={props.onAgain}>
          Take another call
        </button>
        <Link href="/edu/quests" class="edu-btn">
          Back to the quests
        </Link>
      </div>
    </section>
  );
}
