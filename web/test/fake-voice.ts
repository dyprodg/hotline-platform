// Stand-ins for the browser parts a live voice call uses. jsdom has none.
import { vi } from "vitest";

export class FakeSocket {
  static last: FakeSocket | undefined;
  readonly url: string;
  readyState = 0;
  bufferedAmount = 0;
  onopen: (() => void) | null = null;
  onmessage: ((event: { data: string }) => void) | null = null;
  onerror: (() => void) | null = null;
  onclose: (() => void) | null = null;
  sent: Record<string, unknown>[] = [];
  closed = false;
  constructor(url: string) {
    this.url = url;
    FakeSocket.last = this;
  }
  send(data: string) {
    this.sent.push(JSON.parse(data) as Record<string, unknown>);
  }
  close() {
    this.closed = true;
    this.readyState = 3;
  }
  /** The server accepts the call. */
  accept(formats: object = { agent_output_audio_format: "pcm_16000", user_input_audio_format: "pcm_16000" }) {
    this.readyState = 1;
    this.onopen?.();
    this.message({ type: "conversation_initiation_metadata", conversation_initiation_metadata_event: { conversation_id: "conv_1", ...formats } });
  }
  message(message: object) {
    this.onmessage?.({ data: JSON.stringify(message) });
  }
  drop() {
    this.readyState = 3;
    this.onclose?.();
  }
  of(type: string) {
    return this.sent.filter((m) => m["type"] === type);
  }
  get chunks() {
    return this.sent.filter((m) => "user_audio_chunk" in m);
  }
}

export class FakeSource {
  buffer: { duration: number; samples: Float32Array; rate: number } | null = null;
  onended: (() => void) | null = null;
  startedAt = -1;
  stopped = false;
  connect() {}
  start(at: number) {
    this.startedAt = at;
  }
  stop() {
    this.stopped = true;
  }
}

export class FakeAudioContext {
  static last: FakeAudioContext | undefined;
  sampleRate = 48_000;
  currentTime = 0;
  state = "running";
  destination = {};
  sources: FakeSource[] = [];
  processor = {
    onaudioprocess: null as ((event: { inputBuffer: { getChannelData: () => Float32Array } }) => void) | null,
    connect() {},
    disconnect() {},
  };
  constructor() {
    FakeAudioContext.last = this;
  }
  async resume() {
    this.state = "running";
  }
  async suspend() {
    this.state = "suspended";
  }
  async close() {
    this.state = "closed";
  }
  createMediaStreamSource() {
    return { connect() {}, disconnect() {} };
  }
  createScriptProcessor() {
    return this.processor;
  }
  createBuffer(_channels: number, length: number, rate: number) {
    const buffer = { duration: length / rate, rate, samples: new Float32Array(length), copyToChannel: (s: Float32Array) => buffer.samples.set(s) };
    return buffer;
  }
  createBufferSource() {
    const source = new FakeSource();
    this.sources.push(source);
    return source;
  }
  /** The microphone delivers a block of samples. */
  capture(level = 0.5) {
    this.processor.onaudioprocess?.({ inputBuffer: { getChannelData: () => new Float32Array(4096).fill(level) } });
  }
}

export class FakeTrack {
  enabled = true;
  stopped = false;
  onended: (() => void) | null = null;
  stop() {
    this.stopped = true;
  }
}

/** Installs the stand-ins; undo with vi.unstubAllGlobals(). */
export function fakeVoice(options: { micError?: string } = {}) {
  const track = new FakeTrack();
  FakeSocket.last = undefined;
  FakeAudioContext.last = undefined;
  const getUserMedia = vi.fn(async (_constraints: MediaStreamConstraints) => {
    if (options.micError) throw new DOMException("no", options.micError);
    return { getTracks: () => [track], getAudioTracks: () => [track] };
  });
  vi.stubGlobal("WebSocket", FakeSocket);
  vi.stubGlobal("AudioContext", FakeAudioContext);
  vi.stubGlobal("navigator", { userAgent: "test", mediaDevices: { getUserMedia } });
  return { track, getUserMedia };
}
