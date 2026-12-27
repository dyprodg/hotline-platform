import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeAudioContext, FakeSocket, fakeVoice } from "../../test/fake-voice.ts";
import { BASE, learnerId, type Pack, type PracticeSession, type Progress } from "./api.ts";
import { clock } from "./desk.tsx";
import { blank, fieldsOf, optionsFor, type Schema } from "./form.tsx";
import { Page, pageFor } from "./index.tsx";
import { callerBrief, settles } from "./live.tsx";
import { buildPrompt, PROMPT, skeleton } from "./prompt.ts";
import { barStep } from "./ui.tsx";

// The skeleton of the specification is a complete, valid pack (de, en).
const PACK = skeleton as unknown as Pack;

const SCHEMA: Schema = {
  properties: { products: { type: "array", items: { $ref: "#/$defs/Product" } } },
  $defs: {
    Text: { type: "object" },
    Product: {
      type: "object",
      required: ["id", "name", "description"],
      properties: {
        id: { type: "string" },
        name: { type: "string" },
        description: { $ref: "#/$defs/Text" },
        monthly_price_minor: { type: "integer", minimum: 0 },
        policy_ids: { type: "array", items: { type: "string" } },
      },
    },
  },
};

const PROGRESS: Progress = {
  learner_id: "lrn",
  pack_id: PACK.id,
  xp: 120,
  streak: 2,
  best_streak: 3,
  sessions_finished: 4,
  sessions_passed: 3,
  passed_wbts: [],
  passed_scenarios: [],
  best_scores: {},
  completed_steps: { quest_cards: [] },
  completed_quests: [],
  mastery: { quest_cards: 0 },
  unlocked_boss_scenarios: [],
};

const SESSION: PracticeSession = {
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
  active_seconds: 65,
  learning_seconds: 0,
  used_learning_aid: false,
};

interface Sent {
  method: string;
  path: string;
  body: unknown;
}
let sent: Sent[] = [];
/** Answers by "METHOD path"; a function gets the body. */
let routes: Record<string, unknown> = {};

const answer = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });

beforeEach(() => {
  sent = [];
  localStorage.clear();
  sessionStorage.clear();
  routes = {
    "GET /packs": {
      items: [{ id: PACK.id, version: "1.0.0", client: PACK.client, industry: "banking", title: PACK.title, languages: PACK.languages }],
    },
    [`GET /packs/${PACK.id}`]: PACK,
    "GET /progress": PROGRESS,
    "GET /schema": SCHEMA,
    "POST /packs/validate": { valid: true, issues: [] },
  };
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = new URL(String(input), "http://x");
    if (url.pathname === "/api/v1/session") return answer(200, { auth: false });
    const method = init?.method ?? "GET";
    const path = url.pathname.startsWith(BASE) ? url.pathname.slice(BASE.length) : url.pathname;
    const raw = init?.body as string | undefined;
    sent.push({ method, path, body: raw ? (JSON.parse(raw) as unknown) : undefined });
    const found = routes[`${method} ${path}`];
    if (found instanceof Response) return found.clone();
    if (found === undefined) return answer(404, { error: `no ${method} ${path}`, code: "not_found" });
    return answer(200, typeof found === "function" ? (found as (body: unknown) => unknown)(raw ? JSON.parse(raw) : undefined) : found);
  });
});

afterEach(cleanup);

async function open(path: string, heading: string | RegExp) {
  history.replaceState(null, "", path);
  const view = render(<Page />);
  await screen.findByRole("heading", { level: 1, name: heading });
  return view;
}

const button = (name: string | RegExp) => screen.getByRole<HTMLButtonElement>("button", { name });
const last = (method: string, path: string) => sent.findLast((s) => s.method === method && s.path === path)?.body;

/** Answers the quiz of the only module; right decides whether it passes. */
async function answerQuiz(right: boolean) {
  fireEvent.click(button("Next card"));
  fireEvent.click(button("Start quiz"));
  const groups = screen.getAllByRole("group");
  groups.slice(-2).forEach((g, i) => {
    const correct = PACK.wbt_modules[0]!.quiz[i]!.correct_index;
    fireEvent.click(within(g).getAllByRole("radio")[right ? correct : 1 - correct]!);
  });
  fireEvent.click(button("Check answers"));
}

