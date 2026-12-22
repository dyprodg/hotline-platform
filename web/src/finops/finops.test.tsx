import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { CallCostRecord, CostBreakdown, FinOpsSummary } from "../api/arena.ts";
import { Page as FinOpsPage } from "./index.tsx";

function makeSummary(voiceEnabled: boolean): FinOpsSummary {
  return {
    pricing: {
      plan_name: "ElevenLabs Creator",
      included_monthly_minutes: 275,
      voice_overage_micro_usd_per_min: 80_000,
      credits_per_minute: 364,
      burst_enabled: false,
      burst_multiplier_milli: 2000,
      silence_threshold_secs: 10,
      silence_discount_percent: 95,
      usd_to_chf_milli: 880,
      human_agent_rappen_per_min: 145,
      default_model: "gemini-3.5-flash",
      llm_models: {
        "gemini-3.5-flash": { input_micro_usd_per_mtok: 150_000, output_micro_usd_per_mtok: 600_000 },
        "claude-sonnet-4": { input_micro_usd_per_mtok: 3_000_000, output_micro_usd_per_mtok: 15_000_000 },
      },
    },
    budget: {
      daily_cap_rappen: 200,
      monthly_cap_rappen: 500,
      max_daily_live_calls: 10,
      voice_enabled: voiceEnabled,
      auto_fallback_text: true,
    },
    gate: {
      allowed: voiceEnabled,
      reason: voiceEnabled ? "ok" : "voice_disabled",
      message: voiceEnabled
        ? "Live voice is available: CHF 2.00 left."
        : "Live voice is switched off. The call continues as a zero-cost text simulation.",
      fallback_mode: voiceEnabled ? "none" : "text",
      daily_cap_rappen: 200,
      daily_spent_rappen: 0,
      daily_remaining_rappen: 200,
      monthly_cap_rappen: 500,
      monthly_spent_rappen: 0,
      monthly_remaining_rappen: 500,
      max_daily_live_calls: 10,
      live_calls_today: 0,
      live_calls_remaining: 10,
      max_call_secs: voiceEnabled ? 1500 : 0,
      checked_at: "2026-12-21T10:00:00+01:00",
    },
    total_calls: 8,
    total_duration_secs: 2077,
    voice_micro_chf: 2_280_000,
    llm_micro_chf: 450_000,
    total_micro_chf: 2_730_000,
    total_rappen: 273,
    silence_savings_micro_chf: 185_000,
    avg_cost_per_call_micro_chf: 341_250,
    avg_cost_per_min_micro_chf: 78_864,
    human_baseline_rappen: 5020,
    savings_vs_human_rappen: 4747,
    savings_percent: 95,
    deflected_calls: 5,
    deflection_rate_percent: 63,
    deflection_savings_rappen: 3100,
    evaluated_calls: 8,
    avg_evaluation_score: 88,
    live_minutes_this_month: 0,
    included_minutes_remaining: 275,
    by_source: [{ source: "demo_seed", calls: 8, duration_secs: 2077, total_micro_chf: 2_730_000, total_rappen: 273 }],
    by_model: [
      { model: "gemini-3.5-flash", calls: 5, input_tokens: 120_000, output_tokens: 9_000, llm_micro_chf: 20_000, total_micro_chf: 1_200_000 },
      { model: "claude-sonnet-4", calls: 3, input_tokens: 108_000, output_tokens: 7_600, llm_micro_chf: 430_000, total_micro_chf: 1_530_000 },
    ],
    generated_at: "2026-12-21T10:00:00+01:00",
  };
}

const DEMO_CALL: CallCostRecord = {
  id: "CALL-9001",
  source: "demo_seed",
  conversation_id: "demo-conv-0001",
  agent_id: "ai-voice-l1",
  scenario_id: "lugano_fiber_outage",
  customer_id: "C-1007",
  label: "Fibre outage Lugano: diagnosis and technician dispatch",
  model: "gemini-3.5-flash",
  started_at: "2026-12-21T08:00:00+01:00",
  recorded_at: "2026-12-21T08:00:00+01:00",
  input_tokens: 41_200,
  output_tokens: 2_950,
  cost: {
    duration_secs: 312,
    active_secs: 298,
    billable_silence_secs: 14,
    silence_savings_micro_chf: 15_600,
    voice_micro_chf: 350_000,
    llm_micro_chf: 7_000,
    total_micro_chf: 357_000,
    total_rappen: 36,
    elevenlabs_credits: 1812,
    human_baseline_rappen: 754,
    savings_vs_human_rappen: 718,
    model: "gemini-3.5-flash",
    burst_applied: false,
  },
  billed_credits: 0,
  counts_against_budget: false,
  deflected: true,
  call_successful: "success",
  evaluation: [{ criterion: "identity_verified", result: "success", rationale: "Verified before data access." }],
  evaluation_score: 100,
  data_collected: { customer_id: "C-1007" },
  transcript_turns: 22,
  summary: "OPTICAL_LOW_RX diagnosed and escalated to L2.",
};

