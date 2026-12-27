import { act, cleanup, fireEvent, render, screen } from "@testing-library/preact";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeAudioContext, FakeSocket, fakeVoice } from "../../test/fake-voice.ts";
import { BASE, type Pack, type PracticeSession } from "./api.ts";
import { Page } from "./index.tsx";
import { skeleton } from "./prompt.ts";

const PACK = skeleton as unknown as Pack;
const EVERY = 10;
const ASKS = "Hello? Are you still there?";
const COMPLAINS = "Hello?! Is anything happening?";
const GOODBYE = "I am hanging up!";

const START: PracticeSession = {
  id: "eds_1",
  learner_id: "lrn",
  pack_id: PACK.id,
  scenario_id: "scn_lost_card",
  state: "active",
  language: "en",
  temper: "angry",
  difficulty: "advanced",
  target_seconds: 144,
  patience: 60,
  turn_index: 0,
  turns_total: 2,
  transcript: [{ speaker: "caller", text: "I have lost my card.", at_second: 0 }],
  actions: [],
  call_ended: false,
  active_seconds: 0,
  learning_seconds: 0,
  used_learning_aid: false,
  next_silence_at: EVERY,
};

let session: PracticeSession;
let nudges: number;
/** Silent seconds of every report. */
let reports: number[];

/** The engine in small: a line at every multiple of EVERY, the third hangs up. */
function reply(path: string, body: Record<string, unknown>): unknown {
  const say = (speaker: "caller" | "agent", text: string) => ({ transcript: [...session.transcript, { speaker, text, at_second: 0 }] });
  switch (path) {
    case "/packs":
      return { items: [{ id: PACK.id, version: "1", client: PACK.client, industry: "", title: PACK.title, languages: PACK.languages }] };
    case `/packs/${PACK.id}`:
      return PACK;
    case "/progress":
      return { xp: 0, streak: 0, best_scores: {}, mastery: {}, completed_steps: {}, completed_quests: [], passed_wbts: [], unlocked_boss_scenarios: [] };
    case "/sessions":
      return session;
    case "/sessions/eds_1/silence": {
      const silent = body["silent_seconds"] as number;
      reports.push(silent);
      if (silent < EVERY * nudges) nudges = 0;
      if (silent < EVERY * (nudges + 1)) return { session: (session = { ...session, next_silence_at: EVERY * (nudges + 1) }) };
      const line = [ASKS, COMPLAINS, GOODBYE][nudges++]!;
      const ended = nudges === 3;
      session = { ...session, ...say("caller", line), patience: ended ? 0 : 60 - 20 * nudges, next_silence_at: EVERY * (nudges + 1) };
      if (ended) session = { ...session, call_ended: true, end_reason: "silence" };
      return { session, stage: ["check_in", "impatient", "hung_up"][nudges - 1], caller_reply: line };
    }
    case "/sessions/eds_1/turn":
      nudges = 0;
      session = { ...session, ...say("agent", String(body["reply"])), next_silence_at: EVERY };
      session = { ...session, ...say("caller", "And now?") };
      return { session, caller_reply: "And now?", turn_completed: true };
    case "/sessions/eds_1/pause":
      return (session = { ...session, state: "paused_learning", paused_wbt_id: "wbt_card_safety" });
    case "/sessions/eds_1/resume":
      nudges = 0;
      return (session = { ...session, state: "active", next_silence_at: EVERY });
    case "/api/v1/voice/signed-url":
      return { mode: "live_elevenlabs", allowed: true, signed_url: "wss://api.elevenlabs.io/x" };
    default:
      return {};
  }
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "performance", "Date"] });
  localStorage.clear();
  sessionStorage.clear();
  session = START;
  nudges = 0;
  reports = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const { pathname } = new URL(String(input), "http://x");
    if (pathname === "/api/v1/session") return new Response(JSON.stringify({ auth: false }));
    const path = pathname.startsWith(BASE) ? pathname.slice(BASE.length) : pathname;
    return new Response(JSON.stringify(reply(path, init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : {})));
  });
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

/** Moves the clock in small steps; act() renders and runs effects after each. */
async function pass(seconds: number) {
  for (let left = Math.max(seconds * 1000, 500); left > 0; left -= 100) {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(seconds < 0.5 ? 1 : 100);
      await new Promise((done) => setImmediate(done));
    });
  }
}
const button = (name: string | RegExp) => screen.getByRole<HTMLButtonElement>("button", { name });
const log = () => screen.getByRole("log").textContent ?? "";
const count = (text: string) => log().split(text).length - 1;
const meter = () => screen.getByTestId("edu-silence");
const option = () => screen.getByRole<HTMLInputElement>("checkbox", { name: /Caller impatience/ });

async function desk() {
  history.replaceState(null, "", "/edu/desk");
  const view = render(<Page />);
  for (let i = 0; i < 50 && !screen.queryByRole("button", { name: "Answer the call" }); i++) await pass(0.1);
  return view;
}
async function call() {
  const view = await desk();
  fireEvent.click(button("Answer the call"));
  await pass(0.1);
  return view;
}