const quizResult = (passed: boolean) => ({
  wbt_id: "wbt_card_safety",
  score_percent: passed ? 100 : 0,
  pass_percent: 100,
  passed,
  answers: PACK.wbt_modules[0]!.quiz.map((q) => ({
    question_id: q.id,
    answer: passed ? q.correct_index : 1 - q.correct_index,
    correct_index: q.correct_index,
    correct: passed,
  })),
  delta: { xp_awarded: passed ? 50 : 0, completed_steps: passed ? [{ quest_id: "quest_cards", step_id: "learn" }] : [], completed_quests: [], unlocked_boss_scenarios: [] },
});

describe("helpers", () => {
  it("rounds bars to steps, formats the clock and finds the page", () => {
    expect([barStep(-3), barStep(42), barStep(43), barStep(140), barStep(Number.NaN)]).toEqual([0, 40, 45, 100, 0]);
    expect([clock(0), clock(65.9), clock(-1)]).toEqual(["00:00", "01:05", "00:00"]);
    expect([pageFor("/edu").label, pageFor("/edu/studio/").label, pageFor("/edu/x").label]).toEqual(["Hub", "Studio", "Hub"]);
  });

  it("has a width in the stylesheet for every step of a bar", () => {
    const css = readFileSync(join(process.cwd(), "src/edu/edu.css"), "utf8");
    for (let n = 5; n <= 100; n += 5) expect(css).toContain(`.edu-bar i[data-w="${n}"] { width: ${n}%; }`);
  });

  it("invents a stable pseudonym the service accepts", () => {
    expect(learnerId()).toMatch(/^lrn_[0-9a-f]{32}$/);
    expect(learnerId()).toBe(learnerId());
  });

  it("fills required fields and offers only what the pack holds", () => {
    expect(blank(SCHEMA.$defs!["Product"]!, SCHEMA)).toEqual({ id: "", name: "", description: {} });
    expect(fieldsOf({ properties: { b: {}, id: {}, a: {} }, required: ["id", "b"] }).map(([n]) => n)).toEqual(["id", "b", "a"]);
    expect(optionsFor("persona_id", PACK, {}, "en")).toEqual([{ id: "per_eva_muster", name: "Eva Muster" }]);
    expect(optionsFor("required_step_ids", PACK, { steps: [{ id: "learn" }] }, "en")).toEqual([{ id: "learn", name: "learn" }]);
    expect(optionsFor("name", PACK, {}, "en")).toBeNull();
  });

  it("keeps the generator prompt in step with docs/edu-pack-spec.md", () => {
    const spec = readFileSync(join(process.cwd(), "../docs/edu-pack-spec.md"), "utf8");
    expect(spec).toContain("```text\n" + PROMPT + "```");
    const doc = /<!-- skeleton:start -->\n```json\n([\s\S]*?)```\n<!-- skeleton:end -->/.exec(spec)?.[1];
    expect(JSON.parse(doc!)).toEqual(skeleton);

    const prompt = buildPrompt({ name: "Bank $& Co", industry: "banking", currency: "eur", languages: ["fr", "en"] });
    expect(prompt).toContain("Client: Bank $& Co   Industry: banking   Currency: EUR");
    expect(prompt).toContain("Languages: fr, en   Default language: fr");
    expect(prompt).toContain('"schema_version":"edu-pack.v1"');
    // Only the material is left to paste.
    expect(prompt.match(/<<[^>]*>>/g)).toEqual(["<<paste the product sheet or wiki text>>"]);
  });
});

