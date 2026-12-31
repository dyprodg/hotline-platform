// Speaks with an ElevenLabs agent over its conversation WebSocket: microphone
// up (mono PCM16, base64), voice of the agent down, transcripts on the side.
//
// Two pages use it with swapped roles: on /edu/desk the AI plays the customer
// and the person is the service agent, on /voice the AI is the service agent
// and the person is the customer. So the events here only say "ai" (the side
// ElevenLabs calls "agent") and "human" (the person at the browser).
//
// A ScriptProcessorNode reads the microphone. An AudioWorklet would need a
// module of its own; this one needs nothing the content security policy has
// to allow and works in every browser.

export const MIC_RATE = 16_000;
/** Frames per microphone chunk: 85 ms at 48 kHz. */
const MIC_FRAMES = 4096;
/** Answer time for the socket and the agent behind it. */
const CONNECT_MS = 15_000;
/** The agent speaks up after 8 s of silence; a call on hold stays below that. */
const HOLD_MS = 5_000;
/** Loudness (RMS) from which the person counts as speaking. */
const VOICE_LEVEL = 0.015;
/** Unsent bytes from which microphone chunks are dropped instead of queued. */
const MAX_BUFFERED = 256 * 1024;

/** Converts samples to PCM16. Going down averages the samples it merges. */
export function resampleToPCM16(input: Float32Array, from: number, to: number = MIC_RATE): Int16Array<ArrayBuffer> {
  const ratio = from / to;
  const out = new Int16Array(Math.floor(input.length / ratio));
  for (let i = 0; i < out.length; i++) {
    const at = i * ratio;
    let sample: number;
    if (ratio > 1) {
      const start = Math.floor(at);
      const end = Math.min(input.length, Math.max(start + 1, Math.floor(at + ratio)));
      let sum = 0;
      for (let j = start; j < end; j++) sum += input[j]!;
      sample = sum / (end - start);
    } else {
      const left = Math.floor(at);
      const a = input[left]!;
      sample = a + ((input[left + 1] ?? a) - a) * (at - left);
    }
    const s = Math.max(-1, Math.min(1, sample));
    out[i] = Math.round(s < 0 ? s * 0x8000 : s * 0x7fff);
  }
  return out;
}

export function encodeBase64(pcm: Int16Array): string {
  const bytes = new Uint8Array(pcm.buffer, pcm.byteOffset, pcm.byteLength);
  let binary = "";
  for (let i = 0; i < bytes.length; i += 0x8000) binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(binary);
}

/** Base64 PCM16 (little endian) as samples from -1 to 1. */
export function decodePCM16(base64: string): Float32Array<ArrayBuffer> {
  const binary = atob(base64);
  const bytes = Uint8Array.from(binary, (c) => c.charCodeAt(0));
  const view = new DataView(bytes.buffer);
  const out = new Float32Array(bytes.length >> 1);
  for (let i = 0; i < out.length; i++) out[i] = view.getInt16(i * 2, true) / 0x8000;
  return out;
}

export type VoiceErrorCode = "unsupported" | "mic" | "blocked" | "unavailable" | "cancelled";

export class VoiceError extends Error {
  readonly code: VoiceErrorCode;
  constructor(code: VoiceErrorCode, message: string) {
    super(message);
    this.code = code;
  }
}

/** Answer of POST /api/v1/voice/signed-url. */
export interface VoiceGrant {
  mode: "simulated" | "live_elevenlabs";
  allowed: boolean;
  reason?: string;
  signed_url?: string;
  /** Longest call the budget pays for. */
  max_call_secs?: number;
  gate?: { message?: string };
}

export interface VoiceStatus {
  phase: "connecting" | "live";
  muted: boolean;
  paused: boolean;
  /** The AI can be heard. */
  speaking: boolean;
  /** The microphone picks up the person. */
  hearing: boolean;
}

/** Why a call ended that this side did not hang up. */
export type EndReason = "remote" | "limit" | "mic";

export interface VoiceOptions {
  /** Asks the server for a signed URL; its budget gate decides. */
  authorize: () => Promise<VoiceGrant>;
  /** Variables of the agent's prompt. */
  variables: Record<string, string>;
  /** Briefing sent right after them; without one the agent gets none. */
  context?: string;
  onStatus?: (status: VoiceStatus) => void;
  onTranscript?: (who: "ai" | "human", text: string) => void;
  /** The AI was interrupted; this is what could be heard of the last line. */
  onCorrection?: (text: string) => void;
  onEnd?: (reason: EndReason, whilePaused: boolean) => void;
}

