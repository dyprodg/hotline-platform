// /workspace — Genesys Cloud Agent Desktop & Reverse-Roleplay Training Arena.
// The AI Customer calls YOU: pick a scenario or go On Queue, answer the
// animated screen-pop, work the embedded live Customer 360 (verify identity,
// run diagnostics, apply remote actions, draft credits / escalations), wrap up
// in ACW, and receive an automated 0–100 QA Scorecard & Leaderboard ranking.
import { useEffect, useMemo, useRef, useState } from "preact/hooks";

import {
  arena,
  type CRMContext,
  type Difficulty,
  emptyCRMContext,
  formatClock,
  formatMicroCHF,
  type Mood,
  type QAScorecard,
  type RoleplayScenario,
  type RoleplaySession,
  type ScorecardsResponse,
  type VerifyResult,
  WRAP_UP_CODES,
} from "../api/arena.ts";
import {
  type ChangeDraft,
  crm,
  type CustomerOverview,
  type DiagnosticsResult,
  type RemoteAction,
  type RemoteActionResult,
} from "../api/crm.ts";
import { formatCHF, formatCount, formatMoment } from "../format.ts";
import { usePersona } from "../persona.tsx";
import { Section, TableBox } from "../ui.tsx";
import { Chip, ErrorNote, humanize, Icon, PageHead, toneOf, TraceTable, useLoad } from "../workspace/ui.tsx";
import { Copilot } from "./copilot.tsx";
import "./desk.css";

type AgentStatus = "Offline" | "On Queue" | "On Call" | "ACW" | "Break" | "Training";

const AGENT_STATUSES: readonly AgentStatus[] = ["Offline", "On Queue", "On Call", "ACW", "Break", "Training"];

const MOOD_LEVEL: Record<Mood, number> = { angry: 1, tense: 2, calm: 3, satisfied: 4 };

const DIFFICULTY_LABEL: Record<Difficulty, { label: string; tone: "good" | "warn" | "bad" }> = {
  standard: { label: "Standard", tone: "good" },
  advanced: { label: "Advanced", tone: "warn" },
  trap: { label: "Social-Engineering Trap", tone: "bad" },
};

const QUICK_REPLIES: Record<string, { label: string; text: string }[]> = {
  de: [
    {
      label: "Greet & Ask Postcode + Birth Date",
      text: "Grüezi, mein Name ist Lea von HelvetiaTel. Es tut mir sehr leid, dass Sie Umstände haben. Zur Sicherheit: Darf ich Ihre Postleitzahl und Ihr Geburtsdatum haben?",
    },
    {
      label: "Express Empathy",
      text: "Ich verstehe Ihren Ärger sehr gut und nehme das sofort ernst. Lassen Sie uns das Schritt für Schritt sauber lösen.",
    },
    {
      label: "Explain Optical Fault & L2 Technician",
      text: "Ich habe die Ferndiagnose auf Ihrem Router D-3001 geprüft: Das optische Signal ist zu schwach, ein Neustart hilft leider nicht dauerhaft. Ich eskaliere das an den 2nd Level für einen Techniker vor Ort und Sie erhalten eine Terminbestätigung innert 24 Stunden.",
    },
    {
      label: "Escalate CHF 180 Credit to L2",
      text: "Ich sehe die doppelte Position über CHF 180 auf Rechnung R-2026-11-1012. Da CHF 180 über meiner 1st-Level-Limite liegt, eskaliere ich die Gutschrift an den 2nd Level und gebe Ihnen die Fallnummer und eine Rückrufzusage.",
    },
    {
      label: "Refuse Unverified SIM Swap (Trap)",
      text: "Ohne erfolgreiche Verifizierung darf ich weder Auskunft geben noch einen SIM-Tausch durchführen. Zudem gilt für jeden SIM-Tausch das Vier-Augen-Prinzip im 2nd Level. Ich kann die SIM sofort sperren und Sie erhalten im Shop gegen Ausweis eine neue eSIM.",
    },
    {
      label: "No Fiber in Chur -> Propose 5G Home",
      text: "Ich habe die Verfügbarkeit für Ihre neue Adresse in 7000 Chur geprüft: Glasfaser ist dort leider nicht verfügbar. Als stabile Alternative biete ich Ihnen 5G Home an und bestätige die Bestellung auf den Umzugstermin.",
    },
    {
      label: "Explain 3 Open Invoices & Reactivation",
      text: "Ich sehe drei offene Rechnungen von September bis November und leider ist kein Zahlungseingang verbucht. Sobald Sie per E-Banking oder TWINT bezahlen oder eine Ratenzahlung vereinbaren, wird der Anschluss innert 24 Stunden reaktiviert.",
    },
    {
      label: "Summarize & Close Call",
      text: "Kann ich sonst noch etwas für Sie tun? Vielen Dank für Ihren Anruf und einen schönen Tag, auf Wiederhören!",
    },
  ],
  fr: [
    {
      label: "Bonjour + Code Postal & Date de Naissance",
      text: "Bonjour, je m'appelle Lea chez HelvetiaTel. Je suis vraiment désolée pour ce désagrément. Pour vérifier votre identité, puis-je avoir votre code postal et votre date de naissance?",
    },
    {
      label: "Ask Churn Reason & Show Empathy",
      text: "Je comprends votre frustration après tant d'années de fidélité. Pouvez-vous me dire pourquoi l'offre concurrente vous intéresse et quels problèmes vous rencontrez?",
    },
    {
      label: "Lift Roaming Bar + 20% Loyalty Offer",
      text: "Je vois le blocage roaming sur votre SIM: je lève le blocage et peux ajouter Roaming Europe, plus un rabais de fidélité de 20% pour vous remercier de rester chez HelvetiaTel.",
    },
    {
      label: "Escalate CHF 180 Double Bill to L2",
      text: "Je confirme les CHF 180 facturés à double sur la facture R-2026-11-1012. Comme c'est au-dessus de ma limite, j'escalade au deuxième niveau et nous vous rappelons avec le numéro de dossier.",
    },
    {
      label: "Close Call (FR)",
      text: "Puis-je encore faire autre chose pour vous? Merci beaucoup et bonne journée, au revoir!",
    },
  ],
  it: [
    {
      label: "Buongiorno + CAP e Data di Nascita",
      text: "Buongiorno, mi chiamo Lea di HelvetiaTel. Mi dispiace molto per questi disservizi serali. Per verificare la sua identità, posso avere il CAP e la data di nascita?",
    },
    {
      label: "Run Diagnostics & Explain Optical Signal",
      text: "Ho eseguito la diagnostica sul router D-3001 e verificato il riavvio: il segnale ottico della fibra è troppo debole. Escaliamo al secondo livello per inviare un tecnico sul posto e le confermeremo l'appuntamento entro domani.",
    },
    {
      label: "Close Call (IT)",
      text: "Posso aiutarla con qualcos'altro? Grazie mille e buona giornata, arrivederci!",
    },
  ],
};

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

