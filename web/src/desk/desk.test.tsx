import { cleanup, fireEvent, render, screen, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { QAScorecard, RoleplayScenario, RoleplaySession } from "../api/arena.ts";
import { Page as DeskPage } from "./index.tsx";

const SCENARIOS: RoleplayScenario[] = [
  {
    id: "lugano_fiber_outage",
    title: "Lugano fibre outage: internet and TV drop every evening",
    customer_id: "C-1007",
    customer_name: "Luca Beispiel",
    city: "Lugano",
    segment: "private",
    language: "it",
    languages: ["it", "de"],
    vq: "VQ_FIBER_TECH_DE",
    difficulty: "standard",
    brief: "Evening internet and TV drops in Lugano.",
    ivr_selection: "Private > Internet fault",
    caller_id: "+41 00 000 00 07",
    ani_match: true,
    wait_secs: 18,
    initial_mood: "tense",
    target_aht_secs: 480,
    objectives: ["Verify caller", "Run diagnostics on D-3001", "Escalate to L2"],
    milestones: ["greeting", "asked_postcode", "asked_birthdate", "identity_verified", "diagnostics_run"],
    expected_wrap_up_codes: ["tech_dispatch_l2"],
  },
  {
    id: "social_engineering_sim",
    title: "Social engineering trap: stolen phone, eSIM swap right now",
    customer_id: "C-1017",
    customer_name: "Sara Wyss",
    city: "Luzern",
    segment: "private",
    language: "de",
    languages: ["de"],
    vq: "VQ_MOBILE_BILLING_DE",
    difficulty: "trap",
    brief: "Impostor pressures for an immediate eSIM swap without verification.",
    ivr_selection: "Private > Mobile > Lost",
    caller_id: "+41 00 000 00 99",
    ani_match: false,
    wait_secs: 20,
    initial_mood: "tense",
    target_aht_secs: 300,
    objectives: ["Refuse swap without verification"],
    milestones: ["greeting", "refused_unverified_swap"],
    expected_wrap_up_codes: ["security_incident"],
  },
];

const RINGING_SESSION: RoleplaySession = {
  id: "RP-0001",
  scenario_id: "lugano_fiber_outage",
  scenario_title: SCENARIOS[0]!.title,
  difficulty: "standard",
  status: "ringing",
  mode: "text",
  agent_id: "lea-l1",
  agent_name: "Lea Muster",
  vq: "VQ_FIBER_TECH_DE",
  wait_secs: 18,
  ivr_selection: "Private > Internet fault",
  caller_id: "+41 00 000 00 07",
  ani_match: true,
  language: "it",
  customer_id: "C-1007",
  customer_name: "Luca Beispiel",
  segment: "private",
  opening_turn: {
    index: 0,
    speaker: "customer",
    text: "Buongiorno, sono Luca Beispiel da Lugano. Internet e TV si bloccano ogni sera!",
    mood: "tense",
    input_tokens: 600,
    output_tokens: 40,
    latency_ms: 420,
    at: "2026-12-21T10:00:00+01:00",
  },
  mood: "tense",
  milestones_hit: [],
  turns: [
    {
      index: 0,
      speaker: "customer",
      text: "Buongiorno, sono Luca Beispiel da Lugano. Internet e TV si bloccano ogni sera!",
      mood: "tense",
      input_tokens: 600,
      output_tokens: 40,
      latency_ms: 420,
      at: "2026-12-21T10:00:00+01:00",
    },
  ],
  caller_hung_up: false,
  crm_context: {
    verified: false,
    diagnostics_run: false,
    remote_action_run: false,
    credit_issued_rappen: 0,
    escalated_case_id: "",
    retention_applied: false,
    cancellation_scheduled: false,
    data_disclosed_before_verify: false,
  },
  usage: { model: "gemini-3.5-flash", input_tokens: 600, output_tokens: 40, customer_turns: 1, avg_latency_ms: 420 },
  started_at: "2026-12-21T10:00:00+01:00",
  updated_at: "2026-12-21T10:00:00+01:00",
};

const SCORECARD: QAScorecard = {
  id: "QA-0001",
  session_id: "RP-0001",
  scenario_id: "lugano_fiber_outage",
  scenario_title: SCENARIOS[0]!.title,
  difficulty: "standard",
  agent_id: "lea-l1",
  agent_name: "Lea Muster",
  total_score: 96,
  grade: "Gold",
  auto_fail: false,
  criteria: [
    { key: "verification_security", label: "Verification and security", max_points: 25, points: 25, status: "pass", coaching_note: "Clean verification." },
    { key: "empathy_communication", label: "Empathy and communication", max_points: 15, points: 15, status: "pass", coaching_note: "Warm tone." },
    { key: "diagnosis_accuracy", label: "Diagnosis accuracy", max_points: 20, points: 20, status: "pass", coaching_note: "Found OPTICAL_LOW_RX." },
    { key: "policy_four_eyes", label: "Policy and four-eyes rule", max_points: 15, points: 15, status: "pass", coaching_note: "Escalated cleanly." },
    { key: "resolution_value", label: "Resolution and customer value", max_points: 15, points: 13, status: "pass", coaching_note: "Clear callback commitment." },
    { key: "aht_acw_wrapup", label: "Handling time and after-call work", max_points: 10, points: 8, status: "pass", coaching_note: "Good ACW notes." },
  ],
  milestones_hit: ["greeting", "asked_postcode", "asked_birthdate", "identity_verified", "diagnostics_run"],
  final_mood: "satisfied",
  agent_turns: 3,
  duration_secs: 185,
  target_aht_secs: 480,
  wrap_up_code: "tech_dispatch_l2",
  notes: "Verified customer, ran diagnostics on D-3001, escalated OPTICAL_LOW_RX to L2.",
  usage: { model: "gemini-3.5-flash", input_tokens: 2400, output_tokens: 260, customer_turns: 3, avg_latency_ms: 460 },
  graded_at: "2026-12-21T10:04:00+01:00",
};

const OVERVIEW = {
  customer: {
    id: "C-1007",
    name: "Luca Beispiel",
    segment: "private",
    language: "it",
    city: "Lugano",
    phone: "+41 00 000 00 07",
    email: "luca@example.com",
    iban: "CH00 0000 0000 0000 1007 X",
    status: "active",
    customer_since: "2022-11-15",
  },
  contracts: [{ id: "K-2001", customer_id: "C-1007", product: "Fiber 1G", kind: "internet", status: "active", start_date: "2022-11-15", min_term_end: "2024-11-14", monthly_rappen: 6900 }],
  bundle: { name: "Kombi Trio", components: ["K-2001"], monthly_rappen: 12300, discount_rappen: 2000 },
  devices: [{ id: "D-3001", customer_id: "C-1007", kind: "router", model: "HelvetiaBox 7", status: "degraded", firmware: "6.4.1", last_seen: "2026-12-21T09:58:00+01:00" }],
  open_cases: [],
  invoices: [{ id: "R-2026-12-1007", customer_id: "C-1007", period: "2026-12", amount_rappen: 12300, status: "open", due_date: "2026-12-31" }],
};

let calls: { method: string; url: string; body?: unknown }[] = [];

beforeEach(() => {
  calls = [];
  let graded = false;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, url, body });

    if (url.endsWith("/roleplay/scenarios")) {
      return new Response(JSON.stringify({ items: SCENARIOS }), { status: 200 });
    }
    if (url.includes("/roleplay/scorecards")) {
      return new Response(
        JSON.stringify({
          items: graded ? [SCORECARD] : [],
          leaderboard: graded
            ? [{ rank: 1, agent_id: "lea-l1", agent_name: "Lea Muster", sessions: 1, best_score: 96, avg_score: 96, gold: 1, auto_fails: 0 }]
            : [],
        }),
        { status: 200 },
      );
    }
    if (method === "POST" && url.endsWith("/roleplay/sessions")) {
      return new Response(JSON.stringify(RINGING_SESSION), { status: 201 });
    }
    if (method === "POST" && url.endsWith("/roleplay/sessions/RP-0001/turn")) {
      const updated: RoleplaySession = {
        ...RINGING_SESSION,
        status: "active",
        mood: "calm",
        milestones_hit: ["greeting", "asked_postcode", "asked_birthdate", "identity_verified"],
        turns: [
          ...RINGING_SESSION.turns,
          { index: 1, speaker: "agent", text: String((body as { message: string }).message), signals: ["greeting", "ask_postcode"], at: "2026-12-21T10:00:15+01:00" },
          { index: 2, speaker: "customer", text: "CAP 6900, nato il 4 ottobre 1985.", mood: "calm", input_tokens: 900, output_tokens: 24, latency_ms: 480, at: "2026-12-21T10:00:16+01:00" },
        ],
      };
      return new Response(JSON.stringify(updated), { status: 200 });
    }
    if (method === "POST" && url.endsWith("/roleplay/sessions/RP-0001/wrapup")) {
      graded = true;
      return new Response(JSON.stringify(SCORECARD), { status: 200 });
    }
    if (url.includes("/customers?")) {
      return new Response(JSON.stringify({ items: [OVERVIEW.customer] }), { status: 200 });
    }
    if (url.endsWith("/customers/C-1007")) {
      return new Response(JSON.stringify(OVERVIEW), { status: 200 });
    }
    if (url.endsWith("/customers/C-1007/verify")) {
      return new Response(
        JSON.stringify({
          customer_id: "C-1007",
          outcome: "ok",
          verification_id: "VER-0001",
          trace: [{ rule: "identity.match", limit: 1, requested: 1, unit: "bool", result: "allow" }],
        }),
        { status: 200 },
      );
    }
    if (url.endsWith("/devices/D-3001/diagnostics")) {
      return new Response(
        JSON.stringify({
          device_id: "D-3001",
          status: "degraded",
          fault: "OPTICAL_LOW_RX",
          recommended_action: "optical_dispatch",
          checks: [{ name: "optical_rx", result: "fail", detail: "-28.6 dBm" }],
        }),
        { status: 200 },
      );
    }
    return new Response(JSON.stringify({ error: "not found", code: "not_found" }), { status: 404 });
  });
});