describe("/edu", () => {
  it("shows the pitch, the figures and the ways in, without a style attribute", async () => {
    const { container } = await open("/edu", /Practise the hard calls/);
    expect(screen.getByText("0 personal data")).toBeTruthy();
    expect(screen.getByText("Works-council friendly")).toBeTruthy();
    expect(screen.getByTestId("edu-kpis").textContent).toMatch(/XP120.*Call streak2.*Calls passed3 \/ 4/);
    expect(screen.getByRole("link", { name: /Back to Wallboard/ }).getAttribute("href")).toBe("/");
    expect(screen.getByRole("link", { name: "Hub" }).getAttribute("aria-current")).toBe("page");

    fireEvent.click(screen.getByRole("link", { name: "Quests" }));
    await screen.findByRole("heading", { level: 1, name: "Catalog Quests" });
    expect(location.pathname).toBe("/edu/quests");
    expect(document.title).toBe("Quests · Agent Edu Suite");
    expect(container.querySelector("[style]")).toBeNull();
  });

  it("says when the service cannot be reached and tries again", async () => {
    const packs = routes["GET /packs"];
    routes["GET /packs"] = answer(503, { error: "crm service not configured" });
    history.replaceState(null, "", "/edu");
    render(<Page />);
    expect((await screen.findByRole("alert")).textContent).toContain("crm service not configured");
    routes["GET /packs"] = packs;
    fireEvent.click(button("Try again"));
    await screen.findByRole("heading", { level: 1 });
  });
});

describe("/edu/desk", () => {
  it("starts a call with every override", async () => {
    routes["POST /sessions"] = SESSION;
    await open("/edu/desk?scenario=scn_lost_card", "Practice Desk");
    fireEvent.change(screen.getByLabelText("Language"), { target: { value: "en" } });
    fireEvent.change(screen.getByLabelText("Temper"), { target: { value: PACK.temper_profiles[0]!.temper } });
    fireEvent.change(screen.getByLabelText("Difficulty"), { target: { value: "advanced" } });
    fireEvent.click(button("Answer the call"));
    expect(await screen.findByText("I have lost my card.")).toBeTruthy();
    expect(last("POST", "/sessions")).toEqual({
      learner_id: learnerId(),
      pack_id: PACK.id,
      scenario_id: "scn_lost_card",
      language: "en",
      temper: PACK.temper_profiles[0]!.temper,
      difficulty: "advanced",
    });
  });

  it("keeps a locked boss call closed", async () => {
    await open("/edu/desk?scenario=scn_fake_it", "Practice Desk");
    expect(screen.getByText(/This boss call is locked/)).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Answer the call" })).toBeNull();
    expect(screen.getByLabelText<HTMLSelectElement>("Difficulty").disabled).toBe(true);
  });

  it("pauses, freezes the clock, teaches, resumes with a hint card and grades without a penalty", async () => {
    let session = SESSION;
    routes["POST /sessions"] = SESSION;
    routes["POST /sessions/eds_1/pause"] = () => (session = { ...session, state: "paused_learning", paused_wbt_id: "wbt_card_safety" });
    routes["POST /sessions/eds_1/quiz"] = quizResult(true);
    routes["POST /sessions/eds_1/resume"] = () => {
      const { paused_wbt_id: _, ...rest } = session;
      return (session = { ...rest, state: "active", used_learning_aid: true, learning_seconds: 40, hint_card: { wbt_id: "wbt_card_safety", title: "Blocking cards safely", text: "Never ask for the PIN." } });
    };
    routes["POST /sessions/eds_1/turn"] = () => {
      session = { ...session, turn_index: 2, call_ended: true, end_reason: "resolved", actions: [{ code: "verify_identity", turn_id: "verify", result: "accepted" }] };
      return { session, caller_reply: "Thank you!", turn_completed: true, action_result: "accepted" };
    };
    const scorecard = {
      rubric_id: "r",
      score: 92,
      pass_score: 70,
      passed: true,
      criteria: [{ id: "c", label: "Solution", metric: "resolution", weight: 100, score: 92 }],
      violations: [],
      coaching: ["Verify first."],
    };
    routes["POST /sessions/eds_1/finish"] = () => ({
      session: { ...session, state: "finished", scorecard },
      scorecard,
      delta: { xp_awarded: 100, completed_steps: [], completed_quests: [], unlocked_boss_scenarios: ["scn_fake_it"] },
      progress: PROGRESS,
    });

    const { container } = await open("/edu/desk", "Practice Desk");
    fireEvent.click(button("Answer the call"));
    await screen.findByTestId("edu-timer");

    fireEvent.click(button(/Pause & Learn/));
    await screen.findByTestId("edu-module");
    expect(last("POST", "/sessions/eds_1/pause")).toEqual({ wbt_id: "wbt_card_safety" });
    const timer = screen.getByTestId("edu-timer");
    expect(timer.dataset["frozen"]).toBe("true");
    const frozen = screen.getByRole("timer").textContent;
    await new Promise((r) => setTimeout(r, 1200));
    expect(screen.getByRole("timer").textContent).toBe(frozen);
    expect(button(/Resume without the quiz/)).toBeTruthy();

    await answerQuiz(true);
    fireEvent.click(await screen.findByRole("button", { name: /Resume with Hint Card/ }));
    expect((await screen.findByTestId("edu-hint")).textContent).toContain("Never ask for the PIN.");
    expect(last("POST", "/sessions/eds_1/quiz")).toEqual({ wbt_id: "wbt_card_safety", answers: [1, 0] });

    // An action travels together with the reply.
    fireEvent.click(button(new RegExp(PACK.actions[0]!.label.en!)));
    fireEvent.input(screen.getByLabelText("Your reply"), { target: { value: "Your identity, please?" } });
    fireEvent.click(button("Send reply and action"));
    fireEvent.click(await screen.findByRole("button", { name: "Show my scorecard" }));
    expect(last("POST", "/sessions/eds_1/turn")).toEqual({ reply: "Your identity, please?", action: "verify_identity" });

    const card = await screen.findByTestId("edu-scorecard");
    expect(card.textContent).toContain("92 / 100");
    expect(card.textContent).toContain("With learning aid — no penalty");
    expect(card.textContent).toContain("Boss call unlocked");
    expect(card.textContent).toContain("Verify first.");
    expect(container.querySelector("[style]")).toBeNull();
  });

  it("finds a running call again after a reload", async () => {
    sessionStorage.setItem(`edu.session.${PACK.id}`, "eds_1");
    routes["GET /sessions/eds_1"] = SESSION;
    await open("/edu/desk", "Practice Desk");
    expect(await screen.findByText("I have lost my card.")).toBeTruthy();
  });

  it("forgets a call the service no longer knows", async () => {
    sessionStorage.setItem(`edu.session.${PACK.id}`, "eds_gone");
    await open("/edu/desk", "Practice Desk");
    expect(await screen.findByRole("button", { name: "Answer the call" })).toBeTruthy();
    expect(sessionStorage.getItem(`edu.session.${PACK.id}`)).toBeNull();
  });
});

