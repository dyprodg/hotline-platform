import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { FakeAudioContext, FakeSocket, fakeVoice } from "../../test/fake-voice.ts";
import type { CustomerOverview } from "../api/crm.ts";
import { scriptFor, SEED_BIRTH_DATES } from "./callers.ts";
import { Page as VoicePage } from "./index.tsx";

const OVERVIEW = {
  customer: {
    id: "C-1007",
    name: "Luca Beispiel",
    segment: "private",
    language: "it",
    city: "Lugano",
    postal_code: "6900",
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

const person = (id: string, name: string, city: string, postal_code: string) => ({ ...OVERVIEW.customer, id, name, city, postal_code });
const CUSTOMERS = [
  person("C-1001", "Anna Muster", "Bern", "3011"),
  person("C-1002", "Jonas Keller", "Zürich", "8004"),
  OVERVIEW.customer,
  person("C-1008", "Nora Steiner", "Luzern", "6003"),
  person("C-1012", "Muster Schreinerei GmbH", "Fribourg", "1700"),
  person("C-1031", "Flurina Beispiel", "Chur", "7000"),
];
const overviewOf = (id: string) => ({ ...OVERVIEW, customer: CUSTOMERS.find((c) => c.id === id)! });

const VERIFIED_TURN = {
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
};

/** Answer of POST /api/v1/voice/signed-url; a test may replace it. */
let grant: object;
let crmDown = false;
let turn: object;
const GRANTED = { mode: "live_elevenlabs", allowed: true, signed_url: "wss://api.elevenlabs.io/x", max_call_secs: 600 };

class FakeEvents {
  static last: FakeEvents;
  listener: ((message: { data: string }) => void) | undefined;
  constructor() {
    FakeEvents.last = this;
  }
  addEventListener(_type: string, listener: (message: { data: string }) => void) {
    this.listener = listener;
  }
  close() {}
  emit(event: object) {
    act(() => this.listener?.({ data: JSON.stringify({ seq: ++seq, ts: "", edge: "ai_l1->mcp", severity: "normal", ...event }) }));
  }
}
let seq = 0;

let calls: { method: string; url: string; body?: unknown }[] = [];

beforeEach(() => {
  calls = [];
  grant = GRANTED;
  crmDown = false;
  turn = VERIFIED_TURN;
  vi.stubGlobal("EventSource", FakeEvents);
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, url, body });

    if (url === "/api/v1/voice/signed-url") {
      return new Response(JSON.stringify(grant), { status: 200 });
    }
    if (url.endsWith("/voice/simulate-turn")) {
      return new Response(JSON.stringify(turn), { status: 200 });
    }
    if (url.includes("/customers?") && !crmDown) return new Response(JSON.stringify({ items: CUSTOMERS }), { status: 200 });
    const id = /\/customers\/(C-\d+)$/.exec(url)?.[1];
    if (id) return new Response(JSON.stringify(overviewOf(id)), { status: 200 });
    if (url.endsWith("/finops/calls/simulated")) {
      return new Response(JSON.stringify({ id: "CALL-9010", source: "simulated" }), { status: 201 });
    }
    return new Response(JSON.stringify({ error: "not found", code: "not_found" }), { status: 404 });
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const sheet = () => screen.getByTestId("voice-cheat-sheet");
const c360 = () => screen.getByTestId("voice-customer-360");
const picker = () => screen.getByLabelText("Call as…") as HTMLSelectElement;
const button = (name: string | RegExp) => screen.getByRole("button", { name }) as HTMLButtonElement;
const start = () => fireEvent.click(button(/Start Live Call/));
const prompts = () => within(screen.getByLabelText("Quick caller prompts")).queryAllByRole("button").map((b) => b.textContent);
const signedURLs = () => calls.filter((c) => c.url === "/api/v1/voice/signed-url");
const LUCA_REPLY = "My postcode is 6900 and my date of birth is 1985-10-04";

/** Renders the page with Luca as the caller, his notes loaded. */
async function open() {
  const view = render(<VoicePage />);
  await within(sheet()).findByText("6900");
  return view;
}

describe("Live AI Voice Studio (/voice)", () => {
  it("handles the warm transfer, syncs Customer 360 and logs FinOps, without asking for a live call", async () => {
    await open();
    expect(screen.getByTestId("voice-cost-ticker").textContent).toContain("CHF 0.000");

    start();
    expect(screen.getByTestId("voice-mode-banner").textContent).toContain("Zero-Cost Interactive Simulator");
    fireEvent.click(button(LUCA_REPLY));
    expect(await screen.findByTestId("warm-transfer-banner")).toBeTruthy();
    expect(screen.getByTestId("voice-tool-verify_customer_identity")).toBeTruthy();
    expect(screen.getByTestId("voice-tool-request_change")).toBeTruthy();

    await waitFor(() => expect(within(c360()).getByText("Luca Beispiel · C-1007")).toBeTruthy());
    expect(within(c360()).getByText("VER-VOICE-0001")).toBeTruthy();
    expect(within(c360()).getByText("L2-0004")).toBeTruthy();

    fireEvent.click(button(/End Call/));
    expect(await screen.findByTestId("voice-booked-note")).toBeTruthy();
    expect(calls.some((c) => c.url.endsWith("/finops/calls/simulated"))).toBe(true);
    expect(signedURLs()).toHaveLength(0);
  });
});

describe("Call as…", () => {
  it("offers the showcase callers first, then everybody else, and an anonymous caller", async () => {
    await open();
    expect(picker().value).toBe("C-1007");
    const names = (group: string) => within(screen.getByRole("group", { name: group })).getAllByRole("option").map((o) => (o as HTMLOptionElement).value);
    expect(names("Showcase callers")).toEqual(["C-1007", "C-1012", "C-1001", "C-1008"]);
    expect(names("All CRM customers")).toEqual(["C-1002", "C-1031"]);
    expect(screen.getByRole("option", { name: /anonymous/ })).toBeTruthy();
  });

  it("adapts the quick prompts to the caller", async () => {
    await open();
    expect(prompts()[0]).toMatch(/Luca Beispiel.*router/);
    expect(prompts()[1]).toBe(LUCA_REPLY);

    fireEvent.change(picker(), { target: { value: "C-1012" } });
    await waitFor(() => expect(prompts()[0]).toMatch(/Muster Schreinerei GmbH.*CHF 180/));
    expect(prompts()[1]).toBe("My postcode is 1700 and my date of birth is 1968-06-15");
    expect(prompts().join()).not.toContain("6900");

    fireEvent.change(picker(), { target: { value: "" } });
    await waitFor(() => expect(prompts()[0]).toMatch(/internet has been down/));
    expect(prompts().join()).not.toContain("My postcode");
    expect(sheet().textContent).toContain("You call without a name");
  });

  it("says when a date of birth is unknown instead of making one up", async () => {
    await open();
    fireEvent.change(picker(), { target: { value: "C-1031" } });
    await within(sheet()).findByText("Not shown by the CRM");
    expect(within(sheet()).queryByRole("button", { name: "Copy verification reply" })).toBeNull();
  });

  it("still takes an anonymous call when the CRM list cannot be loaded", async () => {
    crmDown = true;
    render(<VoicePage />);
    expect(await within(sheet()).findByRole("alert")).toBeTruthy();
    start();
    expect(button("Hi, my internet has been down since this morning").disabled).toBe(false);
  });

  it("rings about what is wrong with a caller outside the storyline", () => {
    const of = (change: object) => scriptFor({ ...overviewOf("C-1002"), ...change } as unknown as CustomerOverview).opening;
    expect(of({})).toContain("internet keeps dropping");
    expect(of({ devices: [{ kind: "tv_box", status: "degraded" }] })).toContain("TV box");
    expect(of({ devices: [], invoices: [{ status: "overdue" }] })).toContain("bill");
    expect(of({ devices: [{ kind: "router", status: "deprovisioned" }] })).toContain("bundle");
  });

  it("knows the dates of birth of the seed", () => {
    const seed = readFileSync(join(process.cwd(), "../internal/telco/seed.go"), "utf8");
    const dates = [...seed.matchAll(/\{id: "(C-\d+)".*?birth: "([\d-]+)"/g)].map((m) => [m[1], m[2]]);
    expect(dates.length).toBeGreaterThan(20);
    expect(SEED_BIRTH_DATES).toEqual(Object.fromEntries(dates));
  });
});

describe("Caller Cheat-Sheet", () => {
  it("shows the private notes while Customer 360 stays empty", async () => {
    await open();
    expect(within(sheet()).getByRole("heading").textContent).toBe("Caller Cheat-Sheet (only you see this)");
    for (const text of ["Luca Beispiel", "C-1007", "6900", "1985-10-04", "Fiber 1G", "HelvetiaBox 7", "CHF 123.00"]) expect(sheet().textContent).toContain(text);
    expect(sheet().contains(c360()) || c360().contains(sheet())).toBe(false);
    expect(c360().textContent).toContain("Waiting for customer identification");
    expect(c360().textContent).not.toContain("Luca");
  });

  it("keeps Customer 360 empty when the caller is named but not verified", async () => {
    turn = { ...VERIFIED_TURN, reply: "Please tell me your postcode.", transferred_to_l2: false, agent_level: "l1", verification_id: undefined, tool_calls: [] };
    await open();
    expect((within(sheet()).getByRole("button", { name: "Send opening line" }) as HTMLButtonElement).disabled).toBe(true);
    start();
    fireEvent.click(within(sheet()).getByRole("button", { name: "Send opening line" }));
    await screen.findByText("Please tell me your postcode.");
    expect(calls.find((c) => c.url.endsWith("/simulate-turn"))?.body).toMatchObject({ message: expect.stringContaining("I'm Luca Beispiel") });
    // The server is told nothing about the chosen identity.
    expect(calls.find((c) => c.url.endsWith("/simulate-turn"))?.body).not.toHaveProperty("customer_id");
    expect(c360().textContent).toContain("Waiting for customer identification");
    expect(c360().textContent).not.toContain("HelvetiaBox");
  });

  it("copies the verification reply, or shows it without a clipboard", async () => {
    const write = vi.fn(async (_text: string) => {});
    vi.stubGlobal("navigator", { userAgent: "test", clipboard: { writeText: write } });
    await open();
    fireEvent.click(button("Copy verification reply"));
    expect(await within(sheet()).findByText("Copied")).toBeTruthy();
    expect(write).toHaveBeenCalledWith(LUCA_REPLY);
    write.mockRejectedValueOnce(new Error("no"));
    fireEvent.click(button("Copy verification reply"));
    expect(await within(sheet()).findByText(LUCA_REPLY)).toBeTruthy();
  });
});

describe("Live voice on /voice", () => {
  async function live() {
    const media = fakeVoice();
    const view = await open();
    fireEvent.click(button("Live Voice (Audio)"));
    start();
    await waitFor(() => expect(FakeSocket.last).toBeTruthy());
    const socket = FakeSocket.last!;
    await act(async () => socket.accept());
    await waitFor(() => expect(button("Mute")).toBeTruthy());
    return { ...media, ...view, socket, ctx: FakeAudioContext.last! };
  }
  const state = () => screen.getByTestId("voice-live").getAttribute("data-state");
  const say = (socket: FakeSocket, message: object) => act(() => socket.message(message));

  it("speaks with the chosen tier without telling it who calls", async () => {
    const { socket, ctx } = await live();
    expect(signedURLs().map((c) => c.body)).toEqual([{ agent: "l1" }]);
    expect(socket.sent).toEqual([{ type: "conversation_initiation_client_data", dynamic_variables: {} }]);
    expect(screen.getByTestId("voice-transcript").textContent).not.toContain("Grüezi"); // the real Nina greets
    expect(button("Alexander · Voice AI L2").disabled).toBe(true);
    expect(picker().disabled).toBe(true);

    act(() => ctx.capture(0.5));
    expect(socket.chunks).toHaveLength(1);
    expect(state()).toBe("hearing");

    say(socket, { type: "agent_response", agent_response_event: { agent_response: "Grüezi, how can I help?", event_id: 1 } });
    say(socket, { type: "audio", audio_event: { audio_base_64: btoa("\0\0".repeat(1600)), event_id: 1 } });
    expect(state()).toBe("speaking");
    say(socket, { type: "interruption", interruption_event: { event_id: 2 } });
    expect(ctx.sources[0]!.stopped).toBe(true);
    say(socket, { type: "agent_response_correction", agent_response_correction_event: { corrected_agent_response: "Grüezi, how" } });
    say(socket, { type: "user_transcript", user_transcription_event: { user_transcript: "My router is down" } });
    const lines = within(screen.getByTestId("voice-transcript")).getAllByRole("listitem").map((l) => l.textContent);
    expect(lines).toEqual(["Nina Berg · Voice AI L1Grüezi, how", "Caller (You)My router is down"]);
  });

  it("mutes, and takes typed lines without running the simulator as well", async () => {
    const { socket, ctx } = await live();
    fireEvent.click(button("Mute"));
    expect(state()).toBe("muted");
    act(() => ctx.capture(0.5));
    expect(socket.chunks).toHaveLength(0);
    fireEvent.click(button("Unmute"));

    fireEvent.click(button(LUCA_REPLY));
    expect(socket.of("user_message")).toEqual([{ type: "user_message", text: LUCA_REPLY }]);
    expect(screen.getByTestId("voice-transcript").textContent).toContain(LUCA_REPLY);
    expect(calls.some((c) => c.url.endsWith("/simulate-turn"))).toBe(false);
  });

  it("opens Customer 360 once the CRM reports that the voice AI verified this caller", async () => {
    await live();
    const waiting = () => expect(c360().textContent).toContain("Waiting for customer identification");
    const verified = { kind: "identity.verified", actor: "ai-voice-l1", customer_id: "C-1007" };
    FakeEvents.last.emit({ ...verified, kind: "customer.viewed" });
    FakeEvents.last.emit({ ...verified, severity: "anomaly" }); // a failed attempt
    FakeEvents.last.emit({ ...verified, actor: "lea-l1" });
    FakeEvents.last.emit({ ...verified, customer_id: "C-1002" }); // somebody else's call
    await act(async () => {});
    waiting();
    FakeEvents.last.emit(verified);
    expect(await within(c360()).findByText("Luca Beispiel · C-1007")).toBeTruthy();
    expect(within(c360()).getByText("Verified")).toBeTruthy();

    const reads = () => calls.filter((c) => c.url.endsWith("/customers/C-1007")).length;
    const before = reads();
    FakeEvents.last.emit({ kind: "customer.viewed", actor: "ai-voice-l1", customer_id: "C-1007" }); // our own read causes one
    expect(reads()).toBe(before);
    FakeEvents.last.emit({ kind: "device.action", actor: "ai-voice-l1", customer_id: "C-1007" });
    expect(reads()).toBe(before + 1);
  });

  it.each(["hang up", "unmount"])("releases microphone, socket and audio on %s", async (how) => {
    const { socket, ctx, track, unmount } = await live();
    if (how === "unmount") unmount();
    else fireEvent.click(button("Hang Up"));
    expect([track.stopped, socket.closed, ctx.state]).toEqual([true, true, "closed"]);
    // The webhook books live calls; a simulated one would count twice.
    expect(calls.some((c) => c.url.endsWith("/finops/calls/simulated"))).toBe(false);
  });

  it("can be cancelled while it connects", async () => {
    const { track } = fakeVoice();
    await open();
    fireEvent.click(button("Live Voice (Audio)"));
    start();
    await waitFor(() => expect(FakeSocket.last).toBeTruthy());
    fireEvent.click(button("Hang Up"));
    await act(async () => {});
    expect(track.stopped).toBe(true);
    expect(screen.queryByTestId("voice-mode-banner")).toBeNull();
    expect(button("Live Voice (Audio)").getAttribute("aria-pressed")).toBe("true");
  });

  it("says why the call ended when the other side hangs up", async () => {
    const { socket } = await live();
    act(() => socket.drop());
    expect(screen.getByTestId("voice-mode-banner").textContent).toContain("The voice AI has ended the call.");
    expect(button(/Start Live Call/)).toBeTruthy();
  });

  it.each([
    ["the budget guard blocks", {}, { mode: "simulated", allowed: false, reason: "daily_cap_reached" }, /FinOps.*daily_cap_reached/, 1],
    ["ElevenLabs is unavailable", {}, { mode: "simulated", allowed: false, reason: "elevenlabs_unavailable" }, /ElevenLabs cannot be reached/, 1],
    ["no key is mounted", {}, { mode: "simulated", allowed: true, reason: "no key" }, /not set up/, 1],
    ["the microphone is denied", { micError: "NotAllowedError" }, GRANTED, /may not use the microphone/, 0],
  ] as const)("goes on in Text / Sim when %s", async (_why, media, answer, message, asked) => {
    grant = answer;
    fakeVoice(media);
    await open();
    fireEvent.click(button("Live Voice (Audio)"));
    start();
    await waitFor(() => expect(screen.getByTestId("voice-mode-banner").textContent).toMatch(message));
    expect(screen.getByTestId("voice-mode-banner").textContent).toContain("Zero-Cost Interactive Simulator");
    expect(signedURLs()).toHaveLength(asked);
    expect(FakeSocket.last).toBeUndefined();
    expect(button("Text / Sim (0 CHF)").getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(button(LUCA_REPLY));
    expect(await screen.findByTestId("warm-transfer-banner")).toBeTruthy();
  });
});
