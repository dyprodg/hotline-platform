// /edu/transcripts: recorded practice calls with a turn-by-turn replay, what
// the rubric saw in every step, and the missions the calls have led to.
import { useEffect, useRef, useState } from "preact/hooks";

import { type Ctx, Failure, Chip, LEVEL_LABEL, messageOf, Panel, TEMPER_LABEL } from "./ui.tsx";
import { eduApi, type Lang, type Mission, type MissionReason, type Pack, type Recording, type RecordingInfo, type RubricItem, tx } from "./api.ts";
import { clock } from "./desk.tsx";
import { Link, onMove, wbtPath } from "./link.tsx";

export const REASON_LABEL: Record<MissionReason, string> = {
  forbidden_action: "Forbidden action",
  out_of_order: "Action out of order",
  missed_rubric: "Missed steps",
  low_patience: "Caller lost patience",
  dead_air: "Caller hung up: dead air",
  time_overrun: "Over the target time",
};
const REPLAY_MS = 1500;

const asked = () => new URLSearchParams(location.search).get("id") ?? "";
const at = (id: string) => `/edu/transcripts?id=${id}`;

export function Transcripts({ pack, lang, learner }: Ctx) {
  const [list, setList] = useState<RecordingInfo[] | null>(null);
  const [missions, setMissions] = useState<Mission[]>([]);
  const [picked, setPicked] = useState(asked);
  const [recording, setRecording] = useState<Recording | null>(null);
  const [error, setError] = useState("");

  useEffect(() => onMove(() => setPicked(asked())), []);
  useEffect(() => {
    Promise.all([eduApi.recordings(learner, pack.id), eduApi.missions(learner, pack.id)]).then(
      ([calls, open]) => {
        setList(calls);
        setMissions(open);
      },
      (err: unknown) => setError(messageOf(err)),
    );
  }, [learner, pack.id]);

  const id = picked || list?.[0]?.id || "";
  useEffect(() => {
    if (!id) return;
    let old = false;
    setError("");
    eduApi.recording(id).then(
      (r) => !old && setRecording(r),
      (err: unknown) => {
        if (old) return;
        setRecording(null);
        setError(messageOf(err));
      },
    );
    return () => {
      old = true;
    };
  }, [id]);

  const complete = async (mission: Mission) => {
    setError("");
    try {
      await eduApi.completeMission(learner, mission.id);
      setMissions(await eduApi.missions(learner, pack.id));
    } catch (err) {
      setError(messageOf(err));
    }
  };

  return (
    <>
      <header class="edu-title">
        <h1>Transcripts & Missions</h1>
        <p>Your practice calls as text, never as sound. Only this browser can open them; a team leader sees how many there are, not what was said.</p>
      </header>
      <Failure error={error} />
      <Panel id="edu-missions-h" title="Assigned missions">
        <Missions missions={missions} pack={pack} lang={lang} onDone={(m) => void complete(m)} />
      </Panel>
      {list === null && !error && <p role="status">Loading…</p>}
      {list?.length === 0 && (
        <p class="edu-lock">
          No call is recorded yet. <Link href="/edu/desk">Take your first call</Link>
        </p>
      )}
      {list && list.length > 0 && (
        <div class="edu-records">
          <nav class="edu-panel" aria-label="Recorded calls">
            <ul>
              {list.map((r) => (
                <li key={r.id}>
                  <Link href={at(r.id)} current={r.id === id}>
                    <strong lang={lang}>{tx(r.title, lang)}</strong>
                    <span class="edu-note">
                      {r.passed ? "✓" : "▲"} {r.score} / 100 · {r.mode === "live" ? "Live voice" : "Text"} · {r.finished_at.slice(0, 16).replace("T", " ")} UTC
                    </span>
                  </Link>
                </li>
              ))}
            </ul>
          </nav>
          {recording && recording.id === id && <Replay key={id} recording={recording} pack={pack} lang={lang} />}
        </div>
      )}
    </>
  );
}

function Missions(props: { missions: Mission[]; pack: Pack; lang: Lang; onDone: (mission: Mission) => void }) {
  const { missions, pack, lang } = props;
  const open = missions.filter((m) => m.status === "open");
  const done = missions.length - open.length;
  return (
    <>
      {open.length === 0 && <p class="edu-ok">✓ No open mission.</p>}
      <ul class="edu-lib edu-missions">
        {open.map((m) => {
          const lesson = pack.wbt_modules.find((w) => w.id === m.wbt_id);
          const call = tx(pack.scenarios.find((s) => s.id === m.scenario_id)?.title, lang) || m.scenario_id;
          return (
            <li key={m.id}>
              <div>
                <strong>{REASON_LABEL[m.reason]}</strong>
                <span class="edu-row">
                  <Chip tone={m.priority === "high" ? "breach" : m.priority === "medium" ? "warn" : undefined}>Priority: {m.priority}</Chip>
                </span>
                <span>
                  In: <span lang={lang}>{call}</span>
                </span>
                <span class="edu-note">{m.details.join(" · ")}</span>
              </div>
              <div class="edu-stack">
                {lesson ? (
                  <Link href={wbtPath(pack.id, lesson.id)} class="edu-btn">
                    Learn<span class="visually-hidden">: {tx(lesson.title, lang)}</span>
                  </Link>
                ) : (
                  <Link href={`/edu/desk?scenario=${m.scenario_id}`} class="edu-btn">
                    Try again<span class="visually-hidden">: {call}</span>
                  </Link>
                )}
                <button type="button" class="edu-btn edu-btn-small" aria-label={`Mark as done: ${REASON_LABEL[m.reason]}, ${call}`} onClick={() => props.onDone(m)}>
                  Mark as done
                </button>
              </div>
            </li>
          );
        })}
      </ul>
      {done > 0 && (
        <p class="edu-note">
          {done} done, {missions.filter((m) => m.evidence === "passed").length} of them by passing the lesson or the call.
        </p>
      )}
    </>
  );
}