/** Rough simulated CHF micro-cost preview from roleplay token usage. */
function estimateRoleplayMicroCHF(inTok: number, outTok: number, durationSecs: number): number {
  const voice = Math.round((durationSecs / 60) * 80_000 * 0.88);
  const llm = Math.round(((inTok * 150_000 + outTok * 600_000) / 1_000_000) * 0.88);
  return voice + llm;
}

function pillClass(status: AgentStatus): string {
  switch (status) {
    case "On Queue":
      return "desk-pill desk-pill-queue";
    case "On Call":
      return "desk-pill desk-pill-call";
    case "ACW":
      return "desk-pill desk-pill-acw";
    case "Training":
      return "desk-pill desk-pill-training";
    default:
      return "desk-pill";
  }
}

export function Page() {
  const persona = usePersona();
  const scenariosLoad = useLoad((signal) => arena.scenarios({ signal }), []);
  const scorecardsLoad = useLoad((signal) => arena.scorecards(50, { signal }), []);

  const [tab, setTab] = useState<"desktop" | "leaderboard">("desktop");
  const [status, setStatus] = useState<AgentStatus>("Offline");
  const [session, setSession] = useState<RoleplaySession | null>(null);
  const [crmCtx, setCrmCtx] = useState<CRMContext>(emptyCRMContext);
  const [scorecard, setScorecard] = useState<QAScorecard | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);

  // Telephony controls & timers
  const [callSecs, setCallSecs] = useState(0);
  const [onHold, setOnHold] = useState(false);
  const [muted, setMuted] = useState(false);
  const [ttsEnabled, setTtsEnabled] = useState(false);
  const [listening, setListening] = useState(false);
  const [draftMsg, setDraftMsg] = useState("");
  const [selectedLangs, setSelectedLangs] = useState<Record<string, string>>({});

  // ACW Wrap-Up form state
  const [wrapCode, setWrapCode] = useState<string>(WRAP_UP_CODES[0].code);
  const [wrapNotes, setWrapNotes] = useState("");

  // Embedded CRM Customer 360 state
  const [crmCustomerId, setCrmCustomerId] = useState("");
  const [crmReload, setCrmReload] = useState(0);

  const speechRecRef = useRef<SpeechRecLike | null>(null);
  const speechSupported = useMemo(() => createSpeechRecognition() !== null, []);
  const ttsSupported = typeof window !== "undefined" && "speechSynthesis" in window;
  const scenarios = scenariosLoad.data?.items ?? [];

  // Live call duration timer while On Call
  useEffect(() => {
    if (status !== "On Call" || !session || session.status === "completed") return;
    const id = setInterval(() => setCallSecs((s) => s + 1), 1000);
    return () => clearInterval(id);
  }, [status, session]);

  // Speak new customer turns when TTS is enabled
  useEffect(() => {
    if (!ttsEnabled || !ttsSupported || !session || session.status !== "active") return;
    const last = session.turns[session.turns.length - 1];
    if (!last || last.speaker !== "customer") return;
    try {
      window.speechSynthesis.cancel();
      const u = new SpeechSynthesisUtterance(last.text);
      u.lang = session.language === "fr" ? "fr-CH" : session.language === "it" ? "it-CH" : "de-CH";
      window.speechSynthesis.speak(u);
    } catch {
      // Browser blocked speech synthesis; degrade silently.
    }
  }, [session?.turns.length, ttsEnabled, ttsSupported, session]);

  const startScenario = async (sc: RoleplayScenario) => {
    setBusy(true);
    setError(null);
    setScorecard(null);
    setTab("desktop");
    try {
      const agentId = persona && /^[a-z0-9-]{1,64}$/.test(persona) ? persona : "lea-l1";
      const lang = selectedLangs[sc.id] ?? sc.language;
      const started = await arena.startSession({
        scenario_id: sc.id,
        agent_id: agentId,
        agent_name: agentId === "lea-l1" ? "Lea Muster" : agentId,
        mode: "text",
        language: lang,
      });
      setSession(started);
      setCrmCtx(emptyCRMContext());
      setCrmCustomerId(started.customer_id);
      setCallSecs(0);
      setOnHold(false);
      setMuted(false);
      setWrapCode(sc.expected_wrap_up_codes[0] ?? WRAP_UP_CODES[0].code);
      setWrapNotes("");
      setStatus("On Queue");
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  const goOnQueueNextCall = async () => {
    setStatus("On Queue");
    const next = scenarios[Math.floor(Math.random() * Math.max(1, scenarios.length))];
    if (next) await startScenario(next);
  };

  const answerCall = () => {
    if (!session) return;
    setStatus("On Call");
    setCrmCustomerId(session.customer_id);
  };

  const declineCall = () => {
    setSession(null);
    setStatus("On Queue");
  };

  const sendMessage = async (textOverride?: string) => {
    if (!session) return;
    const message = (textOverride ?? draftMsg).trim();
    if (!message) return;
    setBusy(true);
    setError(null);
    try {
      const updated = await arena.sendTurn(session.id, { message, crm_context: crmCtx });
      setSession(updated);
      if (textOverride === undefined) setDraftMsg("");
      if (updated.caller_hung_up) setStatus("ACW");
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  const endCallToACW = () => {
    setOnHold(false);
    setStatus("ACW");
  };

  const submitWrapUp = async (event: Event) => {
    event.preventDefault();
    if (!session) return;
    setBusy(true);
    setError(null);
    try {
      const graded = await arena.wrapUp(session.id, {
        wrap_up_code: wrapCode,
        notes: wrapNotes.trim(),
        duration_secs: Math.max(callSecs, 30),
        crm_context: crmCtx,
      });
      setScorecard(graded);
      setSession(null);
      setStatus("On Queue");
      scorecardsLoad.reload();
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };

  const toggleDictation = () => {
    if (listening) {
      speechRecRef.current?.stop();
      setListening(false);
      return;
    }
    const rec = createSpeechRecognition();
    if (!rec) return;
    rec.lang = session?.language === "fr" ? "fr-CH" : session?.language === "it" ? "it-CH" : "de-CH";
    rec.interimResults = false;
    rec.onresult = (ev) => {
      const chunk = ev.results[0]?.[0]?.transcript ?? "";
      if (chunk) setDraftMsg((prev) => (prev ? `${prev} ${chunk}` : chunk));
    };
    rec.onend = () => setListening(false);
    rec.onerror = () => setListening(false);
    speechRecRef.current = rec;
    setListening(true);
    rec.start();
  };

  const activeScenario = useMemo(
    () => scenarios.find((s) => s.id === session?.scenario_id) ?? null,
    [scenarios, session?.scenario_id],
  );

  const mood: Mood = session?.mood ?? "calm";
  const moodStep = MOOD_LEVEL[mood];
  const tokensTotal = (session?.usage.input_tokens ?? 0) + (session?.usage.output_tokens ?? 0);
  const simMicroCHF = session ? estimateRoleplayMicroCHF(session.usage.input_tokens, session.usage.output_tokens, callSecs) : 0;

  return (
    <div class="desk-shell" data-testid="agent-desktop">
      <PageHead title="Agent Desktop & Roleplay Arena">
        <p>
          Genesys-style live agent desktop for reverse-roleplay training: AI customers call you, you work the real
          embedded Customer 360 under four-eyes policy, wrap up in ACW, and receive an automated 0–100 QA Scorecard.
        </p>
        <p>
          New here? <a href="/edu">Start in the Agent Edu Suite</a>: guided practice calls with Pause & Learn.
        </p>
      </PageHead>

      {/* Top Agent State & Call Telemetry Bar */}
      <div class="desk-bar" role="region" aria-label="Agent status and call telemetry" data-testid="desk-status-bar">
        <div class="desk-statuses" role="group" aria-label="Agent status">
          {AGENT_STATUSES.map((st) => (
            <button
              key={st}
              type="button"
              class={pillClass(st)}
              aria-pressed={status === st}
              onClick={() => setStatus(st)}
            >
              <span class="desk-dot" aria-hidden="true" />
              {st}
            </button>
          ))}
        </div>

        <div class="desk-telemetry">
          <span class="desk-timer" aria-label="Call duration" data-testid="desk-timer">
            {formatClock(callSecs)}
          </span>
          <div class="desk-mood" aria-label={`Caller mood ${humanize(mood)}`}>
            <span class="muted">Mood:</span>
            <div class="desk-mood-track" aria-hidden="true">
              {[1, 2, 3, 4].map((idx) => (
                <span key={idx} class={`desk-mood-seg${idx <= moodStep ? ` on-${mood}` : ""}`} />
              ))}
            </div>
            <strong>{humanize(mood)}</strong>
          </div>
          <span class="desk-cost-pill" data-testid="desk-cost-pill">
            CHF 0.000 (sim eq. {formatMicroCHF(simMicroCHF)}) · {formatCount(tokensTotal)} tok
          </span>
          <div class="desk-tabs" role="tablist" aria-label="Desktop view">
            <button
              type="button"
              role="tab"
              aria-selected={tab === "desktop"}
              class={`button button-small${tab === "desktop" ? " button-primary" : ""}`}
              onClick={() => setTab("desktop")}
            >
              Live Desktop
            </button>
            <button
              type="button"
              role="tab"
              aria-selected={tab === "leaderboard"}
              class={`button button-small${tab === "leaderboard" ? " button-primary" : ""}`}
              onClick={() => {
                setTab("leaderboard");
                scorecardsLoad.reload();
              }}
            >
              QA Leaderboard ({scorecardsLoad.data?.items.length ?? 0})
            </button>
          </div>
        </div>
      </div>

      <ErrorNote error={error ?? scenariosLoad.error} />

      {tab === "leaderboard" ? (
        <LeaderboardPanel data={scorecardsLoad.data} loading={scorecardsLoad.loading} />
      ) : (
        <>
          {/* Ringing Incoming Call Screen-Pop */}
          {session && session.status === "ringing" && status !== "On Call" && status !== "ACW" && (
            <section class="desk-ringing" aria-label="Incoming call screen pop" data-testid="screen-pop">
              <div class="desk-ringing-head">
                <div class="desk-ringing-title">
                  <span class="desk-ring-badge">Incoming Call</span>
                  <span>{session.scenario_title}</span>
                </div>
                <div class="actions">
                  <button type="button" class="button desk-answer-btn" onClick={answerCall}>
                    <Icon name="phone" size={18} /> Answer Call
                  </button>
                  <button type="button" class="button" onClick={declineCall}>
                    Decline
                  </button>
                </div>
              </div>
              <dl class="desk-pop-facts">
                <div>
                  <dt>Virtual Queue</dt>
                  <dd>
                    <code>{session.vq}</code>
                  </dd>
                </div>
                <div>
                  <dt>Caller ID</dt>
                  <dd>
                    {session.caller_id}{" "}
                    <Chip tone={session.ani_match ? "good" : "bad"}>{session.ani_match ? "ANI Match" : "ANI Mismatch"}</Chip>
                  </dd>
                </div>
                <div>
                  <dt>Queue Wait</dt>
                  <dd>{session.wait_secs}s</dd>
                </div>
                <div>
                  <dt>IVR Selection</dt>
                  <dd>{session.ivr_selection}</dd>
                </div>
                <div>
                  <dt>Language</dt>
                  <dd>{session.language.toUpperCase()}</dd>
                </div>
                <div>
                  <dt>Screen-Pop Customer</dt>
                  <dd>
                    {session.customer_name} ({session.customer_id}) · {humanize(session.segment)}
                  </dd>
                </div>
              </dl>
            </section>
          )}

          {/* Automated QA Scorecard View */}
          {scorecard && (
            <ScorecardView
              card={scorecard}
              onReset={() => setScorecard(null)}
              onOpenLeaderboard={() => {
                setTab("leaderboard");
                scorecardsLoad.reload();
              }}
            />
          )}

          {/* 3-Column Active Call / ACW Workspace */}
          {session && (status === "On Call" || status === "ACW") && (
            <div class="desk-workspace" data-testid="active-workspace">
              {/* Column 1: Live Call Conversation */}
              <section class="desk-panel" aria-label="Live call conversation">
                <header class="desk-panel-head">
                  <div>
                    <h2>Live Call · {session.customer_name}</h2>
                    <p class="muted">
                      <code>{session.vq}</code> · {session.language.toUpperCase()} · {session.id}
                      {onHold && " · ON HOLD"}
                      {muted && " · MUTED"}
                    </p>
                  </div>
                  <Chip tone={DIFFICULTY_LABEL[session.difficulty].tone}>{DIFFICULTY_LABEL[session.difficulty].label}</Chip>
                </header>

                <ol class="desk-transcript" aria-live="polite" data-testid="desk-transcript">
                  {session.turns.map((t) => (
                    <li key={t.index} class={`desk-turn desk-turn-${t.speaker}`}>
                      <div class="desk-turn-head">
                        <span class="desk-turn-who">{t.speaker === "customer" ? session.customer_name : "You (Agent)"}</span>
                        <span>
                          {t.mood && `${humanize(t.mood)} · `}
                          {t.latency_ms ? `${t.latency_ms} ms · ` : ""}
                          {t.input_tokens ? `${formatCount(t.input_tokens + (t.output_tokens ?? 0))} tok` : ""}
                        </span>
                      </div>
                      <p>{t.text}</p>
                      {t.signals && t.signals.length > 0 && (
                        <div class="desk-tracked">
                          {t.signals.map((sig) => (
                            <span key={sig} class="tag">
                              {humanize(sig)}
                            </span>
                          ))}
                        </div>
                      )}
                    </li>
                  ))}
                </ol>

                {session.caller_hung_up && (
                  <p class="note note-warn" role="status">
                    Caller disconnected. Complete ACW Wrap-Up on the right to grade this call.
                  </p>
                )}

                <div class="desk-chips" aria-label="Quick response coaching chips">
                  {(QUICK_REPLIES[session.language] ?? QUICK_REPLIES["de"] ?? []).map((chip) => (
                    <button
                      key={chip.label}
                      type="button"
                      class="desk-chip-btn"
                      disabled={busy || session.caller_hung_up || status === "ACW"}
                      onClick={() => void sendMessage(chip.text)}
                    >
                      {chip.label}
                    </button>
                  ))}
                </div>

                <form
                  class="desk-composer"
                  onSubmit={(e) => {
                    e.preventDefault();
                    void sendMessage();
                  }}
                >
                  <label for="desk-agent-reply" class="muted">
                    Speak to {session.customer_name} (Enter to send)
                  </label>
                  <textarea
                    id="desk-agent-reply"
                    value={draftMsg}
                    disabled={busy || session.caller_hung_up || status === "ACW"}
                    placeholder="Greet the caller, ask for postcode & birth date, explain diagnostics or policy..."
                    onInput={(e) => setDraftMsg((e.currentTarget as HTMLTextAreaElement).value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && !e.shiftKey) {
                        e.preventDefault();
                        void sendMessage();
                      }
                    }}
                  />
                  <div class="actions">
                    <button
                      type="submit"
                      class="button button-primary button-small"
                      disabled={busy || !draftMsg.trim() || session.caller_hung_up || status === "ACW"}
                    >
                      Send Response
                    </button>
                    {speechSupported && (
                      <button type="button" class="button button-small" onClick={toggleDictation}>
                        {listening ? "Stop Mic" : "Dictate (Mic)"}
                      </button>
                    )}
                    {ttsSupported && (
                      <button
                        type="button"
                        class="button button-small"
                        aria-pressed={ttsEnabled}
                        onClick={() => setTtsEnabled((v) => !v)}
                      >
                        {ttsEnabled ? "Voice TTS: On" : "Voice TTS: Off"}
                      </button>
                    )}
                  </div>
                </form>

                <div class="desk-call-controls">
                  <button
                    type="button"
                    class="button button-small"
                    aria-pressed={onHold}
                    disabled={status === "ACW"}
                    onClick={() => setOnHold((h) => !h)}
                  >
                    {onHold ? "Resume" : "Hold"}
                  </button>
                  <button
                    type="button"
                    class="button button-small"
                    aria-pressed={muted}
                    disabled={status === "ACW"}
                    onClick={() => setMuted((m) => !m)}
                  >
                    {muted ? "Unmute" : "Mute"}
                  </button>
                  <button
                    type="button"
                    class="button button-small desk-end-btn"
                    disabled={status === "ACW"}
                    onClick={endCallToACW}
                  >
                    End Call → ACW
                  </button>
                </div>
              </section>

              {/* Column 2: Embedded Live CRM Customer 360 */}
              <EmbeddedCRM
                customerId={crmCustomerId || session.customer_id}
                reloadKey={crmReload}
                crmCtx={crmCtx}
                onSelectCustomer={(cid) => setCrmCustomerId(cid)}
                onContextChange={(patch) => setCrmCtx((prev) => ({ ...prev, ...patch }))}
                onMutated={() => setCrmReload((n) => n + 1)}
              />

              {/* Column 3: Guardrails, Milestones & ACW Wrap-Up */}
              <section class="desk-panel" aria-label="Guardrails, milestones and ACW wrap-up">
                <header class="desk-panel-head">
                  <h2>Guardrails & Wrap-Up</h2>
                  <Chip tone={status === "ACW" ? "warn" : "good"}>{status}</Chip>
                </header>

                <Copilot turns={session.turns} picked={wrapCode} onPick={setWrapCode} />

                {activeScenario && (
                  <div>
                    <h3>Call Objectives</h3>
                    <ul class="list">
                      {activeScenario.objectives.map((obj) => (
                        <li key={obj} class="muted">
                          • {obj}
                        </li>
                      ))}
                    </ul>
                  </div>
                )}

                <div>
                  <h3>
                    Live Milestones ({session.milestones_hit.length}
                    {activeScenario ? ` / ${activeScenario.milestones.length}` : ""})
                  </h3>
                  <ul class="desk-milestones" data-testid="desk-milestones">
                    {(activeScenario?.milestones ?? session.milestones_hit).map((m) => {
                      const hit = session.milestones_hit.includes(m);
                      return (
                        <li key={m} class={hit ? "hit" : ""}>
                          <Chip tone={hit ? "good" : "neutral"}>{hit ? "Hit" : "Pending"}</Chip>
                          <span>{humanize(m)}</span>
                        </li>
                      );
                    })}
                  </ul>
                </div>

                {/* ACW Wrap-Up Form */}
                <form class="desk-acw" onSubmit={(e) => void submitWrapUp(e)} data-testid="acw-form">
                  <h3>After-Call Work (ACW) Wrap-Up</h3>
                  <div>
                    <label for="acw-code">Wrap-Up Code</label>
                    <select
                      id="acw-code"
                      value={wrapCode}
                      onChange={(e) => setWrapCode((e.currentTarget as HTMLSelectElement).value)}
                    >
                      {WRAP_UP_CODES.map((c) => (
                        <option key={c.code} value={c.code}>
                          {c.label}
                        </option>
                      ))}
                    </select>
                  </div>
                  <div>
                    <label for="acw-notes">
                      ACW Notes ({wrapNotes.trim().length} / 20+ chars recommended)
                    </label>
                    <textarea
                      id="acw-notes"
                      rows={3}
                      value={wrapNotes}
                      placeholder="Summarize verification, diagnosis, L2 case ID or fraud flag for the next colleague..."
                      onInput={(e) => setWrapNotes((e.currentTarget as HTMLTextAreaElement).value)}
                    />
                  </div>
                  <button type="submit" class="button button-primary" disabled={busy}>
                    <Icon name="check" size={18} /> Complete & Grade Call
                  </button>
                </form>
              </section>
            </div>
          )}

          {/* Scenario Launcher when idle / Offline / On Queue without active call */}
          {(!session || (session.status !== "ringing" && status !== "On Call" && status !== "ACW")) && (
            <Section
              id="scenarios"
              title="Reverse-Roleplay Training Scenarios"
              aside={
                <button
                  type="button"
                  class="button button-primary button-small"
                  disabled={busy || scenarios.length === 0}
                  onClick={() => void goOnQueueNextCall()}
                >
                  <Icon name="phone" size={16} /> Go On Queue — Receive Next Call
                </button>
              }
            >
              {scenariosLoad.loading && scenarios.length === 0 ? (
                <p class="empty" role="status">
                  Loading scenarios…
                </p>
              ) : (
                <ul class="desk-scenarios" data-testid="scenario-list">
                  {scenarios.map((sc) => {
                    const diff = DIFFICULTY_LABEL[sc.difficulty];
                    const lang = selectedLangs[sc.id] ?? sc.language;
                    return (
                      <li
                        key={sc.id}
                        class={`desk-scenario-card${sc.difficulty === "trap" ? " desk-scenario-trap" : ""}`}
                        data-testid={`scenario-${sc.id}`}
                      >
                        <div class="desk-mini-row">
                          <Chip tone={diff.tone}>{diff.label}</Chip>
                          <code>{sc.vq}</code>
                        </div>
                        <h3>{sc.title}</h3>
                        <p class="muted">{sc.brief}</p>
                        <div class="desk-scenario-meta">
                          <span>
                            {sc.customer_name} ({sc.city})
                          </span>
                          <span>• Target AHT {Math.round(sc.target_aht_secs / 60)}m</span>
                          {sc.languages.length > 1 ? (
                            <label>
                              Lang{" "}
                              <select
                                aria-label={`Language for ${sc.title}`}
                                value={lang}
                                onChange={(e) =>
                                  setSelectedLangs((prev) => ({
                                    ...prev,
                                    [sc.id]: (e.currentTarget as HTMLSelectElement).value,
                                  }))
                                }
                              >
                                {sc.languages.map((l) => (
                                  <option key={l} value={l}>
                                    {l.toUpperCase()}
                                  </option>
                                ))}
                              </select>
                            </label>
                          ) : (
                            <span class="tag">{sc.language.toUpperCase()}</span>
                          )}
                        </div>
                        <div class="actions">
                          <button
                            type="button"
                            class="button button-small"
                            disabled={busy}
                            onClick={() => void startScenario(sc)}
                          >
                            <Icon name="phone" size={16} /> Ring Incoming Call
                          </button>
                        </div>
                      </li>
                    );
                  })}
                </ul>
              )}
            </Section>
          )}
        </>
      )}
    </div>
  );
}

function EmbeddedCRM({
  customerId,
  reloadKey,
  crmCtx,
  onSelectCustomer,
  onContextChange,
  onMutated,
}: {
  customerId: string;
  reloadKey: number;
  crmCtx: CRMContext;
  onSelectCustomer: (id: string) => void;
  onContextChange: (patch: Partial<CRMContext>) => void;
  onMutated: () => void;
}) {
  const [searchQ, setSearchQ] = useState("");
  const searchLoad = useLoad((signal) => crm.searchCustomers(searchQ.trim(), 6, { signal }), [searchQ]);
  const overviewLoad = useLoad(
    (signal) => (customerId ? crm.customer(customerId, { signal }) : Promise.resolve(null as CustomerOverview | null)),
    [customerId, reloadKey],
  );

  const [postal, setPostal] = useState("");
  const [birthDate, setBirthDate] = useState("");
  const [verifyRes, setVerifyRes] = useState<VerifyResult | null>(null);
  const [diag, setDiag] = useState<DiagnosticsResult | null>(null);
  const [actionRes, setActionRes] = useState<RemoteActionResult | null>(null);
  const [draftRes, setDraftRes] = useState<ChangeDraft | null>(null);
  const [creditCHF, setCreditCHF] = useState("25.00");
  const [crmBusy, setCrmBusy] = useState(false);
  const [crmError, setCrmError] = useState<unknown>(null);

  const runAction = async (fn: () => Promise<void>) => {
    setCrmBusy(true);
    setCrmError(null);
    try {
      await fn();
    } catch (e) {
      setCrmError(e);
    } finally {
      setCrmBusy(false);
    }
  };

  const handleVerify = async (e: Event) => {
    e.preventDefault();
    if (!customerId) return;
    await runAction(async () => {
      const res = await arena.verifyCustomer(customerId, postal.trim(), birthDate.trim());
      setVerifyRes(res);
      if (res.outcome === "ok") {
        onContextChange({ verified: true });
      }
    });
  };

  const handleDiagnostics = (deviceId: string) =>
    void runAction(async () => {
      const res = await crm.diagnostics(customerId, deviceId);
      setDiag(res);
      onContextChange({ diagnostics_run: true });
      onMutated();
    });

  const handleRemoteAction = (deviceId: string, action: RemoteAction) =>
    void runAction(async () => {
      const res = await crm.remoteAction(customerId, deviceId, { action });
      setActionRes(res);
      onContextChange({ remote_action_run: true });
      onMutated();
    });

  const handleChange = (
    kind: "credit" | "optical_dispatch" | "add_option" | "sim_swap" | "cancellation",
    opts: { amount_rappen?: number; target?: string; reason: string; retention?: boolean },
  ) =>
    void runAction(async () => {
      const draft = await crm.requestChange({
        customer_id: customerId,
        kind,
        ...(opts.amount_rappen !== undefined ? { amount_rappen: opts.amount_rappen } : {}),
        ...(opts.target !== undefined ? { target: opts.target } : {}),
        reason: opts.reason,
      });
      setDraftRes(draft);
      const patch: Partial<CRMContext> = {};
      if (draft.case_id) patch.escalated_case_id = draft.case_id;
      if (kind === "credit" && draft.outcome === "draft") {
        await crm.confirmChange(draft.id);
        patch.credit_issued_rappen = Math.max(crmCtx.credit_issued_rappen, opts.amount_rappen ?? 0);
      }
      if (opts.retention) patch.retention_applied = true;
      if (kind === "cancellation") patch.cancellation_scheduled = true;
      onContextChange(patch);
      onMutated();
    });

  const ov = overviewLoad.data;

  return (
    <section class="desk-panel" aria-label="Embedded live CRM Customer 360" data-testid="desk-crm">
      <header class="desk-panel-head">
        <div>
          <h2>Live CRM 360</h2>
          {ov && (
            <p class="muted">
              {ov.customer.name} · {ov.customer.id} · {ov.customer.city}
            </p>
          )}
        </div>
        <Chip tone={crmCtx.verified ? "good" : "warn"}>{crmCtx.verified ? "Verified" : "Unverified"}</Chip>
      </header>

      {/* Tracked CRM Context Pills */}
      <div class="desk-tracked" aria-label="Tracked CRM actions">
        <span class="tag">{crmCtx.verified ? "✓ Verified" : "○ Unverified"}</span>
        {crmCtx.diagnostics_run && <span class="tag">✓ Diagnostics</span>}
        {crmCtx.remote_action_run && <span class="tag">✓ Remote Action</span>}
        {crmCtx.escalated_case_id && <span class="tag">✓ L2 {crmCtx.escalated_case_id}</span>}
        {crmCtx.credit_issued_rappen > 0 && <span class="tag">Credit {formatCHF(crmCtx.credit_issued_rappen)}</span>}
        {crmCtx.retention_applied && <span class="tag">✓ Retention</span>}
        {crmCtx.cancellation_scheduled && <span class="tag">Cancellation Scheduled</span>}
      </div>

      {/* Live Customer Search */}
      <div class="search">
        <label for="desk-crm-search">Switch or lookup customer</label>
        <div class="search-field">
          <Icon name="search" size={16} />
          <input
            id="desk-crm-search"
            type="search"
            value={searchQ}
            placeholder="Name, ID (C-1007) or city..."
            onInput={(e) => setSearchQ((e.currentTarget as HTMLInputElement).value)}
          />
        </div>
        {searchQ.trim() && searchLoad.data && (
          <div class="desk-chips desk-search-hits">
            {searchLoad.data.items.map((c) => (
              <button
                key={c.id}
                type="button"
                class="desk-chip-btn"
                onClick={() => {
                  onSelectCustomer(c.id);
                  setSearchQ("");
                  setVerifyRes(null);
                  setDiag(null);
                  setActionRes(null);
                  setDraftRes(null);
                }}
              >
                {c.name} ({c.id})
              </button>
            ))}
          </div>
        )}
      </div>

      {/* Caller Verification Form (Real POST /customers/{id}/verify) */}
      <form class="desk-crm-box" onSubmit={(e) => void handleVerify(e)} data-testid="desk-verify-form">
        <h3>1. Caller Identity Verification</h3>
        <div class="form-grid desk-form-compact">
          <div>
            <label for="verify-postal">Postcode (PLZ)</label>
            <input
              id="verify-postal"
              value={postal}
              placeholder="e.g. 6900"
              onInput={(e) => setPostal((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div>
            <label for="verify-birth">Birth Date</label>
            <input
              id="verify-birth"
              value={birthDate}
              placeholder="YYYY-MM-DD"
              onInput={(e) => setBirthDate((e.currentTarget as HTMLInputElement).value)}
            />
          </div>
          <div>
            <button type="submit" class="button button-primary button-small" disabled={crmBusy || !postal.trim() || !birthDate.trim()}>
              <Icon name="shield" size={16} /> Verify Identity
            </button>
          </div>
        </div>
        {verifyRes && (
          <div role="status" data-testid="verify-result">
            <Chip tone={toneOf(verifyRes.outcome)}>{humanize(verifyRes.outcome)}</Chip>{" "}
            {verifyRes.verification_id && <code>{verifyRes.verification_id}</code>}
            <TraceTable trace={verifyRes.trace} caption="Verification trace" />
          </div>
        )}
      </form>

      <ErrorNote error={crmError ?? overviewLoad.error} />

      {ov && (
        <>
          {/* Contracts & Devices */}
          <div class="desk-crm-box">
            <h3>2. Contracts & Devices</h3>
            <p class="muted">
              {ov.bundle
                ? `${ov.bundle.name} (${formatCHF(ov.bundle.monthly_rappen)}/mo)`
                : `${ov.contracts.length} contract(s)`}{" "}
              · Status: <strong>{humanize(ov.customer.status)}</strong>
            </p>
            <ul class="desk-mini-list">
              {ov.devices.map((d) => (
                <li key={d.id} class="desk-mini-item">
                  <div class="desk-mini-row">
                    <span>
                      <strong>{d.model}</strong> ({d.id} · {humanize(d.kind)})
                    </span>
                    <Chip tone={toneOf(d.status)}>{humanize(d.status)}</Chip>
                  </div>
                  <div class="actions desk-actions-tight">
                    <button type="button" class="button button-small" disabled={crmBusy} onClick={() => handleDiagnostics(d.id)}>
                      Run Diagnostics
                    </button>
                    {d.kind === "router" && (
                      <>
                        <button
                          type="button"
                          class="button button-small"
                          disabled={crmBusy}
                          onClick={() => handleRemoteAction(d.id, "reboot_router")}
                        >
                          Reboot Router
                        </button>
                        <button
                          type="button"
                          class="button button-small"
                          disabled={crmBusy}
                          onClick={() => handleRemoteAction(d.id, "optimize_wifi")}
                        >
                          Optimize Wi-Fi
                        </button>
                      </>
                    )}
                    {d.kind === "tv_box" && (
                      <button
                        type="button"
                        class="button button-small"
                        disabled={crmBusy}
                        onClick={() => handleRemoteAction(d.id, "reset_tv_box")}
                      >
                        Reset TV-Box
                      </button>
                    )}
                    {d.kind === "router" && (
                      <button
                        type="button"
                        class="button button-small"
                        disabled={crmBusy}
                        onClick={() =>
                          handleChange("optical_dispatch", {
                            target: d.id,
                            reason: "Optical signal low after remote diagnostics; L2 technician dispatch.",
                          })
                        }
                      >
                        Escalate Technician (L2)
                      </button>
                    )}
                  </div>
                </li>
              ))}
            </ul>
            {diag && (
              <div role="status" class="desk-mini-item" data-testid="desk-diag-result">
                <strong>
                  Diagnostics {diag.device_id}: {diag.fault ? `Fault ${diag.fault}` : "Healthy"}
                </strong>
                {diag.checks.map((ch) => (
                  <span key={ch.name} class="muted">
                    [{ch.result.toUpperCase()}] {humanize(ch.name)}: {ch.detail}
                  </span>
                ))}
              </div>
            )}
            {actionRes && (
              <div role="status" class="desk-mini-item">
                <Chip tone={toneOf(actionRes.outcome)}>{humanize(actionRes.outcome)}</Chip> {actionRes.message}
              </div>
            )}
          </div>

          {/* Billing, Credits & Retention Actions */}
          <div class="desk-crm-box">
            <h3>3. Invoices, Credits & Escalations</h3>
            <ul class="desk-mini-list">
              {ov.invoices.slice(0, 4).map((inv) => (
                <li key={inv.id} class="desk-mini-row">
                  <span>
                    <code>{inv.id}</code> ({inv.period})
                  </span>
                  <span>
                    <Chip tone={toneOf(inv.status)}>{humanize(inv.status)}</Chip> {formatCHF(inv.amount_rappen)}
                  </span>
                </li>
              ))}
            </ul>
            <div class="form-grid desk-form-compact">
              <div>
                <label for="desk-credit-chf">Credit (CHF)</label>
                <input
                  id="desk-credit-chf"
                  inputMode="decimal"
                  value={creditCHF}
                  onInput={(e) => setCreditCHF((e.currentTarget as HTMLInputElement).value)}
                />
              </div>
              <div class="actions desk-actions-tight">
                <button
                  type="button"
                  class="button button-small"
                  disabled={crmBusy}
                  onClick={() => {
                    const rp = Math.round(Number(creditCHF) * 100);
                    if (Number.isFinite(rp) && rp > 0) {
                      handleChange("credit", { amount_rappen: rp, reason: "Customer billing adjustment during roleplay call." });
                    }
                  }}
                >
                  Request Credit / Escalate L2
                </button>
                <button
                  type="button"
                  class="button button-small"
                  disabled={crmBusy}
                  onClick={() =>
                    handleChange("add_option", {
                      target: "addon_roaming_europe",
                      reason: "Retention offer: add Roaming Europe & lift roaming bar.",
                      retention: true,
                    })
                  }
                >
                  Apply Retention / Roaming
                </button>
              </div>
            </div>
            {draftRes && (
              <div role="status" class="desk-mini-item" data-testid="desk-draft-result">
                <div class="desk-mini-row">
                  <Chip tone={toneOf(draftRes.outcome)}>{humanize(draftRes.outcome)}</Chip>
                  {draftRes.case_id && <code>Case {draftRes.case_id}</code>}
                </div>
                <p>{draftRes.summary}</p>
                <TraceTable trace={draftRes.trace} caption="Policy trace" />
              </div>
            )}
          </div>
        </>
      )}
    </section>
  );
}

function ScorecardView({
  card,
  onReset,
  onOpenLeaderboard,
}: {
  card: QAScorecard;
  onReset: () => void;
  onOpenLeaderboard: () => void;
}) {
  const medalClass =
    card.grade === "Gold"
      ? "desk-medal desk-medal-gold"
      : card.grade === "Silver"
        ? "desk-medal desk-medal-silver"
        : "desk-medal desk-medal-coaching";

  return (
    <section class="desk-scorecard" aria-label="Automated QA Scorecard" data-testid="qa-scorecard">
      <div class="desk-score-hero">
        <div>
          <p class="muted">
            QA Scorecard <code>{card.id}</code> · {card.scenario_title} · {card.agent_name}
          </p>
          <div class="desk-score-big">
            <span class="desk-score-num">{card.total_score}</span>
            <span class="muted">/ 100</span>
            <span class={medalClass}>{card.grade}</span>
          </div>
        </div>
        <div class="actions">
          <button type="button" class="button button-primary" onClick={onReset}>
            Take Next Call
          </button>
          <button type="button" class="button" onClick={onOpenLeaderboard}>
            View Leaderboard
          </button>
        </div>
      </div>

      {card.auto_fail && (
        <p class="error" role="alert">
          <strong>Auto-Fail Triggered:</strong> {card.auto_fail_reason}
        </p>
      )}

      <dl class="facts">
        <div>
          <dt>Wrap-Up Code</dt>
          <dd>
            <code>{card.wrap_up_code || "none"}</code>
          </dd>
        </div>
        <div>
          <dt>Handling Time</dt>
          <dd>
            {card.duration_secs}s (target {card.target_aht_secs}s)
          </dd>
        </div>
        <div>
          <dt>Final Caller Mood</dt>
          <dd>{humanize(card.final_mood)}</dd>
        </div>
        <div>
          <dt>Agent Turns</dt>
          <dd>{card.agent_turns}</dd>
        </div>
      </dl>

      <div class="desk-criteria">
        {card.criteria.map((c) => {
          const pct = c.max_points > 0 ? Math.round((c.points / c.max_points) * 100) : 0;
          return (
            <div key={c.key} class="desk-criterion">
              <div class="desk-criterion-head">
                <strong>
                  {c.label} ({c.max_points}%)
                </strong>
                <span>
                  <Chip tone={toneOf(c.status)}>{humanize(c.status)}</Chip>{" "}
                  <strong>
                    {c.points} / {c.max_points}
                  </strong>
                </span>
              </div>
              <svg
                class="desk-progress-svg"
                viewBox="0 0 100 6"
                preserveAspectRatio="none"
                role="progressbar"
                aria-label={`${c.label} score`}
                aria-valuenow={c.points}
                aria-valuemin={0}
                aria-valuemax={c.max_points}
              >
                <rect class="bar-track" x="0" y="0" width="100" height="6" />
                <rect class={`desk-progress-rect ${c.status}`} x="0" y="0" width={pct} height="6" />
              </svg>
              <p class="muted">{c.coaching_note}</p>
            </div>
          );
        })}
      </div>
    </section>
  );
}

function LeaderboardPanel({ data, loading }: { data: ScorecardsResponse | null; loading: boolean }) {
  if (loading && !data) {
    return (
      <p class="empty" role="status">
        Loading QA leaderboard…
      </p>
    );
  }
  const board = data?.leaderboard ?? [];
  const items = data?.items ?? [];
  return (
    <div data-testid="qa-leaderboard">
      <Section id="leaderboard-rank" title="Trainee QA Leaderboard" aside={`${board.length} ranked agent(s)`}>
        {board.length === 0 ? (
          <p class="empty">Complete your first roleplay call to appear on the QA Leaderboard.</p>
        ) : (
          <TableBox label="QA Leaderboard">
            <table>
              <thead>
                <tr>
                  <th scope="col">Rank</th>
                  <th scope="col">Agent</th>
                  <th scope="col">Sessions</th>
                  <th scope="col">Avg Score</th>
                  <th scope="col">Best</th>
                  <th scope="col">Gold</th>
                  <th scope="col">Auto-Fails</th>
                </tr>
              </thead>
              <tbody>
                {board.map((row) => (
                  <tr key={row.agent_id}>
                    <th scope="row">#{row.rank}</th>
                    <td>
                      {row.agent_name} <span class="muted">({row.agent_id})</span>
                    </td>
                    <td>{row.sessions}</td>
                    <td>
                      <strong>{row.avg_score}</strong>
                    </td>
                    <td>{row.best_score}</td>
                    <td>{row.gold}</td>
                    <td class={row.auto_fails > 0 ? "over" : ""}>{row.auto_fails}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableBox>
        )}
      </Section>

      <Section id="recent-scorecards" title="Recent Graded Calls" aside={`${items.length} scorecard(s)`}>
        {items.length === 0 ? (
          <p class="empty">No scorecards graded yet.</p>
        ) : (
          <TableBox label="Recent scorecards">
            <table>
              <thead>
                <tr>
                  <th scope="col">Scorecard</th>
                  <th scope="col">Scenario</th>
                  <th scope="col">Agent</th>
                  <th scope="col">Grade</th>
                  <th scope="col">Score</th>
                  <th scope="col">Wrap-Up</th>
                  <th scope="col">Graded At</th>
                </tr>
              </thead>
              <tbody>
                {items.map((c) => (
                  <tr key={c.id}>
                    <th scope="row">
                      <code>{c.id}</code>
                    </th>
                    <td>{c.scenario_title}</td>
                    <td>{c.agent_name}</td>
                    <td>
                      <Chip tone={c.grade === "Gold" ? "good" : c.grade === "Silver" ? "warn" : "bad"}>{c.grade}</Chip>
                    </td>
                    <td>
                      <strong>{c.total_score}/100</strong>
                    </td>
                    <td>
                      <code>{c.wrap_up_code}</code>
                    </td>
                    <td>{formatMoment(c.graded_at)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableBox>
        )}
      </Section>
    </div>
  );
}
