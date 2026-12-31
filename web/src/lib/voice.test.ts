import { afterEach, describe, expect, it, vi } from "vitest";

import { FakeAudioContext, FakeSocket, fakeVoice } from "../../test/fake-voice.ts";
import { decodePCM16, ElevenLabsVoiceClient, encodeBase64, resampleToPCM16, VoiceError, type VoiceGrant, type VoiceOptions, type VoiceStatus } from "./voice.ts";

const GRANT: VoiceGrant = { mode: "live_elevenlabs", allowed: true, signed_url: "wss://api.elevenlabs.io/x?token=t" };
const chunk = (samples: number) => encodeBase64(new Int16Array(samples).fill(1000));
const audio = (event_id: number, samples = 1600) => ({ type: "audio", audio_event: { audio_base_64: chunk(samples), event_id } });

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

function setup(options: Partial<VoiceOptions> = {}) {
  let status: VoiceStatus | undefined;
  const events = { onTranscript: vi.fn(), onCorrection: vi.fn(), onEnd: vi.fn() };
  const client = new ElevenLabsVoiceClient({
    authorize: async () => GRANT,
    variables: { persona_name: "Eva Muster" },
    context: "Speak English.",
    onStatus: (s) => (status = s),
    ...events,
    ...options,
  });
  return { client, ...events, status: () => status! };
}

async function live(options: Partial<VoiceOptions> = {}, formats?: object) {
  const media = fakeVoice();
  const call = setup(options);
  const connected = call.client.connect();
  await vi.waitFor(() => expect(FakeSocket.last).toBeTruthy());
  FakeSocket.last!.accept(formats);
  await connected;
  return { ...call, ...media, socket: FakeSocket.last!, ctx: FakeAudioContext.last! };
}

const failure = (client: ElevenLabsVoiceClient) => client.connect().then(() => null, (err: unknown) => err as VoiceError);

describe("PCM16", () => {
  it("resamples 48 and 44.1 kHz to 16 kHz, averages and clamps", () => {
    expect(resampleToPCM16(new Float32Array(4800), 48_000)).toHaveLength(1600);
    expect(resampleToPCM16(new Float32Array(4410), 44_100)).toHaveLength(1600);
    expect([...resampleToPCM16(Float32Array.of(0, 0.5, 1, 2, 2, 2, -3, -3, -3), 48_000)]).toEqual([16384, 32767, -32768]);
    // A tone above the new limit of 8 kHz is damped instead of folded back.
    const high = Float32Array.from({ length: 4800 }, (_, i) => Math.sin((2 * Math.PI * 16_000 * i) / 48_000));
    expect(Math.max(...resampleToPCM16(high, 48_000))).toBeLessThan(400);
  });

  it("keeps samples at the same rate and interpolates upwards", () => {
    expect([...resampleToPCM16(Float32Array.of(0, 1, -1), 16_000)]).toEqual([0, 32767, -32768]);
    expect([...resampleToPCM16(Float32Array.of(0, 1), 8_000)]).toEqual([0, 16384, 32767, 32767]);
  });

  it("survives the way through base64, also for long audio", () => {
    const pcm = Int16Array.from({ length: 50_000 }, (_, i) => ((i * 37) % 65_536) - 32_768);
    const back = decodePCM16(encodeBase64(pcm));
    expect(back).toHaveLength(pcm.length);
    expect(back.every((s, i) => s * 32_768 === pcm[i])).toBe(true);
    // Little endian: 1 is 01 00.
    expect(encodeBase64(Int16Array.of(1))).toBe(btoa("\x01\x00"));
  });
});