function Lessons({ ids, pack, lang }: { ids: string[] | undefined; pack: Pack; lang: Lang }) {
  const modules = pack.wbt_modules.filter((m) => ids?.includes(m.id));
  return modules.length === 0 ? null : (
    <span class="edu-row edu-note">
      Lesson:
      {modules.map((m) => (
        <Link key={m.id} href={wbtPath(pack.id, m.id)}>
          <span lang={lang}>{tx(m.title, lang)}</span>
        </Link>
      ))}
    </span>
  );
}

function Replay({ recording: r, pack, lang }: { recording: Recording; pack: Pack; lang: Lang }) {
  /** Turns on the screen; the replay adds them one by one. */
  const [shown, setShown] = useState(r.turns.length);
  const [playing, setPlaying] = useState(false);
  const log = useRef<HTMLDivElement>(null);
  const all = shown >= r.turns.length;
  useEffect(() => {
    if (!playing) return;
    if (all) {
      setPlaying(false);
      return;
    }
    const timer = setTimeout(() => setShown(shown + 1), REPLAY_MS);
    return () => clearTimeout(timer);
  }, [playing, shown, all]);
  useEffect(() => {
    if (!all && log.current) log.current.scrollTop = log.current.scrollHeight;
  }, [shown]);

  const label = (code: string) => tx(pack.actions.find((a) => a.code === code)?.label, r.language) || code;
  const items = (list: RubricItem[], hit: boolean) => (
    <ul class="edu-rubric" data-hit={hit}>
      {list.map((i, n) => (
        <li key={n}>
          <span>
            {hit ? "✓" : "✗"} <span lang={r.language}>{i.label}</span>
          </span>
          <span class="edu-note">
            {i.kind === "step" ? "Step" : i.kind === "action" ? "Blocked action" : "Criterion"} · {i.score} / 100
          </span>
          {!hit && <Lessons ids={i.wbt_ids} pack={pack} lang={lang} />}
        </li>
      ))}
    </ul>
  );
  return (
    <div class="edu-side" data-testid="edu-recording">
      <Panel
        id="edu-replay-h"
        title="Calibration replay"
        aside={
          <span class="edu-row">
            <Chip>{r.language.toUpperCase()}</Chip>
            <Chip>{TEMPER_LABEL[r.temper]}</Chip>
            <Chip>{LEVEL_LABEL[r.difficulty]}</Chip>
            <Chip tone="sim">{r.mode === "live" ? "Live voice" : "Text-Sim"}</Chip>
          </span>
        }
      >
        <p>
          <strong>
            {r.passed ? "✓ Passed" : "▲ Not passed"}: {r.score} / 100
          </strong>{" "}
          · needs {r.pass_score} · {clock(r.active_seconds)} of {clock(r.target_seconds)} · patience {r.patience} % at the end
        </p>
        <div class="edu-row" role="group" aria-label="Replay">
          <button
            type="button"
            class="edu-btn edu-btn-main"
            onClick={() => {
              if (!playing && all) setShown(1);
              setPlaying(!playing);
            }}
          >
            {playing ? "❚❚ Pause" : all ? "▶ Replay from the start" : "▶ Play"}
          </button>
          <button type="button" class="edu-btn" disabled={shown <= 1} onClick={() => setShown(shown - 1)}>
            ◀ Turn back
          </button>
          <button type="button" class="edu-btn" disabled={all} onClick={() => setShown(shown + 1)}>
            Next turn ▶
          </button>
          <button type="button" class="edu-btn" disabled={all} onClick={() => setShown(r.turns.length)}>
            Show all
          </button>
          <span class="edu-note">
            Turn {shown} of {r.turns.length}
          </span>
        </div>
        {r.mode === "live" && <p class="edu-note">In a live call the caller speaks freely. What you see here of the caller is the line of the script it was given.</p>}
        <div class="edu-log" ref={log} role="log" aria-label="Transcript" tabIndex={0}>
          <ol>
            {r.turns.slice(0, shown).map((t, i) => (
              <li key={i} data-who={t.speaker} data-verdict={t.verdict}>
                <span class="edu-note">
                  {t.speaker === "caller" ? "Caller" : "You"} · {clock(t.at_second)}
                </span>
                {t.verdict && <Chip tone={t.verdict === "hit" ? "ok" : "breach"}>{t.verdict === "hit" ? "✓ Rubric hit" : "✗ Rubric miss"}</Chip>}
                {t.text && <p lang={r.language}>{t.text}</p>}
                {t.action_code && (
                  <p class="edu-did">
                    ⚙ <span lang={r.language}>{label(t.action_code)}</span>
                    {t.action_result === "forbidden" ? " (not allowed)" : t.action_result === "out_of_order" ? " (too early)" : ""}
                  </p>
                )}
                {t.hint && (
                  <span class="edu-note">
                    Better: <span lang={r.language}>{t.hint}</span>
                  </span>
                )}
                <Lessons ids={t.wbt_ids} pack={pack} lang={lang} />
              </li>
            ))}
          </ol>
        </div>
      </Panel>
      <div class="edu-two">
        <Panel id="edu-miss-h" title={`Rubric misses (${r.rubric_misses.length})`}>
          {r.rubric_misses.length === 0 ? <p class="edu-ok">✓ None. A clean call.</p> : items(r.rubric_misses, false)}
        </Panel>
        <Panel id="edu-hit-h" title={`Rubric hits (${r.rubric_hits.length})`}>
          {items(r.rubric_hits, true)}
        </Panel>
      </div>
    </div>
  );
}
