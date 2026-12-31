// /edu/desk: a practice call. Pick a scenario, answer the scripted caller in
// writing or speak with an AI caller, pause to learn while the clock stands
// still, resume with a hint card and get a score that explains itself. The
// score comes from the same engine in both modes.
import { useEffect, useRef, useState } from "preact/hooks";

import { AptitudeCard } from "./aptitude.tsx";
import {
  type ActionResult,
  type AptitudeQuestion,
  type Delta,
  type Difficulty,
  EduError,
  eduApi,
  type Lang,
  LEVELS,
  type Mission,
  type Pack,
  type PracticeSession,
  recall,
  remember,
  type Sandbox,
  type Scenario,
  type Scorecard,
  type Temper,
  tx,
} from "./api.ts";
import { useQuizLock } from "./guard.ts";
import { Link } from "./link.tsx";
import { callerBrief, type Line, type Mode, ModeSwitch, settles, VoiceBar } from "./live.tsx";
import { ModulePlayer } from "./module.tsx";
import { ImpatienceOption, SilenceMeter, useImpatience, useSilence } from "./silence.tsx";
import { Bar, Chip, type Ctx, Failure, LEVEL_LABEL, messageOf, Panel, Rewards, TEMPER_LABEL } from "./ui.tsx";
import { type EndReason, ElevenLabsVoiceClient, VoiceError, type VoiceStatus } from "../lib/voice.ts";

const LANG_LABEL: Record<Lang, string> = { de: "DE · Deutsch", fr: "FR · Français", it: "IT · Italiano", en: "EN · English" };

const ACTION_NOTE: Record<ActionResult, string> = {
  accepted: "done",
  out_of_order: "blocked: a step before it is missing",
  forbidden: "blocked: not allowed in this call",
};

const VOICE_END: Record<EndReason, string> = {
  remote: "The voice call has ended.",
  limit: "The voice budget for this call is used up.",
  mic: "The microphone was disconnected.",
};
const GO_ON = "The call goes on as Text-Sim (0 CHF).";
/** Time for the last words of the caller once the call is over. */
const GOODBYE_MS = 12_000;
/** Quiet after which an angry goodbye counts as said; the voice comes in pieces. */
const GOODBYE_GAP_MS = 1_500;
/** At most this many aptitude questions in one call, each after a right step. */
const MAX_APTITUDE = 2;
const APTITUDE_CHANCE = 0.5;
/** The longest reply the engine takes. */
const MAX_REPLY = 2000;

export function clock(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  return `${String(Math.floor(s / 60)).padStart(2, "0")}:${String(s % 60).padStart(2, "0")}`;
}

/** Call time: the server's figure plus the time since it arrived, while the call runs. */
function useCallTime(session: PracticeSession, received: number): number {
  const running = session.state === "active" && !session.call_ended && !session.on_break;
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
  const [missions, setMissions] = useState<Mission[]>([]);
  const [aptitude, setAptitude] = useState(() => recall("edu.aptitude") === "on");
  const [restoring, setRestoring] = useState(() => recall(key, tabStorage) !== "");
  const [error, setError] = useState("");
  // Costs money, so it is never remembered: a reload starts in Text-Sim.
  const [mode, setMode] = useState<Mode>("text");
  const [impatience, setImpatience] = useImpatience();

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
    setMissions([]);
  };

  return (
    <>
      <header class="edu-title">
        <h1>Practice Desk</h1>
        <p>Simulated inbound calls, in writing or with your voice. The same steps always give the same score.</p>
      </header>
      <Failure error={error} />
      {restoring && <p role="status">Loading your call…</p>}
      {!restoring && !(live && scenario) && (
        <Picker
          {...ctx}
          mode={mode}
          onMode={setMode}
          aptitude={aptitude}
          onAptitude={(on) => {
            setAptitude(on);
            remember("edu.aptitude", on ? "on" : "");
          }}
          impatience={impatience}
          onImpatience={setImpatience}
          onStart={show}
        />
      )}
      {live && scenario && live.session.state !== "finished" && (
        <Call
          pack={pack}
          scenario={scenario}
          live={live}
          mode={mode}
          onMode={setMode}
          aptitude={aptitude}
          impatience={impatience}
          onImpatience={setImpatience}
          learner={ctx.learner}
          onSession={show}
          onLearned={() => void refresh()}
          onFinish={(session, d, assigned) => {
            show(session);
            setDelta(d);
            setMissions(assigned);
            void refresh();
          }}
        />
      )}
      {live && scenario && live.session.state === "finished" && live.session.scorecard && (
        <Score pack={pack} scenario={scenario} session={live.session} card={live.session.scorecard} delta={delta} missions={missions} onAgain={leave} />
      )}
    </>
  );
}

