// /voice — Live AI Voice Studio.
// Call Nina Berg (Voice AI L1) and observe real-time warm handoffs to
// Alexander (Voice AI L2), typed against the zero-cost simulator or spoken over
// the ElevenLabs WebSocket when the FinOps circuit breaker permits it. Every
// refusal (budget, microphone, ElevenLabs) falls back to the simulator.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";

import {
  arena,
  formatClock,
  formatMicroCHF,
  type SignedURLResponse,
  type VoiceAgentLevel,
  type VoiceToolCall,
} from "../api/arena.ts";
import { crm, type CRMEvent, type CustomerOverview } from "../api/crm.ts";
import { formatCHF, formatCount } from "../format.ts";
import { type EndReason, ElevenLabsVoiceClient, VoiceError, type VoiceStatus } from "../lib/voice.ts";
import { follow } from "../nav.ts";
import { Chip, ErrorNote, humanize, Icon, PageHead, toneOf, TraceTable } from "../workspace/ui.tsx";
import { CallerPicker, CheatSheet, useCaller } from "./caller.tsx";
import { LiveBar, type Mode, ModeSwitch } from "./controls.tsx";
import "./voice.css";

interface TranscriptEntry {
  id: number;
  kind: "message" | "transfer";
  role: "caller" | "l1" | "l2";
  speaker: string;
  text: string;
  latencyMS?: number;
  inputTokens?: number;
  outputTokens?: number;
  turnMicroCHF?: number;
}

interface ToolEntry extends VoiceToolCall {
  id: number;
  turnId: number;
  agent: VoiceAgentLevel;
}

const SPEAKER = { l1: "Nina Berg · Voice AI L1", l2: "Alexander · Voice AI L2" } as const;

const END_NOTE: Record<EndReason, string> = {
  remote: "The voice AI has ended the call.",
  limit: "The call has reached the longest duration the voice budget pays for.",
  mic: "The microphone was disconnected, so the call has ended.",
};

/** CRM events after which the data of the verified customer looks different. */
const CHANGES_CUSTOMER = /^(device\.action|change\.|case\.|contract\.|invoice\.)/;

interface SpeechRecLike {
  lang: string;
  interimResults: boolean;
  onresult: ((ev: { results: ArrayLike<ArrayLike<{ transcript: string }>> }) => void) | null;
  onend: (() => void) | null;
  onerror: (() => void) | null;
  start: () => void;
  stop: () => void;
}

function createSpeechRecognition(): SpeechRecLike | null {
  if (typeof window === "undefined") return null;
  const w = window as unknown as Record<string, unknown>;
  const Ctor = (w["SpeechRecognition"] ?? w["webkitSpeechRecognition"]) as (new () => SpeechRecLike) | undefined;
  return typeof Ctor === "function" ? new Ctor() : null;
}

/** Calculates exact simulated equivalent cost in micro-CHF (Creator plan + Gemini 3.5 Flash + 95% silence discount). */
function computeSimulatedMicroCHF(durationSecs: number, silenceSecs: number, inTok: number, outTok: number): number {
  const discounted = Math.min(Math.max(0, silenceSecs - 10), durationSecs);
  const active = Math.max(0, durationSecs - discounted);
  const weightedHundredths = active * 100 + discounted * 5; // 95% silence discount
  const voiceMicroCHF = Math.round((80_000 * weightedHundredths * 880) / (60 * 100 * 1000));
  const llmMicroCHF = Math.round(((inTok * 150_000 + outTok * 600_000) * 880) / (1_000_000 * 1000));
  return voiceMicroCHF + llmMicroCHF;
}

