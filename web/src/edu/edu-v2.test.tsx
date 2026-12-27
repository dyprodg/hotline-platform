import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { BASE, type Board, learnerId, type Mission, type Pack, type PracticeSession, type Recording, type Workspace } from "./api.ts";
import { QuizGuard } from "./guard.ts";
import { Page, pageFor } from "./index.tsx";
import { wbtRoute } from "./link.tsx";
import { skeleton } from "./prompt.ts";

const PACK = skeleton as unknown as Pack;
const WBT = PACK.wbt_modules[0]!;
const CALL = PACK.scenarios[0]!;

const SESSION: PracticeSession = {
  id: "eds_1",
  learner_id: "lrn",
  pack_id: PACK.id,
  scenario_id: CALL.id,
  state: "active",
  language: "en",
  temper: "calm",
  difficulty: "beginner",
  target_seconds: 144,
  patience: 60,
  turn_index: 0,
  turns_total: 2,
  transcript: [{ speaker: "caller", text: "I have lost my card.", at_second: 0 }],
  actions: [],
  call_ended: false,
  active_seconds: 5,
  learning_seconds: 0,
  used_learning_aid: false,
};

const desk = (over: Partial<Workspace> = {}): Workspace => ({ presence: "offline", since: new Date().toISOString(), queue: [], calls: [], ...over });
const ITEM = { wbt_id: WBT.id, title: WBT.title, minutes: 3, source: "campaign" as const, snoozed: 0 };
const OFFER = { ...ITEM, id: "psh_1", expires_in: 30 };

interface Sent {
  method: string;
  path: string;
  query: string;
  body: unknown;
}
let sent: Sent[] = [];
let routes: Record<string, unknown> = {};
let role = "";
const answer = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });

/** All tabs of a test; jsdom has neither a second tab nor event streams. */
class FakeChannel {
  static all = new Set<FakeChannel>();
  onmessage: ((event: { data: unknown }) => void) | null = null;
  constructor() {
    FakeChannel.all.add(this);
  }
  postMessage(data: unknown) {
    for (const c of [...FakeChannel.all]) if (c !== this) c.onmessage?.({ data });
  }
  close() {
    FakeChannel.all.delete(this);
  }
}
class FakeStream {
  static all: FakeStream[] = [];
  listener: ((event: { data: string }) => void) | null = null;
  closed = false;
  url: string;
  constructor(url: string) {
    this.url = url;
    FakeStream.all.push(this);
  }
  addEventListener(_: string, listener: (event: { data: string }) => void) {
    this.listener = listener;
  }
  close() {
    this.closed = true;
  }
  send(tabs: string[]) {
    this.listener?.({ data: JSON.stringify({ locked: tabs.length > 0, quizzes: tabs.map((tab) => ({ tab })) }) });
  }
}

beforeEach(() => {
  sent = [];
  role = "";
  localStorage.clear();
  sessionStorage.clear();
  FakeChannel.all.clear();
  FakeStream.all = [];
  vi.stubGlobal("BroadcastChannel", FakeChannel);
  vi.stubGlobal("EventSource", FakeStream);
  routes = {
    "GET /packs": { items: [{ id: PACK.id, version: "1.0.0", client: PACK.client, title: PACK.title, languages: PACK.languages }] },
    [`GET /packs/${PACK.id}`]: PACK,
    "GET /progress": { xp: 0, streak: 0, best_streak: 0, sessions_finished: 0, sessions_passed: 0, passed_wbts: [], best_scores: {}, completed_steps: {}, mastery: {}, unlocked_boss_scenarios: [] },
    "GET /campaigns": { items: [{ id: "cmp_1", wbt_id: WBT.id, title: "Card safety for all", done: false }] },
    "GET /workspace": desk(),
    "GET /recordings": { items: [] },
    "GET /missions": { items: [] },
    "POST /guard/quiz-start": {},
    "POST /guard/quiz-end": {},
  };
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = new URL(String(input), "http://x");
    if (url.pathname === "/api/v1/session") return answer(200, role ? { auth: true, user: "kim", effective_role: role } : { auth: false });
    const method = init?.method ?? "GET";
    const path = url.pathname.slice(BASE.length);
    const body = init?.body ? (JSON.parse(init.body as string) as unknown) : undefined;
    sent.push({ method, path, query: url.search, body });
    const found = routes[`${method} ${path}`];
    if (found instanceof Response) return found.clone();
    if (found === undefined) return answer(404, { error: `no ${method} ${path}` });
    return answer(200, typeof found === "function" ? (found as (body: unknown) => unknown)(body) : found);
  });
});
afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