function refusal(grant: VoiceGrant): VoiceError | null {
  if (grant.allowed && grant.mode === "live_elevenlabs" && grant.signed_url) return null;
  if (grant.reason === "crm_gate_unavailable") return new VoiceError("blocked", "The voice budget cannot be checked right now, so live calls stay off.");
  if (grant.reason === "elevenlabs_unavailable") return new VoiceError("unavailable", "ElevenLabs cannot be reached right now.");
  if (!grant.allowed) return new VoiceError("blocked", `The FinOps budget guard blocks live calls. ${grant.gate?.message ?? grant.reason ?? ""}`.trim());
  return new VoiceError("unavailable", "Live voice is not set up on this server.");
}

function micError(err: unknown): VoiceError {
  const name = err instanceof Error || err instanceof DOMException ? err.name : "";
  if (name === "NotAllowedError" || name === "SecurityError") {
    return new VoiceError("mic", "The browser may not use the microphone. Allow it in the address bar and try again.");
  }
  if (name === "NotFoundError") return new VoiceError("mic", "No microphone was found.");
  return new VoiceError("mic", "The microphone cannot be opened. Another program may be using it.");
}

/** "pcm_16000" as 16000; null for anything but PCM. */
const pcmRate = (format: unknown): number | null => {
  if (format === undefined) return MIC_RATE;
  const rate = /^pcm_(\d+)$/.exec(String(format))?.[1];
  return rate ? Number(rate) : null;
};

/** What this client reads of the messages of the server. */
interface ServerMessage {
  type?: string;
  ping_event?: { event_id: number };
  conversation_initiation_metadata_event?: { agent_output_audio_format?: string; user_input_audio_format?: string };
  audio_event?: { audio_base_64?: string; event_id?: number };
  interruption_event?: { event_id?: number };
  user_transcription_event?: { user_transcript?: string };
  agent_response_event?: { agent_response?: string; event_id?: number };
  agent_response_correction_event?: { corrected_agent_response?: string };
}

/** One call. A client connects once; the next call takes a new one. */
export class ElevenLabsVoiceClient {
  private readonly options: VoiceOptions;
  private status: VoiceStatus = { phase: "connecting", muted: false, paused: false, speaking: false, hearing: false };
  private closed = false;
  private stream: MediaStream | null = null;
  private audio: AudioContext | null = null;
  private mic: { source: MediaStreamAudioSourceNode; processor: ScriptProcessorNode } | null = null;
  private socket: WebSocket | null = null;
  private remoteGone = false;
  private inputRate = MIC_RATE;
  private outputRate = MIC_RATE;
  private readonly playing = new Set<AudioBufferSourceNode>();
  /** When the audio that is queued so far ends, on the clock of the context. */
  private playUntil = 0;
  /** Audio of events before this one was cut off by the person. */
  private interruptedAt = 0;
  private lastEvent = 0;
  /** On hold only the reply that was already running is kept. */
  private holdAfter = Infinity;
  private holdTimer: ReturnType<typeof setInterval> | undefined;
  private limitTimer: ReturnType<typeof setTimeout> | undefined;
  private abort: ((err: VoiceError) => void) | null = null;

  constructor(options: VoiceOptions) {
    this.options = options;
  }