export function Page() {
  const [agentLevel, setAgentLevel] = useState<VoiceAgentLevel>("l1");
  const [mode, setMode] = useState<Mode>("text");
  const [phase, setPhase] = useState<"idle" | "connecting" | "active">("idle");
  /** How the current or last call was held; the switch may have moved since. */
  const [live, setLive] = useState(false);
  const callActive = phase === "active";
  const caller = useCaller();
  const [sessionId, setSessionId] = useState("");
  const [signedInfo, setSignedInfo] = useState<SignedURLResponse | null>(null);
  const [voice, setVoice] = useState<VoiceStatus | null>(null);
  const [notice, setNotice] = useState("");

  const [transcript, setTranscript] = useState<TranscriptEntry[]>([]);
  const [tools, setTools] = useState<ToolEntry[]>([]);
  const [sseEvents, setSseEvents] = useState<CRMEvent[]>([]);

  const [customerId, setCustomerId] = useState("");
  const [verificationId, setVerificationId] = useState("");
  const [verified, setVerified] = useState(false);
  const [overview, setOverview] = useState<CustomerOverview | null>(null);

  const [input, setInput] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [bookedCallId, setBookedCallId] = useState<string | null>(null);

  // Live FinOps ticker counters
  const [elapsedSecs, setElapsedSecs] = useState(0);
  const [silenceSecs, setSilenceSecs] = useState(0);
  const [inTokens, setInTokens] = useState(0);
  const [outTokens, setOutTokens] = useState(0);
  const lastActivityRef = useRef<number>(Date.now());
  const nextIdRef = useRef(1);
  const clientRef = useRef<ElevenLabsVoiceClient | null>(null);
  /** The running call; answers that belong to an earlier one are dropped. */
  const callRef = useRef("");
  const transcriptRef = useRef<HTMLOListElement>(null);
  const speechRecRef = useRef<SpeechRecLike | null>(null);

  const [listening, setListening] = useState(false);
  const [ttsEnabled, setTtsEnabled] = useState(false);
  const speechSupported = useMemo(() => createSpeechRecognition() !== null, []);
  const ttsSupported = typeof window !== "undefined" && "speechSynthesis" in window;

  // Subscribe to live CRM SSE stream so every MCP/CRM/L2 edge lights up in real time.
  useEffect(() => {
    if (typeof EventSource === "undefined") return;
    const source = new EventSource("/api/v1/crm/events");
    source.addEventListener("crm", (message) => {
      try {
        const ev = JSON.parse((message as MessageEvent<string>).data) as CRMEvent;
        if (typeof ev.edge !== "string") return;
        setSseEvents((prev) => [ev, ...prev].slice(0, 18));
        onEventRef.current(ev);
      } catch {
        // Ignore malformed SSE payload.
      }
    });
    return () => source.close();
  }, []);

  // Live call duration + silence tracker (idle spans > 3s count toward silence time).
  useEffect(() => {
    if (!callActive) return;
    const timer = setInterval(() => {
      setElapsedSecs((s) => s + 1);
      if (soundRef.current) lastActivityRef.current = Date.now();
      if (Date.now() - lastActivityRef.current > 3000) {
        setSilenceSecs((s) => s + 1);
      }
    }, 1000);
    return () => clearInterval(timer);
  }, [callActive]);

  /** Releases microphone, socket and audio of a live call, and the browser's own speech. */
  const release = () => {
    const client = clientRef.current;
    clientRef.current = null;
    client?.disconnect();
    speechRecRef.current?.stop();
    if (ttsSupported) window.speechSynthesis.cancel();
  };
  // A layout effect, so that leaving the page silences the microphone at once.
  useLayoutEffect(
    () => () => {
      callRef.current = "";
      release();
    },
    [],
  );

  // The newest line stays in view.
  useLayoutEffect(() => {
    const list = transcriptRef.current;
    if (list) list.scrollTop = list.scrollHeight;
  }, [transcript]);

  const refreshCustomer360 = async (cid: string) => {
    const call = callRef.current;
    try {
      const ov = await crm.customer(cid);
      if (callRef.current === call) setOverview(ov);
    } catch {
      // Customer 360 refresh is best-effort.
    }
  };

  // In a live call the tools run between ElevenLabs and the CRM. This page
  // learns from the event stream that the voice AI has verified the caller.
  // The stream carries every call, so with a chosen identity only that counts.
  const onEventRef = useRef<(ev: CRMEvent) => void>(() => {});
  onEventRef.current = (ev) => {
    if (!clientRef.current || !ev.customer_id) return;
    if (ev.kind === "identity.verified") {
      if (ev.severity === "anomaly" || !ev.actor.startsWith("ai-voice") || (caller.callerId && ev.customer_id !== caller.callerId)) return;
      setCustomerId(ev.customer_id);
      setVerified(true);
      void refreshCustomer360(ev.customer_id);
    } else if (verified && ev.customer_id === customerId && CHANGES_CUSTOMER.test(ev.kind)) {
      void refreshCustomer360(ev.customer_id);
    }
  };
  const soundRef = useRef(false);
  soundRef.current = voice !== null && (voice.speaking || voice.hearing);

  const speak = (text: string) => {
    if (!ttsEnabled || !ttsSupported) return;
    try {
      window.speechSynthesis.cancel();
      window.speechSynthesis.speak(new SpeechSynthesisUtterance(text));
    } catch {
      // Ignore speech errors.
    }
  };

  const addLine = (role: TranscriptEntry["role"], text: string): number => {
    const id = nextIdRef.current++;
    lastActivityRef.current = Date.now();
    const speaker = role === "caller" ? "Caller (You)" : SPEAKER[role];
    setTranscript((prev) => [...prev, { id, kind: "message", role, speaker, text }]);
    return id;
  };

  const startCall = () => {
    const sid = `voice-${Date.now().toString(36)}`;
    callRef.current = sid;
    setSessionId(sid);
    setError(null);
    setNotice("");
    setBookedCallId(null);
    setSignedInfo(null);
    setTranscript([]);
    setTools([]);
    setCustomerId("");
    setVerificationId("");
    setVerified(false);
    setOverview(null);
    setElapsedSecs(0);
    setSilenceSecs(0);
    setInTokens(0);
    setOutTokens(0);
    if (mode === "live") void startLive();
    else startSim();
  };

  /** Never asks for a signed URL: that would use up a live call of the budget. */
  const startSim = () => {
    lastActivityRef.current = Date.now();
    setLive(false);
    setPhase("active");
    const greetingText =
      agentLevel === "l2"
        ? "Grüezi, Alexander from HelvetiaTel Voice AI Level 2 speaking. How can I assist with your escalated case?"
        : "Grüezi, Nina Berg from HelvetiaTel Voice AI (L1). How can I help you today? Tell me your name or customer ID and what happened.";
    setTranscript([
      {
        id: nextIdRef.current++,
        kind: "message",
        role: agentLevel,
        speaker: SPEAKER[agentLevel],
        text: greetingText,
        latencyMS: 185,
        inputTokens: 650,
        outputTokens: 32,
        turnMicroCHF: computeSimulatedMicroCHF(3, 0, 650, 32),
      },
    ]);
    setInTokens(650);
    setOutTokens(32);
    speak(greetingText);
  };

  const startLive = async () => {
    setLive(true);
    setPhase("connecting");
    const client: ElevenLabsVoiceClient = new ElevenLabsVoiceClient({
      authorize: async () => {
        const info = await arena.signedURL(agentLevel);
        if (clientRef.current === client) setSignedInfo(info);
        return info;
      },
      // No briefing: who is calling is for Nina to find out.
      variables: {},
      onStatus: (status) => clientRef.current === client && setVoice(status),
      onTranscript: (who, text) => void addLine(who === "ai" ? agentLevel : "caller", text),
      onCorrection: (text) =>
        setTranscript((prev) => {
          const at = prev.findLastIndex((line) => line.role !== "caller");
          return at < 0 ? prev : prev.with(at, { ...prev[at]!, text });
        }),
      onEnd: (reason) => {
        hangUp();
        setNotice(END_NOTE[reason]);
      },
    });
    clientRef.current = client;
    try {
      await client.connect();
      if (clientRef.current !== client) return;
      lastActivityRef.current = Date.now();
      setPhase("active");
    } catch (err) {
      if (clientRef.current !== client) return; // hung up while connecting
      clientRef.current = null;
      setVoice(null);
      setMode("text");
      setNotice(`${err instanceof VoiceError ? err.message : "The voice call cannot be opened."} The call goes on in Text / Sim (0 CHF).`);
      startSim();
    }
  };

  const hangUp = () => {
    release();
    callRef.current = "";
    setVoice(null);
    setPhase("idle");
  };

  const endCall = async () => {
    hangUp();

    // Record simulated session telemetry into /finops (NEVER touches live CHF budget cap!).
    if (!live && sessionId) {
      try {
        const booked = await arena.recordSimulatedCall({
          conversation_id: sessionId,
          agent_id: agentLevel === "l2" ? "ai-voice-l2" : "ai-voice-l1",
          ...(customerId ? { customer_id: customerId } : {}),
          label: `Live Voice Studio (${agentLevel === "l2" ? "Nina L1 → Alexander L2" : "Nina L1"})`,
          duration_secs: Math.max(elapsedSecs, 15),
          silence_secs: silenceSecs,
          input_tokens: inTokens,
          output_tokens: outTokens,
          deflected: true,
        });
        setBookedCallId(booked.id);
      } catch {
        // Non-blocking: read-only visitors may get 403 on write.
      }
    }
  };

  const sendTurn = async (textOverride?: string) => {
    const message = (textOverride ?? input).trim();
    if (!message || !callActive) return;
    const turnId = addLine("caller", message);
    if (textOverride === undefined) setInput("");

    // The real Nina answers; the simulator would run the same tools twice.
    if (clientRef.current) {
      clientRef.current.sendText(message);
      return;
    }
    const call = callRef.current;
    setBusy(true);
    setError(null);

    try {
      const resp = await arena.simulateVoiceTurn({
        session_id: sessionId,
        agent_level: agentLevel,
        ...(customerId ? { customer_id: customerId } : {}),
        ...(verificationId ? { verification_id: verificationId } : {}),
        message,
      });
      if (callRef.current !== call) return;

      const nextEntries: TranscriptEntry[] = [];
      const turnMicro = computeSimulatedMicroCHF(6, 0, resp.input_tokens, resp.output_tokens);
      nextEntries.push({
        id: nextIdRef.current++,
        kind: "message",
        role: resp.agent_level,
        speaker: resp.speaker,
        text: resp.reply,
        latencyMS: resp.latency_ms,
        inputTokens: resp.input_tokens,
        outputTokens: resp.output_tokens,
        turnMicroCHF: turnMicro,
      });

      if (resp.transferred_to_l2) {
        nextEntries.push({
          id: nextIdRef.current++,
          kind: "transfer",
          role: "l2",
          speaker: "Warm Transfer",
          text: "Warm Handoff Complete · Nina Berg (L1) → Alexander (Voice AI L2 Specialist)",
        });
        setAgentLevel("l2");
      }

      setTranscript((prev) => [...prev, ...nextEntries]);
      setInTokens((n) => n + resp.input_tokens);
      setOutTokens((n) => n + resp.output_tokens);
      speak(resp.reply);

      if (resp.tool_calls.length > 0) {
        const added = resp.tool_calls.map((tc) => ({
          ...tc,
          id: nextIdRef.current++,
          turnId,
          agent: resp.agent_level,
        }));
        setTools((prev) => [...added, ...prev]);
      }

      const nextCustomer = resp.detected_customer_id ?? customerId;
      if (resp.detected_customer_id) setCustomerId(resp.detected_customer_id);
      if (resp.verification_id) setVerificationId(resp.verification_id);
      // Naming a customer is not enough: the data opens once they are verified.
      if (resp.verification_id && nextCustomer) {
        setVerified(true);
        await refreshCustomer360(nextCustomer);
      }
    } catch (e) {
      if (callRef.current === call) setError(e);
    } finally {
      setBusy(false);
    }
  };

  const toggleMic = () => {
    if (listening) {
      speechRecRef.current?.stop();
      setListening(false);
      return;
    }
    const rec = createSpeechRecognition();
    if (!rec) return;
    rec.lang = "en-CH";
    rec.interimResults = false;
    rec.onresult = (ev) => {
      const chunk = ev.results[0]?.[0]?.transcript ?? "";
      if (chunk) setInput((prev) => (prev ? `${prev} ${chunk}` : chunk));
    };
    rec.onend = () => setListening(false);
    rec.onerror = () => setListening(false);
    speechRecRef.current = rec;
    setListening(true);
    rec.start();
  };

  const totalTokens = inTokens + outTokens;
  const simEquivMicro = computeSimulatedMicroCHF(elapsedSecs, silenceSecs, inTokens, outTokens);
  const actualCostLabel = live ? `≈ ${formatMicroCHF(simEquivMicro)} (estimate)` : `CHF 0.000 (sim eq. ${formatMicroCHF(simEquivMicro)})`;

  const { script } = caller;
  const prompts = script ? [script.opening, ...(script.verification ? [script.verification] : []), ...script.followUps] : [];
  const sounding = live ? soundRef.current : callActive;
  const blocked = signedInfo?.allowed === false;

  return (
    <div class="voice-shell" data-testid="voice-studio">
      <PageHead title="Live AI Voice Studio">
        <p>
          Call <strong>Nina Berg (Voice AI L1)</strong> and observe warm handoffs to{" "}
          <strong>Alexander (Voice AI L2)</strong> with real CRM tool mutations, live policy traces, SSE flow telemetry,
          and FinOps micro-CHF cost governance.
        </p>
      </PageHead>

      {/* Top Live Call & FinOps Header Ticker */}
      <div class="voice-header" role="region" aria-label="Voice call controls and live cost ticker">
        <div class="voice-controls">
          <div class="voice-agent-switch" role="group" aria-label="Active voice AI tier">
            <button
              type="button"
              class="voice-agent-btn"
              aria-pressed={agentLevel === "l1"}
              disabled={live && phase !== "idle"}
              onClick={() => setAgentLevel("l1")}
            >
              Nina Berg · Voice AI L1
            </button>
            <button
              type="button"
              class="voice-agent-btn"
              aria-pressed={agentLevel === "l2"}
              disabled={live && phase !== "idle"}
              onClick={() => setAgentLevel("l2")}
            >
              Alexander · Voice AI L2
            </button>
          </div>

          <ModeSwitch mode={mode} onMode={setMode} disabled={phase !== "idle"} />

          <CallerPicker choice={caller} disabled={phase !== "idle"} />

          {phase === "idle" ? (
            <button type="button" class="button voice-start-btn" disabled={busy} onClick={startCall}>
              <Icon name="phone" size={18} /> Start Live Call
            </button>
          ) : (
            <button type="button" class="button voice-end-btn" onClick={() => void endCall()}>
              {live ? "Hang Up" : "End Call & Log FinOps"}
            </button>
          )}

          <div
            class={`voice-eq${sounding ? " voice-eq-live" : ""}`}
            role="img"
            aria-label={sounding ? "Audio stream active" : "Audio idle"}
          >
            <span class="voice-eq-bar" />
            <span class="voice-eq-bar" />
            <span class="voice-eq-bar" />
            <span class="voice-eq-bar" />
            <span class="voice-eq-bar" />
          </div>
        </div>

        {/* Real-Time Header Cost Ticker */}
        <div class="voice-ticker" role="status" aria-label="Live call cost ticker" data-testid="voice-cost-ticker">
          <span class="voice-ticker-primary">{actualCostLabel}</span>
          {!live && <span>· {formatCount(totalTokens)} tok</span>}
          <span>· {formatClock(elapsedSecs)}</span>
          <span>· {silenceSecs}s silence (-95%)</span>
        </div>
      </div>

      {voice && <LiveBar status={voice} agent={SPEAKER[agentLevel]} onMute={(muted) => clientRef.current?.setMuted(muted)} />}

      {/* Mode / Circuit Breaker Status Banner */}
      {(phase !== "idle" || notice) && (
        <div
          class={`voice-mode-banner${blocked ? " voice-mode-tripped" : live ? " voice-mode-live" : ""}`}
          role="status"
          data-testid="voice-mode-banner"
        >
          <span>
            <Chip tone={blocked ? "warn" : "good"}>{live ? "ElevenLabs Live Voice" : "Zero-Cost Interactive Simulator"}</Chip>{" "}
            {notice || (live && signedInfo?.max_call_secs ? `Longest call: ${formatClock(signedInfo.max_call_secs)}` : "")}
          </span>
          {signedInfo?.gate && (
            <span class="muted">
              Budget left today: <strong>{formatCHF(signedInfo.gate.daily_remaining_rappen)}</strong> · Calls remaining:{" "}
              <strong>{signedInfo.gate.live_calls_remaining}</strong>
            </span>
          )}
        </div>
      )}

      {bookedCallId && (
        <p class="voice-summary-note" role="status" data-testid="voice-booked-note">
          Simulated call recorded as <code>{bookedCallId}</code> (CHF 0.00 live spend).{" "}
          <a href="/finops" onClick={(e) => follow(e, "/finops")}>
            Inspect in AI FinOps Center
          </a>
        </p>
      )}

      <ErrorNote error={error} />

      <CheatSheet choice={caller} canSend={callActive && !busy} onSend={(text) => void sendTurn(text)} />

      {/* 3-Panel Mission Control */}
      <div class="voice-grid">
        {/* Left/Center: Live Turn-by-Turn Transcript */}
        <section class="voice-panel" aria-label="Live turn-by-turn voice transcript">
          <header class="voice-panel-head">
            <div>
              <h2>Live Transcript</h2>
              <p class="muted">
                {callActive
                  ? `Session ${sessionId} · Active tier: ${agentLevel === "l2" ? "Alexander (L2)" : "Nina Berg (L1)"}`
                  : "Press Start Live Call to dial HelvetiaTel Voice AI"}
              </p>
            </div>
            <Chip tone={callActive ? "good" : "neutral"}>{callActive ? "Connected" : "Standby"}</Chip>
          </header>

          <ol class="voice-transcript" ref={transcriptRef} tabIndex={0} aria-label="Transcript" aria-live="polite" data-testid="voice-transcript">
            {transcript.length === 0 && (
              <li class="empty">
                No turns yet. Start a call and try one of the caller prompts below to watch Nina L1 verify, run real CRM
                diagnostics, draft credits, and warm-transfer to Alexander L2.
              </li>
            )}
            {transcript.map((item) =>
              item.kind === "transfer" ? (
                <li key={item.id} class="voice-transfer-banner" data-testid="warm-transfer-banner">
                  <Icon name="phone" size={16} /> {item.text}
                </li>
              ) : (
                <li key={item.id} class={`voice-msg voice-msg-${item.role}`}>
                  <div class="voice-msg-head">
                    <span class="voice-msg-who">{item.speaker}</span>
                    {item.latencyMS !== undefined && (
                      <span class="voice-msg-metrics">
                        <span>{item.latencyMS} ms</span>
                        <span>· {formatCount((item.inputTokens ?? 0) + (item.outputTokens ?? 0))} tok</span>
                        {item.turnMicroCHF !== undefined && <span>· {formatMicroCHF(item.turnMicroCHF)}</span>}
                      </span>
                    )}
                  </div>
                  <p>{item.text}</p>
                </li>
              ),
            )}
          </ol>

          <div>
            <p class="muted">Quick Caller Prompts:</p>
            <div class="voice-prompts" aria-label="Quick caller prompts">
              {prompts.map((prompt) => (
                <button
                  key={prompt}
                  type="button"
                  class="voice-prompt-btn"
                  disabled={!callActive || busy}
                  onClick={() => void sendTurn(prompt)}
                >
                  {prompt}
                </button>
              ))}
            </div>
          </div>

          <form
            class="voice-composer"
            onSubmit={(e) => {
              e.preventDefault();
              void sendTurn();
            }}
          >
            <label for="voice-caller-input" class="muted">
              Speak as Caller (Enter to send)
            </label>
            <input
              id="voice-caller-input"
              value={input}
              disabled={!callActive || busy}
              placeholder={callActive ? "Type or dictate what the caller says..." : "Start a call first..."}
              onInput={(e) => setInput((e.currentTarget as HTMLInputElement).value)}
            />
            <div class="actions">
              <button type="submit" class="button button-primary button-small" disabled={!callActive || busy || !input.trim()}>
                Send Utterance
              </button>
              {speechSupported && !(live && callActive) && (
                <button type="button" class="button button-small" disabled={!callActive} onClick={toggleMic}>
                  {listening ? "Stop Mic" : "Mic Dictation"}
                </button>
              )}
              {ttsSupported && !(live && callActive) && (
                <button
                  type="button"
                  class="button button-small"
                  aria-pressed={ttsEnabled}
                  onClick={() => setTtsEnabled((v) => !v)}
                >
                  {ttsEnabled ? "TTS Voice: On" : "TTS Voice: Off"}
                </button>
              )}
            </div>
          </form>
        </section>

        {/* Right Stack: Live MCP Tool Call Feed + Auto-Synced Customer 360 */}
        <div class="voice-stack">
          {/* Right Top: Live MCP Tool Call & SSE Event Feed */}
          <section class="voice-panel" aria-label="Live MCP tool call and SSE event feed" data-testid="voice-mcp-feed">
            <header class="voice-panel-head">
              <h2>MCP Tool Calls & Live SSE</h2>
              <Chip tone={tools.length > 0 ? "good" : "neutral"}>{tools.length} tool call(s)</Chip>
            </header>

            {sseEvents.length > 0 && (
              <div>
                <p class="muted">Live /api/v1/crm/events Stream:</p>
                <ul class="voice-sse-list" aria-label="Recent CRM SSE events">
                  {sseEvents.slice(0, 8).map((ev) => (
                    <li
                      key={ev.seq}
                      class={`voice-sse-pill${ev.severity === "anomaly" ? " voice-sse-anomaly" : ""}`}
                    >
                      {ev.edge} · {ev.kind}
                      {ev.case_id ? ` (${ev.case_id})` : ""}
                    </li>
                  ))}
                </ul>
              </div>
            )}

            <ul class="voice-feed" tabIndex={0} aria-label="MCP tool calls">
              {tools.length === 0 && <li class="empty">{live ? "In a live call the tools run between ElevenLabs and the CRM; their events appear above." : "MCP tool calls will appear here as Nina and Alexander query the live CRM."}</li>}
              {tools.map((tc) => (
                <li key={tc.id} class="voice-tool-item" data-testid={`voice-tool-${tc.tool}`}>
                  <div class="voice-tool-head">
                    <span>
                      <Icon name="tool" size={16} /> <code>{tc.tool}</code>{" "}
                      <span class="muted">({tc.agent.toUpperCase()})</span>
                    </span>
                    <Chip tone={toneOf(tc.outcome)}>{humanize(tc.outcome)}</Chip>
                  </div>
                  {tc.trace && tc.trace.length > 0 && <TraceTable trace={tc.trace} caption={`Policy trace: ${tc.tool}`} />}
                  <details>
                    <summary>Inspect JSON request & response</summary>
                    <div class="voice-json-grid">
                      <div>
                        <span class="muted">Request</span>
                        <pre>{JSON.stringify(tc.request, null, 2)}</pre>
                      </div>
                      <div>
                        <span class="muted">Response</span>
                        <pre>{JSON.stringify(tc.response, null, 2)}</pre>
                      </div>
                    </div>
                  </details>
                </li>
              ))}
            </ul>
          </section>

          {/* Right Bottom: Auto-Synced Live Customer 360 */}
          <section class="voice-panel" aria-label="Auto-synced Customer 360" data-testid="voice-customer-360">
            <header class="voice-panel-head">
              <div>
                <h2>Auto-Synced Customer 360</h2>
                <p class="muted">
                  {overview ? `${overview.customer.name} · ${overview.customer.id}` : "Waiting for customer identification"}
                </p>
              </div>
              <Chip tone={verified ? "good" : customerId ? "warn" : "neutral"}>
                {verified ? "Verified" : customerId ? "Identified" : "None"}
              </Chip>
            </header>

            {!overview ? (
              <p class="empty">
                As soon as Nina has verified the caller in the CRM, their live contracts, devices, invoices, and open L2 cases
                sync here automatically.
              </p>
            ) : (
              <>
                <dl class="facts">
                  <div>
                    <dt>City / Segment</dt>
                    <dd>
                      {overview.customer.city} · {humanize(overview.customer.segment)}
                    </dd>
                  </div>
                  <div>
                    <dt>Bundle</dt>
                    <dd>{overview.bundle ? `${overview.bundle.name} (${formatCHF(overview.bundle.monthly_rappen)}/mo)` : "Individual"}</dd>
                  </div>
                  <div>
                    <dt>Status</dt>
                    <dd>
                      <Chip tone={toneOf(overview.customer.status)}>{humanize(overview.customer.status)}</Chip>
                    </dd>
                  </div>
                  {verificationId && (
                    <div>
                      <dt>Verification ID</dt>
                      <dd>
                        <code>{verificationId}</code>
                      </dd>
                    </div>
                  )}
                </dl>

                <h3>Devices ({overview.devices.length})</h3>
                <ul class="voice-360-list">
                  {overview.devices.map((d) => (
                    <li key={d.id} class="voice-360-row">
                      <span>
                        <strong>{d.model}</strong> ({d.id})
                      </span>
                      <Chip tone={toneOf(d.status)}>{humanize(d.status)}</Chip>
                    </li>
                  ))}
                </ul>

                {overview.open_cases.length > 0 && (
                  <>
                    <h3>Open L2 Cases ({overview.open_cases.length})</h3>
                    <ul class="voice-360-list">
                      {overview.open_cases.map((cs) => (
                        <li key={cs.id} class="voice-360-row">
                          <span>
                            <code>{cs.id}</code> · {cs.summary}
                          </span>
                          <Chip tone="warn">{humanize(cs.status)}</Chip>
                        </li>
                      ))}
                    </ul>
                  </>
                )}

                <h3>Latest Invoices</h3>
                <ul class="voice-360-list">
                  {overview.invoices.slice(0, 3).map((inv) => (
                    <li key={inv.id} class="voice-360-row">
                      <span>
                        <code>{inv.id}</code> ({inv.period})
                      </span>
                      <span>
                        <Chip tone={toneOf(inv.status)}>{humanize(inv.status)}</Chip> {formatCHF(inv.amount_rappen)}
                      </span>
                    </li>
                  ))}
                </ul>

                <p class="links">
                  <a
                    href={`/crm?customer=${overview.customer.id}`}
                    onClick={(e) => follow(e, `/crm?customer=${overview.customer.id}`)}
                  >
                    Open {overview.customer.id} in Customer 360
                  </a>
                  {overview.open_cases.length > 0 && (
                    <a href="/queues" onClick={(e) => follow(e, "/queues")}>
                      Review in 2nd-Level Queue
                    </a>
                  )}
                </p>
              </>
            )}
          </section>
        </div>
      </div>
    </div>
  );
}
