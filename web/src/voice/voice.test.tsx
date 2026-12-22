import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Page as VoicePage } from "./index.tsx";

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
  open_cases: [{ id: "L2-0004", customer_id: "C-1007", kind: "optical_dispatch", status: "pending_l2", summary: "Optical technician visit", requested_by: "ai-voice-l1", requested_at: "2026-12-21T10:01:00+01:00", due_at: "2026-12-22T10:01:00+01:00", evidence: [], trace: [] }],
  invoices: [{ id: "R-2026-12-1007", customer_id: "C-1007", period: "2026-12", amount_rappen: 12300, status: "open", due_date: "2026-12-31" }],
};

let calls: { method: string; url: string; body?: unknown }[] = [];

beforeEach(() => {
  calls = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, url, body });

    if (url === "/api/v1/voice/signed-url") {
      return new Response(
        JSON.stringify({
          mode: "simulated",
          allowed: true,
          reason: "ElevenLabs API key not mounted; running zero-cost interactive simulator",
          agent_id: "agent_3501maez09pzfnkbzdp0rganpv8g",
          gate: {
            allowed: true,
            reason: "ok",
            message: "Live voice is available: CHF 2.00 left.",
            fallback_mode: "none",
            daily_cap_rappen: 200,
            daily_spent_rappen: 0,
            daily_remaining_rappen: 200,
            monthly_cap_rappen: 500,
            monthly_spent_rappen: 0,
            monthly_remaining_rappen: 500,
            max_daily_live_calls: 10,
            live_calls_today: 0,
            live_calls_remaining: 10,
            max_call_secs: 1500,
            checked_at: "2026-12-21T10:00:00+01:00",
          },
        }),
        { status: 200 },
      );
    }
    if (url.endsWith("/voice/simulate-turn")) {
      return new Response(
        JSON.stringify({
          reply: "Diagnostics found OPTICAL_LOW_RX. I opened L2-0004 and am warmly transferring you to Alexander (L2).",
          speaker: "Nina Berg · Voice AI L1",
          agent_level: "l2",
          transferred_to_l2: true,
          latency_ms: 412,
          input_tokens: 1850,
          output_tokens: 46,
          detected_customer_id: "C-1007",
          verification_id: "VER-VOICE-0001",
          tool_calls: [
            {
              tool: "verify_customer_identity",
              request: { customer_id: "C-1007", postal_code: "6900", birth_date: "1985-10-04" },
              response: { outcome: "ok", verification_id: "VER-VOICE-0001" },
              outcome: "ok",
              trace: [{ rule: "identity.match", limit: 1, requested: 1, unit: "bool", result: "allow" }],
            },
            {
              tool: "request_change",
              request: { customer_id: "C-1007", kind: "optical_dispatch" },
              response: { outcome: "escalated", case_id: "L2-0004" },
              outcome: "escalated",
              trace: [{ rule: "change.human_only", limit: 0, requested: 1, unit: "bool", result: "escalate" }],
            },
          ],
        }),
        { status: 200 },
      );
    }
    if (url.endsWith("/customers/C-1007")) {
      return new Response(JSON.stringify(OVERVIEW), { status: 200 });
    }
    if (url.endsWith("/finops/calls/simulated")) {
      return new Response(JSON.stringify({ id: "CALL-9010", source: "simulated" }), { status: 201 });
    }
    return new Response(JSON.stringify({ error: "not found", code: "not_found" }), { status: 404 });
  });
});

afterEach(() => {
  cleanup();
});

describe("Live AI Voice Studio (/voice)", () => {
  it("starts in zero-cost mode, handles Nina L1 -> Alexander L2 warm transfer, syncs Customer 360, and logs FinOps on end", async () => {
    render(<VoicePage />);

    // Live header cost ticker starts at CHF 0.000.
    expect(screen.getByTestId("voice-cost-ticker").textContent).toContain("CHF 0.000");

    // Start Live Call -> checks /api/v1/voice/signed-url.
    fireEvent.click(screen.getByRole("button", { name: /Start Live Call/ }));
    expect(await screen.findByTestId("voice-mode-banner")).toBeTruthy();
    expect(screen.getByTestId("voice-mode-banner").textContent).toContain("Zero-Cost Interactive Simulator");

    // Send caller prompt -> Nina executes MCP tools, warm-transfers to Alexander L2, syncs Customer 360.
    fireEvent.click(screen.getByRole("button", { name: "My postcode is 6900 and birth date 1985-10-04" }));
    expect(await screen.findByTestId("warm-transfer-banner")).toBeTruthy();
    expect(screen.getByTestId("voice-tool-verify_customer_identity")).toBeTruthy();
    expect(screen.getByTestId("voice-tool-request_change")).toBeTruthy();

    const c360 = screen.getByTestId("voice-customer-360");
    await waitFor(() => expect(within(c360).getByText("Luca Beispiel · C-1007")).toBeTruthy());
    expect(within(c360).getByText("VER-VOICE-0001")).toBeTruthy();
    expect(within(c360).getByText("L2-0004")).toBeTruthy();

    // End call -> automatically posts simulated telemetry to /finops/calls/simulated.
    fireEvent.click(screen.getByRole("button", { name: /End Call/ }));
    expect(await screen.findByTestId("voice-booked-note")).toBeTruthy();
    expect(calls.some((c) => c.url.endsWith("/finops/calls/simulated"))).toBe(true);
  });

  it("falls back to Zero-Cost Simulator cleanly when the FinOps circuit breaker is tripped", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      new Response(
        JSON.stringify({
          mode: "simulated",
          allowed: false,
          reason: "daily_cap_reached",
          agent_id: "agent_3501maez09pzfnkbzdp0rganpv8g",
        }),
        { status: 200 },
      ),
    );
    render(<VoicePage />);
    fireEvent.click(screen.getByRole("button", { name: /Start Live Call/ }));
    const banner = await screen.findByTestId("voice-mode-banner");
    expect(banner.textContent).toContain("Zero-Cost Interactive Simulator");
    expect(banner.textContent).toContain("daily_cap_reached");
  });
});