  /**
   * Opens microphone, budget gate and socket, in this order: a refused
   * microphone must not use up a call of the budget. Rejects with a
   * VoiceError and leaves nothing open.
   */
  async connect(): Promise<void> {
    try {
      this.report({});
      if (!navigator.mediaDevices?.getUserMedia || typeof AudioContext === "undefined" || typeof WebSocket === "undefined") {
        throw new VoiceError("unsupported", "This browser cannot make voice calls.");
      }
      const stream = await navigator.mediaDevices
        .getUserMedia({ audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true } })
        .catch((err: unknown) => {
          throw micError(err);
        });
      this.stream = stream;
      this.check();
      for (const track of stream.getTracks()) track.onended = () => this.end("mic");
      this.audio = new AudioContext();
      void this.audio.resume();

      const grant = await this.options.authorize().catch(() => {
        throw new VoiceError("unavailable", "The voice service cannot be reached.");
      });
      this.check();
      const refused = refusal(grant);
      if (refused) throw refused;

      await this.open(grant.signed_url!);
      this.listen(this.audio, stream);
      if (grant.max_call_secs) this.limitTimer = setTimeout(() => this.end("limit"), grant.max_call_secs * 1000);
      this.report({ phase: "live" });
    } catch (err) {
      const cancelled = this.closed;
      this.disconnect();
      if (cancelled) throw new VoiceError("cancelled", "The call was cancelled.");
      throw err instanceof VoiceError ? err : new VoiceError("unavailable", "The voice call cannot be opened.");
    }
  }

  /** Stops sending the microphone; the AI can still be heard. */
  setMuted(muted: boolean): void {
    this.report({ muted });
    this.gateMic();
  }

  /** Hold: no microphone, playback stands still and goes on where it was. */
  setPaused(paused: boolean): void {
    if (this.closed || paused === this.status.paused) return;
    clearInterval(this.holdTimer);
    this.holdAfter = paused && this.lastEvent > 0 ? this.lastEvent : Infinity;
    this.report({ paused });
    this.gateMic();
    if (paused) {
      void this.audio?.suspend();
      this.holdTimer = setInterval(() => this.send({ type: "user_activity" }), HOLD_MS);
    } else {
      void this.audio?.resume();
    }
  }

  /** Tells the AI something without taking a turn. */
  sendContext(text: string): void {
    this.send({ type: "contextual_update", text });
  }

  /** Says something in writing; the AI answers as to speech. */
  sendText(text: string): void {
    this.send({ type: "user_message", text });
  }

  /** Hangs up and releases microphone, socket and audio. Never calls onEnd. */
  disconnect(): void {
    if (this.closed) return;
    this.closed = true;
    clearInterval(this.holdTimer);
    clearTimeout(this.limitTimer);
    this.releaseMic();
    this.flush();
    if (this.socket) {
      this.socket.onopen = this.socket.onmessage = this.socket.onerror = this.socket.onclose = null;
      this.socket.close();
    }
    if (this.audio && this.audio.state !== "closed") void this.audio.close();
    this.abort?.(new VoiceError("cancelled", "The call was cancelled."));
  }

  private check(): void {
    if (!this.closed) return;
    // Hung up while the browser was still asking for the microphone.
    this.releaseMic();
    throw new VoiceError("cancelled", "The call was cancelled.");
  }

  private report(change: Partial<VoiceStatus>): void {
    if (this.closed) return;
    this.status = { ...this.status, ...change };
    this.options.onStatus?.(this.status);
  }

  private end(reason: EndReason): void {
    if (this.closed) return;
    const { paused } = this.status;
    this.disconnect();
    this.options.onEnd?.(reason, paused);
  }

  private send(message: object): void {
    if (this.socket?.readyState === 1) this.socket.send(JSON.stringify(message));
  }

  private open(url: string): Promise<void> {
    return new Promise((resolve, reject) => {
      const socket = new WebSocket(url);
      this.socket = socket;
      const timer = setTimeout(() => fail(), CONNECT_MS);
      const settle = () => {
        clearTimeout(timer);
        this.abort = null;
      };
      const fail = (err = new VoiceError("unavailable", "ElevenLabs did not accept the call.")) => {
        settle();
        reject(err);
      };
      this.abort = fail;
      socket.onopen = () => {
        this.send({ type: "conversation_initiation_client_data", dynamic_variables: this.options.variables });
        if (this.options.context) this.sendContext(this.options.context);
      };
      socket.onerror = () => {}; // a close always follows
      socket.onclose = () => (this.abort ? fail() : this.hungUp());
      socket.onmessage = (event) => {
        let message: ServerMessage | null;
        try {
          message = JSON.parse(String(event.data)) as ServerMessage | null;
        } catch {
          return;
        }
        if (message?.type === "conversation_initiation_metadata") {
          const formats = message.conversation_initiation_metadata_event;
          const input = pcmRate(formats?.user_input_audio_format);
          const output = pcmRate(formats?.agent_output_audio_format);
          if (!input || !output) return fail(new VoiceError("unavailable", "The voice agent uses an audio format this page cannot play."));
          this.inputRate = input;
          this.outputRate = output;
          settle();
          resolve();
        } else if (message) {
          this.receive(message);
        }
      };
    });
  }

  private receive(message: ServerMessage): void {
    switch (message.type) {
      case "ping":
        if (message.ping_event) this.send({ type: "pong", event_id: message.ping_event.event_id });
        break;
      case "audio": {
        const event = message.audio_event;
        if (event?.audio_base_64 && this.wanted(event.event_id)) this.play(event.audio_base_64);
        break;
      }
      case "interruption":
        this.interruptedAt = message.interruption_event?.event_id ?? this.interruptedAt;
        this.flush();
        break;
      case "user_transcript": {
        const text = message.user_transcription_event?.user_transcript?.trim();
        if (text) this.options.onTranscript?.("human", text);
        break;
      }
      case "agent_response": {
        const event = message.agent_response_event;
        const text = event?.agent_response?.trim();
        if (text && this.wanted(event?.event_id)) this.options.onTranscript?.("ai", text);
        break;
      }
      case "agent_response_correction": {
        const text = message.agent_response_correction_event?.corrected_agent_response?.trim();
        if (text) this.options.onCorrection?.(text);
        break;
      }
    }
  }

  /** Neither cut off by the person nor said into a call on hold. */
  private wanted(event: number | undefined): boolean {
    if (event === undefined) return !this.status.paused;
    if (event < this.interruptedAt || event > this.holdAfter) return false;
    this.lastEvent = Math.max(this.lastEvent, event);
    return true;
  }

  private play(base64: string): void {
    const audio = this.audio;
    if (!audio) return;
    let samples: Float32Array<ArrayBuffer>;
    try {
      samples = decodePCM16(base64);
    } catch {
      return; // not base64
    }
    if (samples.length === 0) return;
    const buffer = audio.createBuffer(1, samples.length, this.outputRate);
    buffer.copyToChannel(samples, 0);
    const source = audio.createBufferSource();
    source.buffer = buffer;
    source.connect(audio.destination);
    source.onended = () => {
      this.playing.delete(source);
      if (this.playing.size > 0) return;
      this.report({ speaking: false });
      if (this.remoteGone) this.end("remote");
    };
    const at = Math.max(audio.currentTime + 0.03, this.playUntil);
    source.start(at);
    this.playUntil = at + buffer.duration;
    this.playing.add(source);
    if (!this.status.speaking) this.report({ speaking: true });
  }

  /** Silences what is queued (barge-in). */
  private flush(): void {
    for (const source of this.playing) {
      source.onended = null;
      source.stop();
    }
    this.playing.clear();
    this.playUntil = 0;
    if (this.status.speaking) this.report({ speaking: false });
  }

  /** The other side hung up. Its last words may still be playing. */
  private hungUp(): void {
    this.remoteGone = true;
    this.releaseMic();
    if (this.playing.size === 0 || this.status.paused) this.end("remote");
  }

  private listen(audio: AudioContext, stream: MediaStream): void {
    const source = audio.createMediaStreamSource(stream);
    const processor = audio.createScriptProcessor(MIC_FRAMES, 1, 1);
    processor.onaudioprocess = (event) => {
      if (this.closed || this.status.muted || this.status.paused) return;
      const samples = event.inputBuffer.getChannelData(0);
      const hearing = Math.sqrt(samples.reduce((sum, s) => sum + s * s, 0) / samples.length) > VOICE_LEVEL;
      if (hearing !== this.status.hearing) this.report({ hearing });
      if ((this.socket?.bufferedAmount ?? 0) > MAX_BUFFERED) return;
      this.send({ user_audio_chunk: encodeBase64(resampleToPCM16(samples, audio.sampleRate, this.inputRate)) });
    };
    source.connect(processor);
    // It only runs when connected; its output stays silent.
    processor.connect(audio.destination);
    this.mic = { source, processor };
    this.gateMic();
  }

  /** Muted or on hold, the device itself delivers silence too. */
  private gateMic(): void {
    const on = !this.status.muted && !this.status.paused;
    for (const track of this.stream?.getAudioTracks() ?? []) track.enabled = on;
    if (!on && this.status.hearing) this.report({ hearing: false });
  }

  private releaseMic(): void {
    if (this.mic) {
      this.mic.processor.onaudioprocess = null;
      this.mic.processor.disconnect();
      this.mic.source.disconnect();
      this.mic = null;
    }
    for (const track of this.stream?.getTracks() ?? []) {
      track.onended = null;
      track.stop();
    }
    this.stream = null;
  }
}
