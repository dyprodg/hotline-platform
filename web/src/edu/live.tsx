// What the practice desk needs to speak with the caller: the briefing of the
// voice agent, the rule that turns speech into graded steps, and the controls.
import { type Lang, type Pack, type PracticeSession, type Scenario, tx } from "./api.ts";
import { LEVEL_LABEL, TEMPER_LABEL } from "./ui.tsx";
import type { VoiceStatus } from "../lib/voice.ts";

export type Mode = "text" | "live";

/** A line of the call as the desk shows it. */
export interface Line {
  speaker: "caller" | "agent";
  text: string;
  action_code?: string;
  at_second: number;
}

const LANGUAGE: Record<Lang, string> = { de: "German", fr: "French", it: "Italian", en: "English" };

/**
 * Turns a scenario into the role of the voice agent: the variables of its
 * prompt and a briefing. ElevenLabs refuses a call that overrides prompt,
 * first message or language, so everything travels as variables and context.
 */
export function callerBrief(pack: Pack, scenario: Scenario, session: PracticeSession, history: Line[]) {
  const lang = session.language;
  const persona = pack.personas.find((p) => p.id === scenario.persona_id);
  const profile = pack.temper_profiles.find((t) => t.temper === session.temper);
  const name = persona?.name ?? "";
  const title = tx(scenario.title, lang);
  const opening = [tx(profile?.opening_line, lang), tx(scenario.opening, lang)].filter(Boolean).join(" ");
  const temper = TEMPER_LABEL[session.temper];
  const script = scenario.turns
    .slice(session.turn_index)
    .map((t, i) => `${i + 1}. While you wait for it: "${tx(t.caller_on_miss, lang)}" Once it is done: "${tx(t.caller_on_success, lang)}"`)
    .join("\n");
  const issue = `${title}. ${opening} ${tx(persona?.background, lang)}`.trim();
  const inScript = "only as given in the script of the briefing; if it is not there, say you do not have it at hand";
  return {
    variables: {
      scenario_title: title,
      customer_name: name,
      language: LANGUAGE[lang],
      temper,
      difficulty: LEVEL_LABEL[session.difficulty],
      opening_line: opening,
      // The names the prompt of the caller agent uses. Every one is sent, or
      // the agent would fall back to the details of its sample customer.
      persona_name: name,
      customer_id: persona?.account_ref ?? "",
      postal_code: inScript,
      birth_date: inScript,
      mood: temper,
      issue_brief: issue,
      hidden_constraint: "Give personal details only when you are asked for them. Never tell the agent which step comes next.",
      resolution_goal: tx(persona?.goal, lang),
    },
    context: [
      `Briefing for this call. You are ${name}, a customer who calls the hotline of ${pack.client}. Speak ${LANGUAGE[lang]} from your next sentence on, whatever language you started in.`,
      `Temper: ${temper}. Difficulty: ${LEVEL_LABEL[session.difficulty]}. When things go wrong you say things like: "${tx(profile?.irritation_line, lang)}"`,
      `Why you call: ${issue}`,
      `What you want: ${tx(persona?.goal, lang)}`,
      `Facts and lines of your script, in order. Say them in your own words and invent no other facts:\n${script}`,
      "Notes during the call tell you what the agent has done in the system. Do not end the call before a note says that it is resolved.",
      ...(history.length > 1
        ? [`The call is already running. Do not start over; go on from here:\n${history.slice(-12).map((l) => `${l.speaker === "caller" ? "You" : "Agent"}: ${l.text || `(does: ${l.action_code})`}`).join("\n")}`]
        : []),
    ].join("\n\n"),
  };
}

/** As internal/edu/engine.go compares a reply with its keywords. */
const normalize = (s: string) => s.replaceAll("’", "'").toLowerCase().split(/\s+/).join(" ").trim();

/**
 * Whether what was said so far completes the current step. In a spoken call
 * a greeting or an "mhm" is no wrong answer: speech is collected and goes to
 * the grading with the action it belongs to, or once the wording is right.
 */
export function settles(scenario: Scenario, session: PracticeSession, said: string): boolean {
  const turn = scenario.turns[session.turn_index];
  if (!turn || !said.trim()) return false;
  if (turn.expected_action) return session.actions.some((a) => a.code === turn.expected_action && a.result === "accepted");
  const text = normalize(said);
  return (turn.keywords?.[session.language] ?? []).some((k) => text.includes(normalize(k)));
}

export function ModeSwitch({ mode, onMode, disabled }: { mode: Mode; onMode: (mode: Mode) => void; disabled?: boolean }) {
  return (
    <div class="edu-mode">
      <div class="edu-tabs" role="group" aria-label="How to talk to the caller">
        <button type="button" aria-pressed={mode === "text"} disabled={disabled} onClick={() => onMode("text")}>
          Text-Sim (0 CHF)
        </button>
        <button type="button" aria-pressed={mode === "live"} disabled={disabled} onClick={() => onMode("live")}>
          Live Voice (ElevenLabs)
        </button>
      </div>
      <span class="edu-note">
        {mode === "live"
          ? "Speak with an AI caller. Your voice is sent to ElevenLabs and the minutes count against the voice budget."
          : "You type, the scripted caller answers. Nothing leaves this server."}
      </span>
    </div>
  );
}

type VoiceState = "off" | "connecting" | "hold" | "speaking" | "muted" | "listening";

const stateOf = (status: VoiceStatus | null): VoiceState => {
  if (!status) return "off";
  if (status.phase === "connecting") return "connecting";
  if (status.paused) return "hold";
  if (status.speaking) return "speaking";
  return status.muted ? "muted" : "listening";
};

/** Who can be heard right now, and the microphone switch. */
export function VoiceBar(props: { status: VoiceStatus | null; caller: string; onMute: (muted: boolean) => void; onConnect: () => void }) {
  const { status } = props;
  const state = stateOf(status);
  const label: Record<VoiceState, string> = {
    off: "Not connected",
    connecting: "Connecting… allow the microphone if the browser asks",
    hold: "❚❚ On hold: microphone off, caller waits",
    speaking: `${props.caller} is speaking`,
    muted: "Microphone muted",
    listening: status?.hearing ? "You are speaking" : "Listening to you",
  };
  return (
    <section class="edu-voice" aria-label="Live voice" data-testid="edu-voice" data-state={state} data-hearing={status?.hearing ?? false}>
      <i aria-hidden="true" />
      <strong>{label[state]}</strong>
      {status?.muted && state === "speaking" && <span class="edu-note">Microphone muted</span>}
      {!status && (
        <button type="button" class="edu-btn" onClick={props.onConnect}>
          Connect again
        </button>
      )}
      {status?.phase === "live" && !status.paused && (
        <button type="button" class="edu-btn" onClick={() => props.onMute(!status.muted)}>
          {status.muted ? "Unmute" : "Mute"}
        </button>
      )}
    </section>
  );
}