const ESTIMATE: CostBreakdown = {
  duration_secs: 210,
  active_secs: 185,
  billable_silence_secs: 25,
  silence_savings_micro_chf: 27_867,
  voice_micro_chf: 218_533,
  llm_micro_chf: 4_330,
  total_micro_chf: 222_863,
  total_rappen: 22,
  elevenlabs_credits: 1130,
  human_baseline_rappen: 508,
  savings_vs_human_rappen: 486,
  model: "gemini-3.5-flash",
  burst_applied: false,
};

let requests: { method: string; url: string; body?: unknown }[] = [];

beforeEach(() => {
  requests = [];
  let voiceEnabled = true;
  let ledger: CallCostRecord[] = [DEMO_CALL];

  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    requests.push({ method, url, body });

    if (url.endsWith("/finops/summary")) {
      return new Response(JSON.stringify(makeSummary(voiceEnabled)), { status: 200 });
    }
    if (url.includes("/finops/calls?")) {
      return new Response(JSON.stringify({ items: ledger }), { status: 200 });
    }
    if (url.endsWith("/finops/estimate")) {
      return new Response(JSON.stringify(ESTIMATE), { status: 200 });
    }
    if (method === "PATCH" && url.endsWith("/finops/budget")) {
      voiceEnabled = Boolean((body as { voice_enabled: boolean }).voice_enabled);
      return new Response(JSON.stringify({ ...makeSummary(voiceEnabled).budget }), { status: 200 });
    }
    if (method === "PATCH" && url.endsWith("/finops/pricing")) {
      return new Response(JSON.stringify(makeSummary(voiceEnabled).pricing), { status: 200 });
    }
    if (method === "POST" && url.endsWith("/finops/webhook/simulate")) {
      const sim: CallCostRecord = {
        ...DEMO_CALL,
        id: "CALL-9009",
        source: "simulated",
        conversation_id: "sim-9009",
        label: "Webhook simulator: post_call_transcription (Nina L1)",
      };
      ledger = [sim, ...ledger];
      return new Response(JSON.stringify(sim), { status: 201 });
    }
    return new Response(JSON.stringify({ error: "not found", code: "not_found" }), { status: 404 });
  });
});

afterEach(() => {
  cleanup();
});

describe("AI FinOps & Budget Circuit Breaker Center (/finops)", () => {
  it("shows KPIs & ARMED badge, trips circuit breaker, edits pricing, inspects ledger, and simulates post-call webhook", async () => {
    render(<FinOpsPage />);

    expect(await screen.findByTestId("circuit-breaker-badge")).toBeTruthy();
    expect(screen.getByTestId("circuit-breaker-badge").textContent).toContain("ARMED · OPEN");
    expect(await screen.findByTestId("estimate-result")).toBeTruthy();

    // Expand ledger call row to inspect evaluation criteria & data collection.
    const ledger = screen.getByTestId("finops-ledger");
    fireEvent.click(within(ledger).getByRole("button", { name: "Inspect" }));
    expect(await screen.findByTestId("ledger-detail-CALL-9001")).toBeTruthy();
    expect(screen.getByText(/OPTICAL_LOW_RX diagnosed/)).toBeTruthy();

    // Trip the hard budget circuit breaker.
    const budgetForm = screen.getByTestId("budget-form");
    fireEvent.click(within(budgetForm).getByLabelText(/Live ElevenLabs Voice Enabled/));
    fireEvent.click(within(budgetForm).getByRole("button", { name: "Save Circuit Breaker" }));
    await waitFor(() => expect(screen.getByTestId("circuit-breaker-badge").textContent).toContain("TRIPPED · TEXT FALLBACK"));

    // Save pricing table.
    const pricingForm = screen.getByTestId("pricing-form");
    fireEvent.click(within(pricingForm).getByRole("button", { name: "Save Pricing Table" }));
    await waitFor(() => expect(requests.some((r) => r.method === "PATCH" && r.url.endsWith("/finops/pricing"))).toBe(true));

    // Simulate post-call webhook -> adds simulated record with CHF 0 live spend.
    fireEvent.click(screen.getByRole("button", { name: /Simulate ElevenLabs Post-Call Webhook/ }));
    await waitFor(() => expect(screen.getByTestId("finops-notice").textContent).toContain("CALL-9009"));
    expect(await screen.findByText("sim-9009")).toBeTruthy();
  });

  it("recalculates What-If cost when adjusting sliders and changing model", async () => {
    render(<FinOpsPage />);
    expect(await screen.findByTestId("estimate-result")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("LLM Model"), { target: { value: "claude-sonnet-4" } });
    fireEvent.input(screen.getByLabelText("Call Duration"), { target: { value: "360" } });
    await waitFor(() =>
      expect(
        requests.some(
          (r) =>
            r.url.endsWith("/finops/estimate") &&
            (r.body as { model?: string; duration_secs?: number })?.model === "claude-sonnet-4" &&
            (r.body as { duration_secs?: number })?.duration_secs === 360,
        ),
      ).toBe(true),
    );
  });
});