describe("ElevenLabsVoiceClient", () => {
  it("opens the call with variables and briefing, without an override", async () => {
    const { socket, getUserMedia, status } = await live();
    expect(getUserMedia).toHaveBeenCalledWith({ audio: { echoCancellation: true, noiseSuppression: true, autoGainControl: true } });
    expect(socket.url).toBe(GRANT.signed_url);
    expect(socket.sent).toEqual([
      { type: "conversation_initiation_client_data", dynamic_variables: { persona_name: "Eva Muster" } },
      { type: "contextual_update", text: "Speak English." },
    ]);
    expect(status()).toEqual({ phase: "live", muted: false, paused: false, speaking: false, hearing: false });
  });

  it("sends no briefing when there is none", async () => {
    const { client } = setup({ context: "" });
    fakeVoice();
    const connected = client.connect();
    await vi.waitFor(() => expect(FakeSocket.last).toBeTruthy());
    FakeSocket.last!.accept();
    await connected;
    expect(FakeSocket.last!.of("contextual_update")).toEqual([]);
  });

  it("answers a ping with its id", async () => {
    const { socket } = await live();
    socket.message({ type: "ping", ping_event: { event_id: 7, ping_ms: 20 } });
    expect(socket.sent.at(-1)).toEqual({ type: "pong", event_id: 7 });
  });

  it("sends the microphone as 16 kHz PCM16", async () => {
    const { socket, ctx, status } = await live();
    ctx.capture(0.5);
    const samples = decodePCM16(socket.chunks[0]!["user_audio_chunk"] as string);
    expect(samples).toHaveLength(1365); // 4096 / 3
    expect(samples[0]).toBeCloseTo(0.5, 3);
    expect(status().hearing).toBe(true);
    ctx.capture(0);
    expect(status().hearing).toBe(false);
  });

  it("drops microphone audio the network cannot take", async () => {
    const { socket, ctx } = await live();
    socket.bufferedAmount = 1e6;
    ctx.capture();
    expect(socket.chunks).toHaveLength(0);
  });

  it("reports transcripts of both sides and corrections", async () => {
    const { socket, onTranscript, onCorrection } = await live();
    socket.message({ type: "user_transcript", user_transcription_event: { user_transcript: " Good morning ", event_id: 1 } });
    socket.message({ type: "agent_response", agent_response_event: { agent_response: "I lost my card.", event_id: 2 } });
    socket.message({ type: "agent_response_correction", agent_response_correction_event: { corrected_agent_response: "I lost" } });
    socket.message({ type: "user_transcript", user_transcription_event: { user_transcript: "  " } });
    socket.onmessage?.({ data: "not json" });
    expect(onTranscript.mock.calls).toEqual([["human", "Good morning"], ["ai", "I lost my card."]]);
    expect(onCorrection).toHaveBeenCalledWith("I lost");
  });

  it("plays audio without gaps at the rate of the agent", async () => {
    const { socket, ctx, status } = await live({}, { agent_output_audio_format: "pcm_24000", user_input_audio_format: "pcm_16000" });
    socket.message(audio(1, 2400));
    socket.message(audio(1, 2400));
    const [a, b] = ctx.sources;
    expect(a!.buffer!.rate).toBe(24_000);
    expect(a!.buffer!.samples[0]).toBeCloseTo(1000 / 32_768);
    expect(b!.startedAt).toBeCloseTo(a!.startedAt + 0.1);
    expect(status().speaking).toBe(true);
    ctx.sources.forEach((s) => s.onended?.());
    expect(status().speaking).toBe(false);
  });

  it("stops at once when it is interrupted and ignores late audio", async () => {
    const { socket, ctx, status } = await live();
    socket.message(audio(3));
    socket.message(audio(3));
    socket.message({ type: "interruption", interruption_event: { event_id: 5 } });
    expect(ctx.sources.map((s) => s.stopped)).toEqual([true, true]);
    expect(status().speaking).toBe(false);
    socket.message(audio(4));
    expect(ctx.sources).toHaveLength(2);
    socket.message(audio(6));
    expect(ctx.sources).toHaveLength(3);
    expect(ctx.sources[2]!.startedAt).toBeCloseTo(0.03); // not after the cut audio
  });

  it("sends nothing while muted, but still plays", async () => {
    const { client, socket, ctx, track } = await live();
    client.setMuted(true);
    ctx.capture();
    expect(socket.chunks).toHaveLength(0);
    expect(track.enabled).toBe(false);
    socket.message(audio(1));
    expect(ctx.sources).toHaveLength(1);
    client.setMuted(false);
    ctx.capture();
    expect(socket.chunks).toHaveLength(1);
  });

  it("holds microphone and playback on pause and keeps the line", async () => {
    const { client, socket, ctx, track, onTranscript } = await live();
    socket.message(audio(1));
    vi.useFakeTimers();
    client.setPaused(true);
    ctx.capture();
    expect(socket.chunks).toHaveLength(0);
    expect(track.enabled).toBe(false);
    expect(ctx.state).toBe("suspended");
    vi.advanceTimersByTime(10_000);
    expect(socket.of("user_activity")).toHaveLength(2);
    // The rest of the running reply is kept, a new one is not.
    socket.message(audio(1));
    socket.message(audio(2));
    socket.message({ type: "agent_response", agent_response_event: { agent_response: "Hello?", event_id: 2 } });
    expect(ctx.sources).toHaveLength(2);
    expect(onTranscript).not.toHaveBeenCalled();

    client.setPaused(false);
    vi.advanceTimersByTime(10_000);
    expect(socket.of("user_activity")).toHaveLength(2);
    expect(ctx.state).toBe("running");
    ctx.capture();
    expect(socket.chunks).toHaveLength(1);
    socket.message(audio(3));
    expect(ctx.sources).toHaveLength(3);
  });

  it("releases everything on hanging up", async () => {
    const { client, socket, ctx, track, onEnd } = await live();
    socket.message(audio(1));
    client.disconnect();
    client.disconnect();
    expect([socket.closed, track.stopped, ctx.state, ctx.sources[0]!.stopped]).toEqual([true, true, "closed", true]);
    expect(onEnd).not.toHaveBeenCalled();
    client.sendText("anyone?");
    expect(socket.of("user_message")).toHaveLength(0);
  });

  it("lets the caller finish the last sentence after it hung up", async () => {
    const { socket, ctx, track, onEnd } = await live();
    socket.message(audio(1));
    socket.drop();
    expect(track.stopped).toBe(true);
    expect(onEnd).not.toHaveBeenCalled();
    ctx.sources[0]!.onended?.();
    expect(onEnd).toHaveBeenCalledWith("remote", false);
    expect(ctx.state).toBe("closed");
  });

  it("hangs up when the budget of the call is used up", async () => {
    vi.useFakeTimers();
    const { socket, onEnd } = await live({ authorize: async () => ({ ...GRANT, max_call_secs: 60 }) });
    vi.advanceTimersByTime(59_000);
    expect(onEnd).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1_000);
    expect(onEnd).toHaveBeenCalledWith("limit", false);
    expect(socket.closed).toBe(true);
  });

  it("does not ask the budget gate without a microphone", async () => {
    fakeVoice({ micError: "NotAllowedError" });
    const authorize = vi.fn(async () => GRANT);
    const err = await failure(setup({ authorize }).client);
    expect(err).toMatchObject({ code: "mic", message: expect.stringContaining("may not use the microphone") });
    expect(authorize).not.toHaveBeenCalled();
  });

  it.each([
    [{ mode: "simulated", allowed: false, reason: "daily_cap_reached", gate: { message: "The daily budget is used up." } }, "blocked", /FinOps.*daily budget is used up/],
    [{ mode: "simulated", allowed: false, reason: "crm_gate_unavailable" }, "blocked", /cannot be checked/],
    [{ mode: "simulated", allowed: false, reason: "elevenlabs_unavailable" }, "unavailable", /ElevenLabs cannot be reached/],
    [{ mode: "simulated", allowed: true, reason: "no key" }, "unavailable", /not set up/],
  ] as [VoiceGrant, string, RegExp][])("opens no socket when the server refuses: %j", async (grant, code, message) => {
    const { track } = fakeVoice();
    const err = await failure(setup({ authorize: async () => grant }).client);
    expect(err?.code).toBe(code);
    expect(err?.message).toMatch(message);
    expect(FakeSocket.last).toBeUndefined();
    expect([track.stopped, FakeAudioContext.last!.state]).toEqual([true, "closed"]);
  });

  it("reports a browser without audio and a socket that is refused", async () => {
    vi.stubGlobal("navigator", {});
    expect((await failure(setup().client))?.code).toBe("unsupported");
    vi.unstubAllGlobals();

    const { track } = fakeVoice();
    const refused = failure(setup().client);
    await vi.waitFor(() => expect(FakeSocket.last).toBeTruthy());
    FakeSocket.last!.drop();
    expect((await refused)?.code).toBe("unavailable");
    expect(track.stopped).toBe(true);
  });

  it("can be cancelled while it connects", async () => {
    const { track } = fakeVoice();
    const { client } = setup();
    const connecting = failure(client);
    client.disconnect(); // the browser still asks for the microphone
    expect((await connecting)?.code).toBe("cancelled");
    expect(track.stopped).toBe(true);
    expect(FakeSocket.last).toBeUndefined();
  });
});
