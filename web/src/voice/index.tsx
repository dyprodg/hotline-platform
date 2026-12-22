// /voice — Live AI Voice Studio.
// Call Nina Berg (Voice AI L1) and observe real-time warm handoffs to
// Alexander (Voice AI L2) in either Zero-Cost Interactive Simulator Mode OR
// ElevenLabs Live WebRTC/WebSocket when configured and permitted by the FinOps
// hard budget circuit breaker.
import { useEffect, useMemo, useRef, useState } from "preact/hooks";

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
import { follow } from "../nav.ts";
import { Chip, ErrorNote, humanize, Icon, PageHead, toneOf, TraceTable } from "../workspace/ui.tsx";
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

const QUICK_PROMPTS = [
  "Hi, I'm Luca Beispiel from Lugano, my router and TV keep dropping",
  "My postcode is 6900 and birth date 1985-10-04",
  "I'm Muster Schreinerei GmbH, you double-billed me CHF 180!",
  "Postcode 1700, birth date 1968-06-15",
  "Hi, I'm Anna Muster (3011, 1984-03-12), my bill has CHF 23.50 roaming charges",
  "Yes, please confirm that change now",
  "I'm Nora Steiner (6003, 1990-12-19) — can I upgrade to Kombi Trio?",
  "Alexander, can you approve the pending L2 case?",
] as const;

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
  const [callActive, setCallActive] = useState(false);
  const [sessionId, setSessionId] = useState("");
  const [signedInfo, setSignedInfo] = useState<SignedURLResponse | null>(null);
  const [wsState, setWsState] = useState<"idle" | "connecting" | "open" | "closed">("idle");

  const [transcript, setTranscript] = useState<TranscriptEntry[]>([]);
  const [tools, setTools] = useState<ToolEntry[]>([]);
  const [sseEvents, setSseEvents] = useState<CRMEvent[]>([]);

  const [customerId, setCustomerId] = useState("");
  const [verificationId, setVerificationId] = useState("");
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
  const wsRef = useRef<WebSocket | null>(null);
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
      if (Date.now() - lastActivityRef.current > 3000) {
        setSilenceSecs((s) => s + 1);
      }
    }, 1000);
    return () => clearInterval(timer);
  }, [callActive]);

  // Cleanup live WebSocket on unmount.
  useEffect(() => {
    return () => {
      wsRef.current?.close();
    };
  }, []);

  const refreshCustomer360 = async (cid: string) => {
    if (!cid) return;
    try {
      const ov = await crm.customer(cid);
      setOverview(ov);
    } catch {
      // Customer 360 refresh is best-effort.
    }
  };

  const speak = (text: string) => {
    if (!ttsEnabled || !ttsSupported) return;
    try {
      window.speechSynthesis.cancel();
      window.speechSynthesis.speak(new SpeechSynthesisUtterance(text));
    } catch {
      // Ignore speech errors.
    }
  };

  const startCall = async () => {
    setBusy(true);
    setError(null);
    setBookedCallId(null);
    const sid = `voice-${Date.now().toString(36)}`;
    setSessionId(sid);
    setTranscript([]);
    setTools([]);
    setCustomerId("");
    setVerificationId("");
    setOverview(null);
    setElapsedSecs(0);
    setSilenceSecs(0);
    setInTokens(0);
    setOutTokens(0);
    lastActivityRef.current = Date.now();

    try {
      const info = await arena.signedURL(agentLevel);
      setSignedInfo(info);
      setCallActive(true);

      const greetingSpeaker = agentLevel === "l2" ? "Alexander · Voice AI L2" : "Nina Berg · Voice AI L1";
      const greetingText =
        agentLevel === "l2"
          ? "Grüezi, Alexander from HelvetiaTel Voice AI Level 2 speaking. How can I assist with your escalated case?"
          : "Grüezi, Nina Berg from HelvetiaTel Voice AI (L1). How can I help you today? Tell me your name or customer ID and what happened.";

      setTranscript([
        {
          id: nextIdRef.current++,
          kind: "message",
          role: agentLevel,
          speaker: greetingSpeaker,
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

      // Connect live ElevenLabs WebSocket only when signed_url is genuinely authorized & returned.
      if (info.mode === "live_elevenlabs" && info.signed_url && typeof WebSocket !== "undefined") {
        setWsState("connecting");
        try {
          const ws = new WebSocket(info.signed_url);
          wsRef.current = ws;
          ws.onopen = () => setWsState("open");
          ws.onclose = () => setWsState("closed");
          ws.onerror = () => setWsState("closed");
          ws.onmessage = (ev) => {
            try {
              const payload = JSON.parse(String(ev.data)) as Record<string, unknown>;
              const agentResp = payload["agent_response_event"] as { agent_response?: string } | undefined;
              if (agentResp?.agent_response) {
                setTranscript((prev) => [
                  ...prev,
                  {
                    id: nextIdRef.current++,
                    kind: "message",
                    role: agentLevel,
                    speaker: greetingSpeaker,
                    text: agentResp.agent_response ?? "",
                  },
                ]);
              }
            } catch {
              // Ignore non-JSON frames.
            }
          };
        } catch {
          setWsState("closed");
        }
      }
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  const endCall = async () => {
    wsRef.current?.close();
    wsRef.current = null;
    setWsState("idle");
    setCallActive(false);

    // Record simulated session telemetry into /finops (NEVER touches live CHF budget cap!).
    if (signedInfo?.mode !== "live_elevenlabs" && sessionId) {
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
    lastActivityRef.current = Date.now();
    setBusy(true);
    setError(null);

    const turnId = nextIdRef.current++;
    setTranscript((prev) => [
      ...prev,
      { id: turnId, kind: "message", role: "caller", speaker: "Caller (You)", text: message },
    ]);
    if (textOverride === undefined) setInput("");

    // If connected to live ElevenLabs WebSocket, send user_message over socket too.
    if (signedInfo?.mode === "live_elevenlabs" && wsRef.current?.readyState === WebSocket.OPEN) {
      wsRef.current.send(JSON.stringify({ type: "user_message", text: message }));
    }

    try {
      const resp = await arena.simulateVoiceTurn({
        session_id: sessionId,
        agent_level: agentLevel,
        ...(customerId ? { customer_id: customerId } : {}),
        ...(verificationId ? { verification_id: verificationId } : {}),
        message,
      });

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
      if (nextCustomer) {
        await refreshCustomer360(nextCustomer);
      }
    } catch (e) {
      setError(e);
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
  const isLive = signedInfo?.mode === "live_elevenlabs";
  const actualCostLabel = isLive ? formatMicroCHF(simEquivMicro) : `CHF 0.000 (sim eq. ${formatMicroCHF(simEquivMicro)})`;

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
              onClick={() => setAgentLevel("l1")}
            >
              Nina Berg · Voice AI L1
            </button>
            <button
              type="button"
              class="voice-agent-btn"
              aria-pressed={agentLevel === "l2"}
              onClick={() => setAgentLevel("l2")}
            >
              Alexander · Voice AI L2
            </button>
          </div>

          {!callActive ? (
            <button type="button" class="button voice-start-btn" disabled={busy} onClick={() => void startCall()}>
              <Icon name="phone" size={18} /> Start Live Call
            </button>
          ) : (
            <button type="button" class="button voice-end-btn" onClick={() => void endCall()}>
              End Call & Log FinOps
            </button>
          )}

          <div
            class={`voice-eq${callActive ? " voice-eq-live" : ""}`}
            role="img"
            aria-label={callActive ? "Audio stream active" : "Audio idle"}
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
          <span>· {formatCount(totalTokens)} tok</span>
          <span>· {formatClock(elapsedSecs)}</span>
          <span>· {silenceSecs}s silence (-95%)</span>
        </div>
      </div>

      {/* Mode / Circuit Breaker Status Banner */}
      {signedInfo && (
        <div
          class={`voice-mode-banner${isLive ? " voice-mode-live" : !signedInfo.allowed ? " voice-mode-tripped" : ""}`}
          role="status"
          data-testid="voice-mode-banner"
        >
          <span>
            <Chip tone={isLive ? "good" : signedInfo.allowed ? "good" : "warn"}>
              {isLive ? "ElevenLabs Live WebRTC" : "Zero-Cost Interactive Simulator"}
            </Chip>{" "}
            {signedInfo.reason ?? (isLive ? `WebSocket ${wsState} · max ${signedInfo.max_call_secs ?? 0}s` : "")}
          </span>
          {signedInfo.gate && (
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

          <ol class="voice-transcript" aria-live="polite" data-testid="voice-transcript">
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
              {QUICK_PROMPTS.map((prompt) => (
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
              {speechSupported && (
                <button type="button" class="button button-small" disabled={!callActive} onClick={toggleMic}>
                  {listening ? "Stop Mic" : "Mic Dictation"}
                </button>
              )}
              {ttsSupported && (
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

            <ul class="voice-feed">
              {tools.length === 0 && <li class="empty">MCP tool calls will appear here as Nina and Alexander query the live CRM.</li>}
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
              <Chip tone={verificationId ? "good" : customerId ? "warn" : "neutral"}>
                {verificationId ? "Verified" : customerId ? "Identified" : "None"}
              </Chip>
            </header>

            {!overview ? (
              <p class="empty">
                As soon as Nina identifies or verifies a caller, their live contracts, devices, invoices, and open L2 cases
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