describe("dead air in Text-Sim", () => {
  it("asks, complains, hangs up and locks the input", async () => {
    const { container } = await call();
    expect(meter().dataset["level"]).toBe("ok");
    await pass(7);
    expect(meter().dataset["level"]).toBe("warn");
    expect(reports).toEqual([]);
    await pass(4);
    expect(count(ASKS)).toBe(1);
    expect(meter().dataset["level"]).toBe("breach");
    expect(screen.getByText("Patience 40 %")).toBeTruthy();
    await pass(10);
    expect(count(COMPLAINS)).toBe(1);
    expect(screen.getByLabelText("Your reply")).toBeTruthy();
    expect(container.querySelector("[style]")).toBeNull();
    await pass(10);
    expect(count(GOODBYE)).toBe(1);
    expect(screen.getByText(/The caller has hung up: too much dead air/)).toBeTruthy();
    expect(screen.queryByLabelText("Your reply")).toBeNull();
    expect(screen.queryByTestId("edu-silence")).toBeNull();
    expect(button("Show my scorecard")).toBeTruthy();
    await pass(60);
    expect(reports).toEqual([10, 20, 30]);
  });

  it("starts again with a reply and shows every line once", async () => {
    await call();
    await pass(11);
    await pass(8);
    fireEvent.input(screen.getByLabelText("Your reply"), { target: { value: "I am here." } });
    fireEvent.click(button("Send reply"));
    await pass(0.1);
    expect([count(ASKS), count("I am here."), count("And now?")]).toEqual([1, 1, 1]);
    expect(meter().textContent).toContain("Dead air · 0 s");
    await pass(8);
    expect(reports).toEqual([10]);
    await pass(3);
    expect(reports).toEqual([10, 10]);
    expect(count(ASKS)).toBe(2); // asks again instead of complaining

    // Picking an action is a sign of life the engine has to be told about.
    fireEvent.click(button(new RegExp(PACK.actions[0]!.label.en!)));
    await pass(0.1);
    expect(reports).toEqual([10, 10, 0]);
  });

  it("waits during Pause & Learn", async () => {
    await call();
    await pass(8);
    fireEvent.click(button(/Pause & Learn/));
    await pass(120);
    expect(screen.queryByTestId("edu-silence")).toBeNull();
    expect(reports).toEqual([]);
    fireEvent.click(button(/Resume without the quiz/));
    await pass(8);
    expect(reports).toEqual([]);
    await pass(3);
    expect(reports).toEqual([10]);
  });

  it("is on by default, can be switched off and stays off", async () => {
    await desk();
    expect(option().checked).toBe(true);
    fireEvent.click(option());
    fireEvent.click(button("Answer the call"));
    await pass(60);
    expect(reports).toEqual([]);
    expect(screen.queryByTestId("edu-silence")).toBeNull();
    expect(option().checked).toBe(false);
    fireEvent.click(option());
    await pass(11);
    expect(reports).toEqual([10]);
  });

  it("stands still for people who want less motion", () => {
    const css = readFileSync(join(process.cwd(), "src/edu/edu.css"), "utf8");
    expect(css.slice(css.lastIndexOf("prefers-reduced-motion: reduce"))).toMatch(/\.edu-silence > i,[^}]*animation: none/);
  });
});

describe("dead air in a live call", () => {
  const says = (text: string) =>
    act(() => FakeSocket.last!.message({ type: "agent_response", agent_response_event: { agent_response: text, event_id: 1 } }));
  const hears = (text: string) => act(() => FakeSocket.last!.message({ type: "user_transcript", user_transcription_event: { user_transcript: text } }));
  const speaks = () => act(() => FakeSocket.last!.message({ type: "audio", audio_event: { audio_base_64: btoa("\0\0\0\0"), event_id: 1 } }));
  const falls = () => act(() => FakeAudioContext.last!.sources.at(-1)!.onended!());

  async function live() {
    fakeVoice();
    await desk();
    fireEvent.click(button("Live Voice (ElevenLabs)"));
    fireEvent.click(button("Answer the call"));
    await pass(0.1);
    await act(async () => FakeSocket.last!.accept());
    await pass(0.1);
    return FakeSocket.last!;
  }

  it("counts only while nobody speaks", async () => {
    await live();
    await speaks();
    await pass(60);
    await falls();
    await pass(6);
    await act(() => FakeAudioContext.last!.capture(0.5));
    await pass(60);
    await act(() => FakeAudioContext.last!.capture(0));
    expect(reports).toEqual([]);
    await hears("..."); // the platform's word for silence
    await pass(5);
    expect(reports).toEqual([10]);
    await hears("One moment, please.");
    await pass(8);
    expect(reports).toEqual([10, 0]);
    expect(log()).not.toContain("...");
  });

  it("lets the voice say the line, shows it once and hangs up after the goodbye", async () => {
    const socket = await live();
    await pass(11);
    expect(String(socket.of("contextual_update").at(-1)!["text"])).toContain(`"${ASKS}" Then wait for an answer.`);
    expect(socket.of("user_message")).toEqual([{ type: "user_message", text: "..." }]);
    expect(count(ASKS)).toBe(1);
    await says("Hello? Anybody there?");
    expect([count(ASKS), count("Hello? Anybody there?")]).toEqual([0, 1]);

    await pass(10);
    await pass(10);
    expect(String(socket.of("contextual_update").at(-1)!["text"])).toContain("hang up");
    await speaks();
    await pass(5);
    expect(socket.closed).toBe(false);
    await falls();
    await pass(2);
    expect(socket.closed).toBe(true);
    expect(screen.getByText(/too much dead air/)).toBeTruthy();
  });
});
