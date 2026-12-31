// How to talk to Nina, and who can be heard right now.
import type { VoiceStatus } from "../lib/voice.ts";

export type Mode = "text" | "live";

export function ModeSwitch({ mode, onMode, disabled }: { mode: Mode; onMode: (mode: Mode) => void; disabled: boolean }) {
  const button = (value: Mode, label: string) => (
    <button type="button" class="voice-agent-btn" aria-pressed={mode === value} disabled={disabled} onClick={() => onMode(value)}>
      {label}
    </button>
  );
  return (
    <div class="voice-agent-switch" role="group" aria-label="How to talk to the voice AI">
      {button("live", "Live Voice (Audio)")}
      {button("text", "Text / Sim (0 CHF)")}
    </div>
  );
}

export function LiveBar({ status, agent, onMute }: { status: VoiceStatus; agent: string; onMute: (muted: boolean) => void }) {
  const state = status.phase === "connecting" ? "connecting" : status.speaking ? "speaking" : status.muted ? "muted" : status.hearing ? "hearing" : "listening";
  const label = {
    connecting: "Connecting… allow the microphone if the browser asks",
    speaking: `${agent} is speaking`,
    muted: "Your microphone is muted",
    hearing: "You are speaking",
    listening: `${agent} is listening`,
  }[state];
  return (
    <section class="voice-live" aria-label="Live voice" data-testid="voice-live" data-state={state}>
      <i aria-hidden="true" />
      <strong>{label}</strong>
      {status.muted && state === "speaking" && <span>Your microphone is muted</span>}
      {status.phase === "live" && (
        <button type="button" class="button button-small" onClick={() => onMute(!status.muted)}>
          {status.muted ? "Unmute" : "Mute"}
        </button>
      )}
    </section>
  );
}