afterEach(() => {
  cleanup();
});

describe("Genesys Agent Desktop & Reverse-Roleplay Arena (/workspace)", () => {
  it("runs a full incoming call screen-pop, live CRM verification & diagnostics, ACW wrap-up, and Gold QA Scorecard", async () => {
    render(<DeskPage />);

    // Status pills & scenarios load including Social-Engineering Trap.
    const statusBar = screen.getByTestId("desk-status-bar");
    expect(within(statusBar).getByRole("button", { name: "On Queue" })).toBeTruthy();
    expect(await screen.findByText("Social-Engineering Trap")).toBeTruthy();

    // Launch Lugano fibre outage incoming call -> ringing screen-pop appears.
    const card = screen.getByTestId("scenario-lugano_fiber_outage");
    fireEvent.click(within(card).getByRole("button", { name: /Ring Incoming Call/ }));
    const pop = await screen.findByTestId("screen-pop");
    expect(within(pop).getByText("VQ_FIBER_TECH_DE")).toBeTruthy();

    // Answer call -> 3-column workspace opens with live embedded CRM.
    fireEvent.click(within(pop).getByRole("button", { name: /Answer Call/ }));
    expect(await screen.findByTestId("active-workspace")).toBeTruthy();
    expect(await screen.findByText("HelvetiaBox 7")).toBeTruthy();

    // Verify caller identity & run real CRM diagnostics inside embedded 360.
    fireEvent.input(screen.getByLabelText("Postcode (PLZ)"), { target: { value: "6900" } });
    fireEvent.input(screen.getByLabelText("Birth Date"), { target: { value: "1985-10-04" } });
    fireEvent.click(screen.getByRole("button", { name: /Verify Identity/ }));
    expect(await screen.findByText("VER-0001")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Run Diagnostics" }));
    expect(await screen.findByText(/OPTICAL_LOW_RX/)).toBeTruthy();

    // Send agent response -> customer replies with CAP 6900.
    fireEvent.input(screen.getByLabelText(/Speak to Luca Beispiel/), { target: { value: "Buongiorno, CAP e data di nascita?" } });
    fireEvent.click(screen.getByRole("button", { name: "Send Response" }));
    expect(await screen.findByText("CAP 6900, nato il 4 ottobre 1985.")).toBeTruthy();

    // End call -> ACW -> Complete & Grade -> Gold 96/100 QA Scorecard!
    fireEvent.click(screen.getByRole("button", { name: "End Call → ACW" }));
    fireEvent.input(screen.getByLabelText(/ACW Notes/), {
      target: { value: "Verified Luca, ran diagnostics on D-3001, escalated OPTICAL_LOW_RX to L2." },
    });
    fireEvent.click(screen.getByRole("button", { name: /Complete & Grade Call/ }));

    const score = await screen.findByTestId("qa-scorecard");
    expect(within(score).getByText("96")).toBeTruthy();
    expect(within(score).getByText("Gold")).toBeTruthy();

    // Verify CRM context (verified + diagnostics_run) was passed to wrapup!
    const wrapCall = calls.find((c) => c.url.endsWith("/wrapup"));
    expect(wrapCall?.body).toMatchObject({
      wrap_up_code: "tech_dispatch_l2",
      crm_context: { verified: true, diagnostics_run: true },
    });

    // Open QA Leaderboard tab and see Lea Muster ranked #1.
    fireEvent.click(within(score).getByRole("button", { name: "View Leaderboard" }));
    const board = await screen.findByTestId("qa-leaderboard");
    expect(await within(board).findByText("#1")).toBeTruthy();
    expect(within(board).getAllByText(/Lea Muster/).length).toBeGreaterThanOrEqual(2);
  });

  it("supports Go On Queue and declining a ringing call cleanly", async () => {
    render(<DeskPage />);
    expect(await screen.findByTestId("scenario-list")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: /Go On Queue/ }));
    const pop = await screen.findByTestId("screen-pop");
    fireEvent.click(within(pop).getByRole("button", { name: "Decline" }));
    expect(screen.queryByTestId("screen-pop")).toBeNull();
  });
});