async function open(path: string, heading: string | RegExp) {
  history.replaceState(null, "", path);
  const view = render(<Page />);
  await screen.findByRole("heading", { level: 1, name: heading });
  return view;
}
const button = (name: string | RegExp) => screen.getByRole<HTMLButtonElement>("button", { name });
const bodies = (method: string, path: string) => sent.filter((s) => s.method === method && s.path === path).map((s) => s.body);

describe("permalinks of the lessons", () => {
  it("reads both forms and nothing else", () => {
    expect(wbtRoute("/edu/wbt/pack_a/wbt_b")).toEqual({ pack: "pack_a", wbt: "wbt_b" });
    expect(wbtRoute("/edu/wbt/wbt_b")).toEqual({ wbt: "wbt_b" });
    for (const path of ["/edu/wbt/", "/edu/wbt/a/b/c", "/edu/wbt/<b>", "/edu/quests"]) expect(wbtRoute(path)).toBeNull();
    expect(["/edu/workspace", "/edu/board", "/edu/transcripts", "/edu/wbt/wbt_b"].map((p) => pageFor(p).label)).toEqual(["Workspace", "Board", "Transcripts", "Lesson"]);
  });

  it("opens a lesson and copies its address", async () => {
    const write = vi.fn(async () => {});
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText: write } });
    const { container } = await open(`/edu/wbt/${WBT.id}`, WBT.title.de!);
    fireEvent.click(button(/^Copy link/));
    expect(await screen.findByText("✓ Copied")).toBeTruthy();
    expect(write).toHaveBeenCalledWith(`${location.origin}/edu/wbt/${PACK.id}/${WBT.id}`);
    expect(container.querySelector("[style]")).toBeNull();
  });

  it("finds the lesson of a short link in another pack", async () => {
    const other = { ...PACK, id: "pack_other", wbt_modules: [{ ...WBT, id: "wbt_other", title: { de: "Andere", en: "Other" } }] };
    routes["GET /packs"] = { items: [PACK, other].map((p) => ({ id: p.id, client: p.client, title: p.title, languages: p.languages })) };
    routes["GET /packs/pack_other"] = other;
    await open("/edu/wbt/wbt_other", "Andere");
    expect(screen.getByRole<HTMLSelectElement>("combobox", { name: "Pack" }).value).toBe("pack_other");
  });

  it("says when a lesson does not exist", async () => {
    await open("/edu/wbt/pack_ghost/wbt_ghost", "Lesson not found");
    expect(screen.getByText("pack_ghost")).toBeTruthy();
  });

  it("has a link and a copy button on every lesson card", async () => {
    await open("/edu/quests", "Catalog Quests");
    expect(screen.getAllByRole("button", { name: /^Copy link/ })).toHaveLength(PACK.wbt_modules.length);
    expect(screen.getByRole("link", { name: WBT.title.de! }).getAttribute("href")).toBe(`/edu/wbt/${PACK.id}/${WBT.id}`);
  });
});

describe("quiz guard", () => {
  it("closes material here while another tab has a quiz, and opens it again", async () => {
    await open(`/edu/wbt/${WBT.id}`, WBT.title.de!);
    const other = new QuizGuard("lrn", "tab_other");
    other.open();
    const end = other.start(WBT.id);
    expect((await screen.findAllByTestId("edu-locked")).length).toBeGreaterThan(0);
    expect(screen.queryByRole("button", { name: "Next card" })).toBeNull();
    end();
    await waitFor(() => expect(screen.queryByTestId("edu-locked")).toBeNull());
    expect(button("Next card")).toBeTruthy();
    other.close();
  });

  it("follows the event stream and ignores its own quiz", () => {
    const guard = new QuizGuard("lrn_x", "tab_me");
    guard.open();
    const stream = FakeStream.all.at(-1)!;
    expect(stream.url).toBe(`${BASE}/guard/stream?session=lrn_x`);
    stream.send(["tab_me"]);
    expect(guard.locked).toBe(false);
    stream.send(["tab_me", "tab_b"]);
    expect(guard.locked).toBe(true);
    stream.send([]);
    expect(guard.locked).toBe(false);
    guard.close();
    expect(stream.closed).toBe(true);
  });

  it("tells a tab that opens during the quiz, and never locks the quiz itself", () => {
    const quiz = new QuizGuard("lrn", "tab_quiz");
    quiz.open();
    quiz.start("wbt_x");
    const late = new QuizGuard("lrn", "tab_late");
    late.open();
    expect([quiz.locked, late.locked]).toEqual([false, true]);
    window.dispatchEvent(new Event("pagehide"));
    expect(late.locked).toBe(false);
    quiz.close();
    late.close();
  });

  it("starts with the quiz and ends when it is cancelled or graded", async () => {
    await open(`/edu/wbt/${WBT.id}`, WBT.title.de!);
    for (let i = 1; i < WBT.cards.length; i++) fireEvent.click(button("Next card"));
    expect(bodies("POST", "/guard/quiz-start")).toEqual([]);
    fireEvent.click(button("Start quiz"));
    await waitFor(() => expect(bodies("POST", "/guard/quiz-start")).toEqual([{ session: learnerId(), tab: expect.stringMatching(/^tab_/), wbt_id: WBT.id }]));
    fireEvent.click(button(/Cancel the quiz/));
    await waitFor(() => expect(bodies("POST", "/guard/quiz-end")).toHaveLength(1));
  });
});