describe("/edu/desk with live voice", () => {
  const SIGNED = "/api/v1/voice/signed-url";
  const scenario = PACK.scenarios[0]!;
  const heard = (text: string) => FakeSocket.last!.message({ type: "user_transcript", user_transcription_event: { user_transcript: text, event_id: 1 } });
  const says = (text: string) => FakeSocket.last!.message({ type: "agent_response", agent_response_event: { agent_response: text, event_id: 1 } });
  const turns = () => sent.filter((s) => s.path === "/sessions/eds_1/turn").map((s) => s.body);
  const bar = () => screen.getByTestId("edu-voice");
  let session: PracticeSession;

  beforeEach(() => {
    session = SESSION;
    routes["POST /sessions"] = SESSION;
    routes[`POST ${SIGNED}`] = { mode: "live_elevenlabs", allowed: true, signed_url: "wss://api.elevenlabs.io/x", max_call_secs: 600 };
    routes["POST /sessions/eds_1/pause"] = () => (session = { ...session, state: "paused_learning", paused_wbt_id: "wbt_card_safety" });
    routes["POST /sessions/eds_1/resume"] = () => {
      const { paused_wbt_id: _, ...rest } = session;
      return (session = { ...rest, state: "active" });
    };
    routes["POST /sessions/eds_1/turn"] = ({ action }: { action: string }) => {
      session = { ...session, turn_index: 1, actions: [{ code: action, turn_id: "verify", result: "accepted" }] };
      return { session, caller_reply: "1 April 1990. And the card?", turn_completed: true, action_result: "accepted" };
    };
    const scorecard = { rubric_id: "r", score: 88, pass_score: 70, passed: true, criteria: [], violations: [], coaching: [] };
    routes["POST /sessions/eds_1/finish"] = () => ({
      session: { ...session, state: "finished", scorecard },
      scorecard,
      delta: { xp_awarded: 0, completed_steps: [], completed_quests: [], unlocked_boss_scenarios: [] },
      progress: PROGRESS,
    });
  });
  afterEach(() => {
    cleanup();
    vi.unstubAllGlobals();
  });

  async function answerLive() {
    const media = fakeVoice();
    const view = await open("/edu/desk", "Practice Desk");
    fireEvent.click(button("Live Voice (ElevenLabs)"));
    fireEvent.click(button("Answer the call"));
    return { ...media, ...view };
  }
  async function connected() {
    const media = await answerLive();
    await waitFor(() => expect(FakeSocket.last).toBeTruthy());
    FakeSocket.last!.accept();
    await waitFor(() => expect(bar().dataset["state"]).toBe("listening"));
    return { ...media, socket: FakeSocket.last!, ctx: FakeAudioContext.last! };
  }

  it("stays free by default: no microphone, no signed URL", async () => {
    const { getUserMedia } = fakeVoice();
    await open("/edu/desk", "Practice Desk");
    expect(button("Text-Sim (0 CHF)").getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(button("Answer the call"));
    await screen.findByText("I have lost my card.");
    expect(getUserMedia).not.toHaveBeenCalled();
    expect(last("POST", SIGNED)).toBeUndefined();
    expect(screen.queryByTestId("edu-voice")).toBeNull();
  });

  it("speaks: transcript, mute, graded action, scorecard", async () => {
    const { socket, ctx, track, container } = await connected();
    expect(last("POST", SIGNED)).toEqual({ agent: "caller" });
    expect(screen.queryByText("I have lost my card.")).toBeNull(); // the AI opens the call itself
    says("Hello, my card is gone!");
    heard("Good morning. Your date of birth, please?");
    expect(await screen.findByText("Hello, my card is gone!")).toBeTruthy();
    expect(screen.getByText("Good morning. Your date of birth, please?").closest("li")!.dataset["who"]).toBe("agent");
    expect(turns()).toEqual([]); // talking alone costs no patience

    fireEvent.click(button("Mute"));
    ctx.capture();
    expect(socket.chunks).toHaveLength(0);
    expect(bar().textContent).toContain("Microphone muted");
    fireEvent.click(button("Unmute"));
    ctx.capture();
    expect(socket.chunks).toHaveLength(1);

    fireEvent.click(button(new RegExp(PACK.actions[0]!.label.en!)));
    await waitFor(() => expect(turns()).toEqual([{ reply: "Good morning. Your date of birth, please?", action: "verify_identity", mode: "live" }]));
    await waitFor(() => expect(String(socket.of("contextual_update").at(-1)!["text"])).toContain("1 April 1990. And the card?"));
    expect(container.querySelector("[style]")).toBeNull();

    fireEvent.click(button("Hang up and show my score"));
    await screen.findByTestId("edu-scorecard");
    expect([socket.closed, track.stopped, ctx.state]).toEqual([true, true, "closed"]);
  });

  it("goes silent for Pause & Learn and comes back on Resume", async () => {
    const { socket, ctx } = await connected();
    fireEvent.click(button(/Pause & Learn/));
    ctx.capture();
    expect(socket.chunks).toHaveLength(0);
    expect(ctx.state).toBe("suspended");
    await screen.findByTestId("edu-module");
    expect(bar().dataset["state"]).toBe("hold");
    expect(screen.getByTestId("edu-timer").dataset["frozen"]).toBe("true");
    fireEvent.click(button(/Resume without the quiz/));
    await waitFor(() => expect(bar().dataset["state"]).toBe("listening"));
    ctx.capture();
    expect(socket.chunks).toHaveLength(1);
    expect(String(socket.sent.at(-2)!["text"])).toContain("back on the line");
  });

  it("calls back when the caller dropped out during the lesson", async () => {
    const { socket } = await connected();
    heard("One moment, please.");
    fireEvent.click(button(/Pause & Learn/));
    await screen.findByTestId("edu-module");
    socket.drop();
    fireEvent.click(button(/Resume without the quiz/));
    await waitFor(() => expect(FakeSocket.last).not.toBe(socket));
    FakeSocket.last!.accept();
    await waitFor(() => expect(bar().dataset["state"]).toBe("listening"));
  });

  it.each([
    ["the FinOps budget", {}, { mode: "simulated", allowed: false, reason: "daily_cap_reached", gate: { message: "The daily budget of CHF 5.00 is used up." } }, /daily budget of CHF 5.00 is used up/],
    ["the microphone", { micError: "NotAllowedError" }, undefined, /may not use the microphone/],
  ])("falls back to Text-Sim when %s says no", async (_name, media, grant, message) => {
    if (grant) routes[`POST ${SIGNED}`] = grant;
    fakeVoice(media);
    await open("/edu/desk", "Practice Desk");
    fireEvent.click(button("Live Voice (ElevenLabs)"));
    fireEvent.click(button("Answer the call"));
    const note = await screen.findByText(message);
    expect(note.textContent).toContain("goes on as Text-Sim (0 CHF)");
    expect(button("Text-Sim (0 CHF)").getAttribute("aria-pressed")).toBe("true");
    expect(screen.getByText("I have lost my card.")).toBeTruthy();
    fireEvent.input(screen.getByLabelText("Your reply"), { target: { value: "Your identity?" } });
    fireEvent.click(button("Send reply"));
    await waitFor(() => expect(turns()).toEqual([{ reply: "Your identity?", action: "" }]));
    expect(FakeSocket.last).toBeUndefined();
  });

  it("hangs up when the page is left", async () => {
    const { socket, track } = await connected();
    fireEvent.click(screen.getByRole("link", { name: "Quests" }));
    await screen.findByRole("heading", { level: 1, name: "Catalog Quests" });
    expect([socket.closed, track.stopped]).toEqual([true, true]);
  });

  it("briefs the caller with every variable its prompt uses", () => {
    const { variables, context } = callerBrief(PACK, scenario, SESSION, SESSION.transcript);
    expect(variables).toMatchObject({
      scenario_title: "Lost card",
      customer_name: "Eva Muster",
      persona_name: "Eva Muster",
      language: "English",
      temper: "Angry",
      difficulty: "Advanced",
      customer_id: "EDU-1",
    });
    expect(variables.opening_line).toContain("I have lost my card.");
    for (const key of ["postal_code", "birth_date", "mood", "issue_brief", "hidden_constraint", "resolution_goal"] as const) expect(variables[key]).toBeTruthy();
    expect(context).toContain("Speak English");
    expect(context).toContain("1 April 1990");
    expect(context).not.toContain("already running");
    expect(callerBrief(PACK, scenario, SESSION, [...SESSION.transcript, { speaker: "agent", text: "Hello", at_second: 3 }]).context).toContain("Agent: Hello");
  });

  it("grades speech only when it completes the step", () => {
    const worded = { ...scenario, turns: [{ id: "ask", keywords: { en: ["date of  birth"] }, caller_on_success: {}, caller_on_miss: {} }] };
    expect(settles(worded, SESSION, "Good morning")).toBe(false);
    expect(settles(worded, SESSION, "Your DATE of birth?")).toBe(true);
    expect(settles(scenario, SESSION, "Your date of birth?")).toBe(false); // needs the action
    const done: PracticeSession = { ...SESSION, actions: [{ code: "verify_identity", turn_id: "verify", result: "accepted" }] };
    expect(settles(scenario, done, "Thank you")).toBe(true);
  });
});

describe("/edu/quests", () => {
  it("shows mastery and what still locks the boss call", async () => {
    routes["GET /progress"] = { ...PROGRESS, completed_steps: { quest_cards: ["learn"] }, mastery: { quest_cards: 30 } };
    const { container } = await open("/edu/quests", "Catalog Quests");
    expect(await screen.findByText(/60 % mastery \(now 30 %\)/)).toBeTruthy();
    expect(screen.getByRole("meter").getAttribute("aria-valuenow")).toBe("30");
    expect(container.querySelector(".edu-bar i")?.getAttribute("data-w")).toBe("30");
    const boss = container.querySelector('[data-boss="true"]')!;
    expect(boss.getAttribute("data-locked")).toBe("true");
    expect(boss.textContent).toMatch(/✓ done: .*○ open: /);
    expect(boss.querySelector("a")).toBeNull();
  });

  it("runs a module on its own, with a retry after a failed quiz", async () => {
    routes["POST /wbts/submit"] = quizResult(false);
    await open("/edu/quests", "Catalog Quests");
    fireEvent.click(button(/^Start: /));
    await answerQuiz(false);
    await screen.findByText(/Not passed yet: 0 % \(needs 100 %\)/);
    fireEvent.click(button("Read the cards again"));

    routes["POST /wbts/submit"] = quizResult(true);
    await answerQuiz(true);
    expect(await screen.findByText("+50 XP")).toBeTruthy();
    expect(last("POST", "/wbts/submit")).toEqual({ learner_id: learnerId(), pack_id: PACK.id, wbt_id: "wbt_card_safety", answers: [1, 0] });
    fireEvent.click(button("Back to the quests"));
    await waitFor(() => expect(button(/^Start: /)).toBeTruthy());
  });
});

describe("/edu/studio", () => {
  const issue = { severity: "error", code: "required", path: "products[0].name", message: "must not be empty" };

  it("edits a product with live validation and saves it", async () => {
    await open("/edu/studio", "Authoring Studio");
    const product = PACK.products[0]!;
    fireEvent.click(await screen.findByRole("button", { name: new RegExp(product.name) }));
    const name = await screen.findByLabelText<HTMLInputElement>("Name");
    expect(screen.getByLabelText<HTMLInputElement>("Id").readOnly).toBe(true);
    expect(button("Save product").disabled).toBe(true);

    routes["POST /packs/validate"] = { valid: false, issues: [issue, { severity: "warning", code: "boss_unreachable", path: "scenarios[1]", message: "no quest ends in it" }] };
    fireEvent.input(name, { target: { value: "" } });
    await screen.findByText(/Errors: 1/);
    expect(screen.getByText(/Warnings: 1/)).toBeTruthy();
    expect(name.getAttribute("aria-invalid")).toBe("true");
    expect(button("Save product").disabled).toBe(true);

    routes["POST /packs/validate"] = { valid: true, issues: [] };
    routes[`PUT /packs/${PACK.id}/products`] = (item: Pack["products"][number]) => ({ pack: { ...PACK, products: [item] }, issues: [] });
    fireEvent.input(name, { target: { value: "Debit Plus" } });
    await waitFor(() => expect(button("Save product").disabled).toBe(false));
    fireEvent.click(button("Save product"));
    expect(await screen.findByText("✓ Saved.")).toBeTruthy();
    expect(last("PUT", `/packs/${PACK.id}/products`)).toEqual({ ...product, name: "Debit Plus" });
    expect(screen.getByRole("button", { name: /Debit Plus/ })).toBeTruthy();
  });

  it("offers export and schema and names what is wrong with an import", async () => {
    await open("/edu/studio", "Authoring Studio");
    expect(screen.getByRole("link", { name: /Export pack JSON/ }).getAttribute("href")).toBe(`${BASE}/packs/${PACK.id}/export`);
    expect(screen.getByRole("link", { name: /JSON Schema/ }).getAttribute("href")).toBe(`${BASE}/schema`);
    fireEvent.click(button("Import & AI"));

    const write = vi.fn(async () => {});
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText: write } });
    fireEvent.input(screen.getByLabelText("Client"), { target: { value: "Alpen Versicherung" } });
    fireEvent.click(button("Copy AI generator prompt"));
    await screen.findByText(/✓ Copied/);
    expect(write).toHaveBeenCalledWith(expect.stringContaining("Client: Alpen Versicherung"));
    vi.unstubAllGlobals();

    routes["POST /packs/import"] = answer(422, { error: "invalid pack", code: "bad_request", issues: [issue] });
    fireEvent.input(screen.getByLabelText("Pack JSON"), { target: { value: JSON.stringify(PACK) } });
    fireEvent.click(button("Import pack"));
    expect(await screen.findByText("products[0].name")).toBeTruthy();

    routes["POST /packs/import"] = { pack: PACK, issues: [] };
    fireEvent.click(button("Import pack"));
    await waitFor(() => expect(button("Products").getAttribute("aria-pressed")).toBe("true"));
    expect(last("POST", "/packs/import")).toEqual(PACK);
  });
});