interface ModeProps {
  mode: Mode;
  onMode: (mode: Mode) => void;
}

interface ImpatienceProps {
  impatience: boolean;
  onImpatience: (on: boolean) => void;
}

const sandboxKey = (pack: Pack) => `edu.sandbox.${pack.id}`;

/** A private copy of the pack: it keeps what calls have done until a reset. */
function SandboxBox({ pack, learner, onError }: { pack: Pack; learner: string; onError: (message: string) => void }) {
  const [box, setBox] = useState<Sandbox | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    const id = recall(sandboxKey(pack));
    if (!id) return;
    eduApi.sandbox(id).then(setBox, (err: unknown) => {
      if (err instanceof EduError && err.status === 404) remember(sandboxKey(pack), "");
    });
  }, [pack.id]);
  const run = async (work: () => Promise<Sandbox | null>) => {
    if (busy) return;
    setBusy(true);
    onError("");
    try {
      const next = await work();
      remember(sandboxKey(pack), next?.id ?? "");
      setBox(next);
    } catch (err) {
      onError(messageOf(err));
    } finally {
      setBusy(false);
    }
  };
  const actions = box ? Object.values(box.state.accounts).reduce((n, a) => n + a.length, 0) : 0;
  return (
    <div class="edu-sandbox" role="group" aria-label="Sandbox" data-testid="edu-sandbox">
      <span>
        <strong>{box ? "● My sandbox" : "○ No sandbox"}</strong>
        <span class="edu-note">
          {box
            ? ` v${box.template_version} · ${box.state.calls} calls · ${actions} CRM actions · reset ${box.reset_count}×`
            : " Calls play on the shared pack, which practice never changes."}
        </span>
      </span>
      <span class="edu-row">
        {box && (
          <button type="button" class="edu-btn edu-btn-small" disabled={busy} onClick={() => void run(() => eduApi.resetSandbox(box.id))}>
            Reset sandbox
          </button>
        )}
        <button type="button" class="edu-btn edu-btn-small" disabled={busy} onClick={() => void run(() => eduApi.createSandbox(learner, pack.id))}>
          {box ? "Fresh copy of the pack" : "Create my sandbox"}
        </button>
        {box && (
          <button type="button" class="edu-btn edu-btn-small" disabled={busy} onClick={() => void run(async () => null)}>
            Leave sandbox
          </button>
        )}
      </span>
    </div>
  );
}