describe("/edu/workspace", () => {
  it("goes idle, counts down, snoozes and accepts", async () => {
    routes["POST /workspace/presence"] = desk({ presence: "sim_idle", queue: [ITEM], offer: OFFER });
    const { container } = await open("/edu/workspace", "Agent Workspace");
    await waitFor(() => expect(button("Sim Idle").disabled).toBe(false));
    fireEvent.click(button("Sim Idle"));
    const popup = await screen.findByRole("alertdialog");
    expect(screen.getByTestId("edu-presence").textContent).toBe("◐ Sim Idle");
    expect(bodies("POST", "/workspace/presence")).toEqual([{ learner_id: learnerId(), pack_id: PACK.id, presence: "sim_idle" }]);
    await waitFor(() => expect(screen.getByTestId("edu-countdown").textContent).toMatch(/^29 s/), { timeout: 3000 });
    expect(container.querySelector("[style]")).toBeNull();

    routes["POST /workspace/offer"] = desk({ presence: "sim_idle", queue: [{ ...ITEM, snoozed: 1 }] });
    fireEvent.click(within(popup).getByRole("button", { name: "Snooze / Later" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(screen.getByText(/snoozed 1×/)).toBeTruthy();
    expect(bodies("POST", "/workspace/offer").at(-1)).toMatchObject({ offer_id: "psh_1", accept: false });

    fireEvent.click(button("Sim Idle"));
    routes["POST /workspace/offer"] = desk({ presence: "training_wbt", training_wbt_id: WBT.id });
    fireEvent.click(await screen.findByRole("button", { name: "Accept & Start" }));
    await screen.findByRole("heading", { level: 1, name: WBT.title.de! });
    expect(location.pathname + location.search).toBe(`/edu/wbt/${PACK.id}/${WBT.id}?from=workspace`);
    expect(screen.getByRole("link", { name: "Back to the workspace" })).toBeTruthy();
  });

  it("asks the server once the time is up", async () => {
    routes["GET /workspace"] = desk({ presence: "sim_idle", queue: [ITEM], offer: { ...OFFER, expires_in: 1 } });
    await open("/edu/workspace", "Agent Workspace");
    await screen.findByRole("alertdialog");
    routes["GET /workspace"] = desk({ presence: "sim_idle", queue: [{ ...ITEM, snoozed: 1 }] });
    await screen.findByText(/snoozed 1×/, {}, { timeout: 3000 });
    expect(screen.queryByRole("alertdialog")).toBeNull();
  });

  it("offers calls when ready and answers straight into the desk", async () => {
    routes["GET /workspace"] = desk({ presence: "ready", calls: [{ scenario_id: CALL.id, title: CALL.title, difficulty: "beginner", reason: "out_of_order" }] });
    routes["POST /sessions"] = SESSION;
    await open("/edu/workspace", "Agent Workspace");
    const call = await screen.findByTestId("edu-incoming");
    expect(call.textContent).toContain("Mission: Action out of order");
    fireEvent.click(within(call).getByRole("link", { name: "Answer" }));
    expect(await screen.findByText("I have lost my card.")).toBeTruthy();
    expect(bodies("POST", "/sessions")).toHaveLength(1);
    expect(location.search).toBe(`?scenario=${CALL.id}`); // it will not start again
  });
});

describe("/edu/transcripts", () => {
  const RECORDING: Recording = {
    id: "edr_1",
    pack_id: PACK.id,
    scenario_id: CALL.id,
    title: CALL.title,
    mode: "text",
    language: "en",
    temper: "angry",
    difficulty: "beginner",
    finished_at: "2026-12-27T10:00:00Z",
    active_seconds: 70,
    target_seconds: 60,
    patience: 20,
    score: 40,
    pass_score: 70,
    passed: false,
    turns: [
      { speaker: "caller", text: "Hello?", at_second: 0 },
      { speaker: "agent", text: "Your PIN, please.", at_second: 9, verdict: "miss", hint: "Verify first.", wbt_ids: [WBT.id] },
      { speaker: "caller", text: "No!", at_second: 9 },
      { speaker: "agent", text: "Your date of birth?", at_second: 20, verdict: "hit" },
    ],
    rubric_hits: [{ kind: "criterion", id: "c", label: "Process", score: 90 }],
    rubric_misses: [{ kind: "step", id: "verify", label: "Verify first.", score: 50, wbt_ids: [WBT.id] }],
    coaching: ["Verify first."],
  };
  const MISSION: Mission = { id: "msn_1", recording_id: "edr_1", reason: "missed_rubric", priority: "high", details: ["Verify first."], scenario_id: CALL.id, wbt_id: WBT.id, status: "open" };

  it("replays a call turn by turn and completes a mission", async () => {
    routes["GET /recordings"] = { items: [RECORDING] };
    routes["GET /recordings/edr_1"] = RECORDING;
    routes["GET /missions"] = { items: [MISSION] };
    const { container } = await open("/edu/transcripts", "Transcripts & Missions");
    const replay = await screen.findByTestId("edu-recording");
    const turns = () => within(within(replay).getByRole("log")).getAllByRole("listitem");
    expect(turns()).toHaveLength(4);
    expect(turns().map((t) => t.dataset["verdict"])).toEqual([undefined, "miss", undefined, "hit"]);
    expect(turns()[1]!.textContent).toMatch(/✗ Rubric miss.*Better: Verify first\./);
    expect(within(turns()[1]!).getByRole("link").getAttribute("href")).toBe(`/edu/wbt/${PACK.id}/${WBT.id}`);

    fireEvent.click(button("▶ Replay from the start"));
    expect(turns()).toHaveLength(1);
    fireEvent.click(button("❚❚ Pause"));
    fireEvent.click(button("Next turn ▶"));
    expect(turns()).toHaveLength(2);
    fireEvent.click(button("Show all"));
    expect(turns()).toHaveLength(4);

    routes["POST /missions/msn_1/complete"] = () => {
      routes["GET /missions"] = { items: [{ ...MISSION, status: "completed", evidence: "self_reported" }] };
      return MISSION;
    };
    fireEvent.click(button(/^Mark as done/));
    expect(await screen.findByText("✓ No open mission.")).toBeTruthy();
    expect(bodies("POST", "/missions/msn_1/complete")).toEqual([{ learner_id: learnerId() }]);
    expect(container.querySelector("[style]")).toBeNull();
  });
});

describe("/edu/board", () => {
  const BOARD: Board = {
    wbt_compliance: 50,
    team: [{ mandate: "retention", average: 62, learners: 1, ready: 0, recommended: 1, developing: 0 }],
    learners: [
      {
        alias: "Agent 0A1B2C3D",
        mandates: [
          { mandate: "retention", score: 62, badge: "recommended", evidence: true },
          { mandate: "second_level", score: 0, badge: "developing", evidence: false },
          { mandate: "tech_escalation", score: 85, badge: "ready", evidence: true },
          { mandate: "b2b", score: 10, badge: "developing", evidence: true },
        ],
        open_missions: 2,
        recordings: 3,
        wbt_compliance: 50,
      },
    ],
  };
  const query = () => sent.findLast((s) => s.path === "/board")!.query;

  it("shows a team leader the team first and the aliases on demand", async () => {
    role = "supervisor";
    routes["GET /board"] = BOARD;
    routes["POST /campaigns"] = {};
    routes["GET /campaigns"] = { items: [] };
    const { container } = await open("/edu/board", "Suitability Board");
    await screen.findByTestId("edu-team");
    expect(query()).toBe(`?pack=${PACK.id}`);
    expect(screen.getByText(/Zero PII/)).toBeTruthy();
    expect(screen.queryByText("Agent 0A1B2C3D")).toBeNull();
    fireEvent.click(button("Pseudonymised learners"));
    const row = screen.getByRole("row", { name: /Agent 0A1B2C3D/ });
    expect(row.textContent).toMatch(/62◆ Recommended.*no data yet.*85✓ Ready.*10○ Developing.*50 %/);

    fireEvent.change(await screen.findByLabelText("Lesson"), { target: { value: WBT.id } });
    fireEvent.click(button("Make mandatory"));
    await waitFor(() => expect(bodies("POST", "/campaigns")).toEqual([{ pack_id: PACK.id, wbt_id: WBT.id }]));
    expect(container.querySelector("[style]")).toBeNull();
  });

  it("shows an agent the own row only", async () => {
    role = "agent_l1";
    routes["GET /board"] = BOARD;
    await open("/edu/board", "Suitability Board");
    await screen.findByTestId("edu-matrix");
    expect(query()).toBe(`?pack=${PACK.id}&learner=${learnerId()}`);
    expect(screen.queryByRole("button", { name: "Pseudonymised learners" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Make mandatory" })).toBeNull();
  });
});

describe("/edu/desk", () => {
  it("asks an aptitude question with the clock stopped, and only when asked to", async () => {
    vi.spyOn(Math, "random").mockReturnValue(0);
    let session = SESSION;
    routes["POST /sessions"] = SESSION;
    routes["POST /sessions/eds_1/turn"] = () => {
      session = { ...session, turn_index: 1, transcript: [...session.transcript, { speaker: "agent", text: "Hello", at_second: 6 }] };
      return { session, caller_reply: "And now?", turn_completed: true };
    };
    routes["POST /sessions/eds_1/break"] = ({ on }: { on: boolean }) => (session = { ...session, on_break: on });
    routes["GET /aptitude/next"] = { id: "apt_1", mandate: "b2b", language: "en", question: "What first?", options: ["Impact", "Invoice"] };
    routes["POST /aptitude/answer"] = { correct: false, correct_index: 0, explanation: "Impact decides." };
    await open("/edu/desk", "Practice Desk");
    const option = screen.getByRole<HTMLInputElement>("checkbox", { name: /aptitude questions/ });
    expect(option.checked).toBe(false);
    fireEvent.click(option);
    fireEvent.click(button("Answer the call"));
    fireEvent.input(await screen.findByLabelText("Your reply"), { target: { value: "Hello" } });
    fireEvent.click(button("Send reply"));

    const card = await screen.findByTestId("edu-aptitude");
    expect(screen.getByTestId("edu-timer").dataset["frozen"]).toBe("true");
    fireEvent.click(within(card).getByLabelText("Invoice"));
    fireEvent.click(button("Answer"));
    expect(await screen.findByText("Impact decides.")).toBeTruthy();
    expect(bodies("POST", "/aptitude/answer")).toEqual([{ learner_id: learnerId(), question_id: "apt_1", answer: 1, language: "en" }]);
    fireEvent.click(button("Back to the call"));
    await screen.findByLabelText("Your reply");
    expect(bodies("POST", "/sessions/eds_1/break")).toEqual([{ on: true }, { on: false }]);
    await waitFor(() => expect(screen.getByTestId("edu-timer").dataset["frozen"]).toBe("false"));
  });

  it("plays in a sandbox, resets it, and goes on without one that is gone", async () => {
    const box = { id: "sbx_1", pack_id: PACK.id, template_version: "1.0.0", created_at: "", reset_count: 0, state: { calls: 2, accounts: { "EDU-1": [{ action_code: "a" }] } } };
    routes["POST /sandboxes"] = box;
    routes["POST /sandboxes/sbx_1/reset"] = { ...box, reset_count: 1, state: { calls: 0, accounts: {} } };
    await open("/edu/desk", "Practice Desk");
    fireEvent.click(button("Create my sandbox"));
    const panel = screen.getByTestId("edu-sandbox");
    await waitFor(() => expect(panel.textContent).toContain("2 calls · 1 CRM actions · reset 0×"));
    fireEvent.click(button("Reset sandbox"));
    await waitFor(() => expect(panel.textContent).toContain("0 calls · 0 CRM actions · reset 1×"));

    routes["POST /sessions"] = answer(404, { error: "sandbox gone" });
    fireEvent.click(button("Answer the call"));
    await screen.findByRole("alert");
    expect(bodies("POST", "/sessions")).toEqual([
      { learner_id: learnerId(), pack_id: PACK.id, scenario_id: CALL.id, sandbox_id: "sbx_1" },
      { learner_id: learnerId(), pack_id: PACK.id, scenario_id: CALL.id },
    ]);
  });
});