function Picker(
  props: Ctx & ModeProps & ImpatienceProps & { aptitude: boolean; onAptitude: (on: boolean) => void; onStart: (session: PracticeSession) => void },
) {
  const { pack, lang, learner, progress, mode, onMode, onStart } = props;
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

  const start = async (event?: Event) => {
    event?.preventDefault();
    if (!scenario || busy) return;
    setBusy(true);
    setError("");
    const options = {
      learner_id: learner,
      pack_id: pack.id,
      scenario_id: scenario.id,
      ...(language && { language }),
      ...(temper && { temper }),
      ...(level && scenario.difficulty !== "boss" && { difficulty: level }),
    };
    const box = recall(sandboxKey(pack));
    try {
      const begin = async () => {
        if (!box) return eduApi.start(options);
        try {
          return await eduApi.start({ ...options, sandbox_id: box });
        } catch (err) {
          // A sandbox makes room for others or ends with a restart. The call
          // itself does not need one.
          if (!(err instanceof EduError && err.status === 404)) throw err;
          remember(sandboxKey(pack), "");
          return eduApi.start(options);
        }
      };
      onStart(await begin());
    } catch (err) {
      setError(messageOf(err));
      setBusy(false);
    }
  };

  // The workspace has answered the call already. Only once: the address must
  // not take the next call by itself.
  useEffect(() => {
    const query = new URLSearchParams(location.search);
    if (!query.has("start")) return;
    query.delete("start");
    history.replaceState(null, "", `${location.pathname}?${query}`);
    if (scenario && scenario.id === query.get("scenario") && !locked(scenario)) void start();
  }, []);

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
          <ModeSwitch mode={mode} onMode={onMode} />
          <ImpatienceOption on={props.impatience} onChange={props.onImpatience} />
          <label class="edu-option">
            <input type="checkbox" checked={props.aptitude} onChange={(e) => props.onAptitude(e.currentTarget.checked)} />
            <span>
              Ask me aptitude questions between the steps
              <span class="edu-note"> Voluntary, only in Text-Sim. They count for the suitability board, never for the call.</span>
            </span>
          </label>
          <SandboxBox pack={pack} learner={learner} onError={setError} />
          <p class="edu-note">● The call is recorded as text, for your own replay. A team leader sees that there was a call, not what was said.</p>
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

function Call(props: ModeProps & ImpatienceProps & {
  pack: Pack;
  scenario: Scenario;
  live: Live;
  aptitude: boolean;
  learner: string;
  onSession: (session: PracticeSession) => void;
  onLearned: () => void;
  onFinish: (session: PracticeSession, delta: Delta, missions: Mission[]) => void;
}) {
  const { pack, scenario, live, mode, onSession } = props;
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

  const [lines, setLines] = useState<Line[]>(session.transcript);
  const [voice, setVoice] = useState<VoiceStatus | null>(null);
  const [notice, setNotice] = useState("");
  const [question, setQuestion] = useState<AptitudeQuestion | null>(null);
  const questions = useRef(0);
  const closed = useQuizLock();
  const client = useRef<ElevenLabsVoiceClient | null>(null);
  /** What was said since the last graded step. */
  const said = useRef("");
  /** Graded steps run one after the other. */
  const steps = useRef<Promise<void>>(Promise.resolve());
  // Voice events arrive between renders and must see the newest state.
  const now = useRef({ session, seconds, lines });
  now.current = { session, seconds, lines };
  /** Set at once, not with the next render as busy is. */
  const working = useRef(false);
  /** The caller has spoken up in this silence. */
  const nudged = useRef(false);
  /** A line of the engine the AI caller is about to say in its own words. */
  const unspoken = useRef("");
  const saidGoodbye = useRef(false);

  useEffect(() => {
    if (log.current) log.current.scrollTop = log.current.scrollHeight;
  }, [lines, paused]);

  const add = (line: Omit<Line, "at_second">) => setLines((all) => [...all, { ...line, at_second: now.current.seconds }]);
  const adopt = (next: PracticeSession) => {
    now.current.session = next;
    onSession(next);
  };

  /** Requests that change the call go out one after the other. */
  const inOrder = (work: () => Promise<void>): Promise<void> => {
    const done = steps.current.then(work);
    steps.current = done.catch(() => {});
    return done;
  };

  const counting =
    props.impatience &&
    session.state === "active" &&
    !session.call_ended &&
    !session.on_break &&
    (mode === "text" || (voice?.phase === "live" && !voice.speaking && !voice.hearing));
  /** The caller reacts to the silence: asks, complains or hangs up. */
  const nudge = () =>
    void inOrder(async () => {
      const { session: before } = now.current;
      const silent = silence.seconds();
      if (working.current || before.state !== "active" || before.call_ended || silent < (before.next_silence_at ?? Infinity)) return;
      const result = await eduApi.silence(before.id, silent);
      const line = result.caller_reply;
      nudged.current ||= !!line;
      adopt(result.session);
      if (!line) return;
      add({ speaker: "caller", text: line });
      if (!client.current) return;
      unspoken.current = line;
      const then = result.session.call_ended ? "You have lost your patience: hang up right after it." : "Then wait for an answer.";
      client.current.sendContext(`The agent has said nothing for ${silent} seconds. Say this now, and nothing else: "${line}" ${then}`);
      // A note alone gives the caller no turn; three dots stand for silence.
      client.current.sendText("...");
    }).catch(() => {}); // the watchdog asks again
  const silence = useSilence({ counting, limit: session.next_silence_at, onLimit: nudge });

  /** The agent was heard. The engine learns it from the next step, or at once with `tell`. */
  const heard = (tell = false) => {
    if (now.current.session.call_ended) return;
    silence.reset();
    unspoken.current = "";
    if (!nudged.current) return;
    nudged.current = false;
    if (!tell) return;
    void inOrder(async () => {
      const { session: before } = now.current;
      if (!working.current && before.state === "active" && !before.call_ended) adopt((await eduApi.silence(before.id, 0)).session);
    }).catch(() => {});
  };

  const hangUp = () => {
    client.current?.disconnect();
    client.current = null;
    setVoice(null);
  };

  const connect = async () => {
    if (client.current) return;
    setNotice("");
    setError("");
    const back = (message: string) => {
      client.current = null;
      setVoice(null);
      setNotice(`${message} ${GO_ON}`);
      props.onMode("text");
    };
    const next: ElevenLabsVoiceClient = new ElevenLabsVoiceClient({
      authorize: eduApi.voice,
      ...callerBrief(pack, scenario, now.current.session, now.current.lines),
      onStatus: (status) => client.current === next && setVoice(status),
      onTranscript: (who, text) => {
        const speaker = who === "ai" ? "caller" : "agent";
        // A turn without a word, "...", is silence.
        if (speaker === "agent" && !/[\p{L}\p{N}]/u.test(text)) return;
        const line = unspoken.current;
        if (speaker === "caller" && line) {
          // The line is in the transcript already; this is how it was said.
          unspoken.current = "";
          setLines((all) => {
            const at = all.findLastIndex((l) => l.speaker === "caller" && l.text === line);
            return at < 0 ? all : all.with(at, { ...all[at]!, text });
          });
          return;
        }
        add({ speaker, text });
        if (speaker === "agent") void hear(text);
      },
      onCorrection: (text) =>
        setLines((all) => {
          const at = all.findLastIndex((l) => l.speaker === "caller");
          return at < 0 ? all : all.with(at, { ...all[at]!, text });
        }),
      onEnd: (reason, whilePaused) => {
        // On hold the caller may drop out; resuming calls back.
        if (reason === "remote" && (whilePaused || now.current.session.call_ended)) {
          client.current = null;
          setVoice(null);
        } else {
          back(VOICE_END[reason]);
        }
      },
    });
    client.current = next;
    try {
      await next.connect();
      // The AI caller opens the call itself.
      if (now.current.session.transcript.length === 1) setLines((all) => (all.length === 1 ? [] : all));
    } catch (err) {
      if (client.current !== next || (err instanceof VoiceError && err.code === "cancelled")) return;
      back(messageOf(err));
    }
  };

  // After a reload the question is gone, so its break ends as well.
  useEffect(() => {
    if (session.on_break) eduApi.takeBreak(session.id, false).then(adopt, () => {});
  }, []);

  /** Now and then a question between two steps; the clock stops first. */
  const maybeAsk = async (id: string) => {
    if (!props.aptitude || questions.current >= MAX_APTITUDE || Math.random() >= APTITUDE_CHANCE) return;
    try {
      adopt(await eduApi.takeBreak(id, true));
      setQuestion(await eduApi.nextAptitude(props.learner, lang));
      questions.current++;
    } catch {
      // The call matters more than the question.
      await eduApi.takeBreak(id, false).then(adopt, () => {});
    }
  };
  const endQuestion = () =>
    void run(async () => {
      setQuestion(null);
      adopt(await eduApi.takeBreak(session.id, false));
    });

  useEffect(() => {
    if (mode !== "live") return;
    setAction(""); // a click runs an action here, nothing stays picked
    if (!paused && !session.call_ended) void connect();
    return hangUp;
  }, [mode]);

  // A new way to talk, a lesson or a question starts a new silence.
  useEffect(() => heard(true), [mode, session.state, session.on_break, props.impatience]);

  // An angry caller hangs up as soon as the goodbye is out.
  const angry = session.end_reason === "silence";
  const goodbye = angry && voice?.speaking === true;
  useEffect(() => {
    if (!session.call_ended || !client.current) return;
    saidGoodbye.current ||= goodbye;
    const timer = setTimeout(hangUp, saidGoodbye.current && !goodbye ? GOODBYE_GAP_MS : GOODBYE_MS);
    return () => clearTimeout(timer);
  }, [session.call_ended, goodbye]);

  /** Grades what was said, with an action or once it completes the step. */
  const step = (code: string): Promise<void> =>
    inOrder(async () => {
      const { session: before } = now.current;
      if (before.state !== "active" || before.call_ended) return;
      if (!code && !settles(scenario, before, said.current)) return;
      const text = said.current;
      said.current = "";
      try {
        const result = await eduApi.turn(before.id, text.slice(-MAX_REPLY).trim(), code, "live");
        setHint(result.hint ?? "");
        if (code) add({ speaker: "agent", text: "", action_code: code });
        adopt(result.session);
        const done = result.action_result ? `The agent used "${label(code)}" in the system: ${ACTION_NOTE[result.action_result]}. ` : "";
        const next = result.session.call_ended
          ? result.session.end_reason === "resolved"
            ? " Your request is resolved now. Say thank you and goodbye."
            : " You have lost your patience. Say so in one sentence and hang up."
          : "";
        client.current?.sendContext(`${done}Say in your own words: "${result.caller_reply}"${next}`);
      } catch (err) {
        said.current = `${text} ${said.current}`;
        throw err;
      }
    });
  const hear = (text: string) => {
    heard(true);
    said.current = `${said.current} ${text}`.trim();
    return step("").catch((err: unknown) => setError(messageOf(err)));
  };

  const run = async (work: () => Promise<void>) => {
    if (working.current) return;
    working.current = true;
    setBusy(true);
    setError("");
    try {
      await work();
    } catch (err) {
      setError(messageOf(err));
    } finally {
      working.current = false;
      setBusy(false);
    }
  };

  const send = (event?: Event) => {
    event?.preventDefault();
    if (!reply.trim() && !action) return;
    if (mode === "live") {
      const text = reply.trim();
      client.current?.sendText(text);
      add({ speaker: "agent", text });
      setReply("");
      void hear(text);
      return;
    }
    heard();
    void run(async () => {
      await steps.current; // a line about the silence may be on its way
      const { session: before } = now.current;
      if (before.call_ended) return;
      const result = await eduApi.turn(before.id, reply, action);
      setHint(result.hint ?? "");
      setReply("");
      setAction("");
      setLines((all) => [...all, ...result.session.transcript.slice(before.transcript.length)]);
      adopt(result.session);
      if (result.turn_completed && !result.session.call_ended) await maybeAsk(session.id);
      field.current?.focus();
    });
  };
  const pause = () =>
    void run(async () => {
      setLearned(false);
      // Silence first: the lesson must not reach the caller.
      client.current?.sendContext("The agent has put you on hold. Wait in silence and stay on the line.");
      client.current?.setPaused(true);
      try {
        await steps.current;
        adopt(await eduApi.pause(session.id, lesson));
      } catch (err) {
        client.current?.setPaused(false);
        throw err;
      }
    });
  const resume = () =>
    void run(async () => {
      adopt(await eduApi.resume(session.id));
      if (mode !== "live") return;
      if (client.current) {
        client.current.setPaused(false);
        client.current.sendContext("The agent is back on the line. Go on where you left off.");
      } else {
        void connect();
      }
    });
  const finish = () =>
    void run(async () => {
      hangUp();
      await steps.current;
      if (said.current && !now.current.session.call_ended) {
        // Good wording counts even when its step was never completed.
        await eduApi.turn(session.id, said.current.slice(-MAX_REPLY).trim(), "", "live").catch(() => {});
        said.current = "";
      }
      const result = await eduApi.finish(session.id);
      props.onFinish(result.session, result.delta, result.missions ?? []);
    });

  const label = (code: string) => tx(pack.actions.find((a) => a.code === code)?.label, lang) || code;
  const last = new Map(session.actions.map((a) => [a.code, a.result]));

  return (
    <div class="edu-desk" data-state={session.state}>
      <section class="edu-status" aria-label="Call status">
        <div class="edu-timer" data-testid="edu-timer" data-frozen={paused || session.call_ended || session.on_break === true}>
          <span>{paused || session.on_break ? "❚❚ Clock frozen" : session.call_ended ? "Call ended" : "● On call"}</span>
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
          {props.impatience && !paused && !session.call_ended && (
            <SilenceMeter seconds={silence.shown} limit={session.next_silence_at} counting={counting} nudged={nudged.current} />
          )}
        </div>
        {!paused && !session.call_ended && !question && (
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

      {!paused && !session.call_ended && <ModeSwitch mode={mode} onMode={props.onMode} disabled={busy || question !== null} />}
      {!paused && !session.call_ended && <ImpatienceOption on={props.impatience} onChange={props.onImpatience} />}
      {mode === "live" && (voice || !session.call_ended) && (
        <VoiceBar
          status={voice}
          caller={persona?.name ?? "The caller"}
          onMute={(muted) => client.current?.setMuted(muted)}
          onConnect={() => void connect()}
        />
      )}
      {notice && (
        <p class="edu-tip" role="status">
          {notice}
        </p>
      )}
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
              <Chip tone="sim">{mode === "live" ? "AI caller" : "Simulated caller"}</Chip>
            </header>
            <div class="edu-log" ref={log} role="log" aria-label="Transcript" tabIndex={0}>
              <ol>
              {lines.map((line, i) => (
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
                <strong>
                  {session.end_reason === "resolved" ? "✓ The call is resolved." : angry ? "■ The caller has hung up: too much dead air." : "■ The caller has hung up."}
                </strong>
                <button type="button" class="edu-btn edu-btn-main" disabled={busy} onClick={finish}>
                  Show my scorecard
                </button>
              </div>
            ) : question ? (
              <AptitudeCard key={question.id} question={question} learner={props.learner} onDone={endQuestion} />
            ) : (
              <form class="edu-composer" onSubmit={send}>
                <label for="edu-reply">{mode === "live" ? "Speak, or type your reply" : "Your reply"}</label>
                <textarea
                  id="edu-reply"
                  ref={field}
                  rows={mode === "live" ? 1 : 3}
                  maxLength={2000}
                  value={reply}
                  onInput={(e) => setReply(e.currentTarget.value)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" && !e.shiftKey && !e.isComposing) send(e);
                  }}
                />
                <div class="edu-row">
                  <button type="submit" class="edu-btn edu-btn-main" disabled={busy || (mode === "live" && voice?.phase !== "live") || (!reply.trim() && !action)}>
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
                    {mode === "live" ? "Hang up and show my score" : "End call now"}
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
                {closed ? <p>◆ Closed while a quiz runs in another tab.</p> : <p lang={lang}>{session.hint_card.text}</p>}
              </section>
            )}
            <Panel id="edu-actions-h" title="CRM actions">
              <p class="edu-note">
                {mode === "live" ? "A click runs it at once, together with what you have said." : "Pick one, then send it with your reply."} Nothing here touches the real CRM.
              </p>
              <ul class="edu-actions">
                {pack.actions.map((a) => {
                  const result = last.get(a.code);
                  return (
                    <li key={a.code}>
                      <button
                        type="button"
                        aria-pressed={action === a.code}
                        disabled={busy || session.call_ended || question !== null}
                        data-result={result}
                        onClick={() => {
                          heard(mode === "text");
                          if (mode === "live") void run(() => step(a.code));
                          else setAction(action === a.code ? "" : a.code);
                        }}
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
  missions: Mission[];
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
      {props.missions.length > 0 && (
        <p class="edu-lock">
          ◆ This call has assigned {props.missions.length === 1 ? "1 mission" : `${props.missions.length} missions`}.{" "}
          <Link href="/edu/transcripts">See what to work on</Link>
        </p>
      )}
      {props.delta && <Rewards delta={props.delta} pack={pack} lang={lang} />}
      <div class="edu-row">
        <button type="button" class="edu-btn edu-btn-main" onClick={props.onAgain}>
          Take another call
        </button>
        {session.recording_id && (
          <Link href={`/edu/transcripts?id=${session.recording_id}`} class="edu-btn">
            Replay this call
          </Link>
        )}
        <Link href="/edu/workspace" class="edu-btn">
          Workspace
        </Link>
        <Link href="/edu/quests" class="edu-btn">
          Back to the quests
        </Link>
      </div>
    </section>
  );
}
