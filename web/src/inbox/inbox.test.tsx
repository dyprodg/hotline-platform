import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { type CustomerOverview, setPersona } from "../api/crm.ts";
import type { AutoResolvePreview, InboxStats, Ticket } from "../api/inbox.ts";
import { confidenceStep, modeLabel } from "./autoresolve.tsx";
import { formatTicketSLA, Page as InboxPage } from "./index.tsx";

const NOW_ISO = "2026-12-21T10:00:00+01:00";

const SAMPLE_STATS: InboxStats = {
  total: 3,
  open: 2,
  by_status: { new: 1, assigned: 1, waiting_customer: 0, escalated_l2: 0, resolved: 1 },
  by_channel: { email: 1, app_chat: 1, web_form: 1, registered_letter: 0 },
  by_category: { billing: 1, technical: 1, general: 1 },
  by_priority: { vip: 1, high: 0, normal: 2 },
  by_language: { fr: 1, it: 1, en: 1 },
  sla_breached: 1,
  sla_at_risk: 1,
  avg_confidence: 91,
  unassigned_backlog: 1,
  generated_at: NOW_ISO,
};

const TICKET_VIP_FR: Ticket = {
  id: "TKT-4002",
  customer_id: "C-1012",
  customer_name: "Muster Schreinerei GmbH",
  segment: "business",
  channel: "email",
  language: "fr",
  subject: "Facture R-2026-11-1012: CHF 180.00 facturés à double",
  category: "billing",
  priority: "vip",
  vq: "VQ_WRITTEN_INBOX",
  assigned_agent: "",
  status: "new",
  sla_target_hours: 4,
  sla_due_at: "2026-12-21T10:40:00+01:00",
  created_at: "2026-12-21T06:40:00+01:00",
  updated_at: "2026-12-21T06:40:00+01:00",
  linked_case_id: "",
  messages: [
    {
      id: "TKT-4002-M1",
      sender: "customer",
      author_name: "Muster Schreinerei GmbH",
      body: "Sur notre facture R-2026-11-1012, CHF 180.00 ont été facturés à double!",
      created_at: "2026-12-21T06:40:00+01:00",
    },
  ],
  triage: {
    detected_intent: "duplicate_charge",
    detected_language: "fr",
    sentiment: "angry",
    confidence: 94,
    extracted_refs: ["C-1012", "R-2026-11-1012", "1700"],
    summary: "Billing (duplicate_charge) from Muster Schreinerei GmbH via email, written in fr, tone angry.",
    suggested_reply: "Madame, Monsieur,\n\nNous avons transmis la facture R-2026-11-1012 au niveau 2.\n\nMeilleures salutations",
    suggested_action: {
      kind: "credit_draft",
      label: "Draft credit of CHF 23.50",
      params: { customer_id: "C-1012", invoice_id: "R-2026-11-1012", amount_rappen: "2350" },
    },
    category: "billing",
  },
};

const TICKET_TECH_IT: Ticket = {
  id: "TKT-4003",
  customer_id: "C-1007",
  customer_name: "Luca Beispiel",
  segment: "private",
  channel: "app_chat",
  language: "it",
  subject: "Fibra e TV si interrompono ogni sera",
  category: "technical",
  priority: "normal",
  vq: "VQ_WRITTEN_INBOX",
  assigned_agent: "lea-l1",
  status: "assigned",
  sla_target_hours: 24,
  sla_due_at: "2026-12-22T09:35:00+01:00",
  created_at: "2026-12-21T09:35:00+01:00",
  updated_at: "2026-12-21T09:40:00+01:00",
  linked_case_id: "",
  messages: [
    {
      id: "TKT-4003-M1",
      sender: "customer",
      author_name: "Luca Beispiel",
      body: "Buongiorno, ogni sera la fibra si blocca a Lugano 6900.",
      created_at: "2026-12-21T09:35:00+01:00",
    },
    {
      id: "TKT-4003-M2",
      sender: "internal_note",
      author_name: "Lea Muster",
      body: "Optical RX looks weak on HelvetiaBox 7.",
      created_at: "2026-12-21T09:40:00+01:00",
    },
  ],
  triage: {
    detected_intent: "internet_outage",
    detected_language: "it",
    sentiment: "frustrated",
    confidence: 89,
    extracted_refs: ["K-2001", "6900"],
    summary: "Technical (internet_outage) from Luca Beispiel via app_chat, written in it, tone frustrated.",
    suggested_reply: "Buongiorno Luca Beispiel,\n\nAbbiamo avviato una diagnostica remota del router.\n\nCordiali saluti",
    suggested_action: {
      kind: "run_diagnostics",
      label: "Run remote diagnostics",
      params: { customer_id: "C-1007", device: "router" },
    },
    category: "technical",
  },
};

const MINI_OVERVIEW: CustomerOverview = {
  customer: {
    id: "C-1007",
    name: "Luca Beispiel",
    segment: "private",
    language: "it",
    city: "Lugano",
    phone: "+41 00 000 00 07",
    email: "luca@example.invalid",
    iban: "CH00 **** 0007",
    status: "active",
    customer_since: "2022-11-15",
  },
  bundle: {
    name: "Kombi Trio",
    components: ["K-2001", "K-2002"],
    monthly_rappen: 12300,
    discount_rappen: 2000,
  },
  contracts: [
    {
      id: "K-2001",
      customer_id: "C-1007",
      product: "Fiber 1G",
      kind: "internet",
      status: "active",
      start_date: "2022-11-15",
      min_term_end: "2027-01-31",
      monthly_rappen: 6900,
    },
  ],
  devices: [
    {
      id: "D-3001",
      customer_id: "C-1007",
      kind: "router",
      model: "HelvetiaBox 7",
      status: "degraded",
      firmware: "7.2.1",
      last_seen: NOW_ISO,
    },
  ],
  invoices: [
    {
      id: "R-2026-12-1007",
      customer_id: "C-1007",
      period: "2026-12",
      amount_rappen: 12300,
      status: "open",
      due_date: "2026-12-31",
    },
  ],
  open_cases: [],
};

const AR_PREVIEW: AutoResolvePreview = {
  id: "ARP-000001",
  ticket_id: "TKT-4003",
  customer_id: "C-1007",
  segment: "private",
  tier: "private",
  tier_label: "Privat CHF 20",
  tier_cap_rappen: 2000,
  temper: "calm_standard",
  mode: "simulated",
  model: "",
  gate_reason: "llm_no_key",
  gate_message: "No Gemini key is mounted: zero-cost deterministic analyzer.",
  cost_micro_chf: 0,
  summary: "Technical · internet outage from Luca Beispiel (Privat CHF 20), tone frustrated, IT.",
  intent: "internet_outage",
  category: "technical",
  sentiment: "frustrated",
  language: "it",
  confidence: 87,
  min_confidence: 85,
  risk: "medium",
  verdict: "auto_resolve_l1",
  action: "credit_and_resolve",
  requested_credit_rappen: 1500,
  proposed_credit_rappen: 1500,
  proposed_reply: "Buongiorno Luca Beispiel\n\nCome gesto di cortesia le accreditiamo CHF 15.00.",
  reasons: ["service outage"],
  status: "pending",
  created_at: NOW_ISO,
  expires_at: NOW_ISO,
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

let calls: { method: string; url: string; body: unknown }[] = [];

beforeEach(() => {
  calls = [];
  setPersona("lea-l1");
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, url, body });

    if (method === "GET" && url === "/api/v1/crm/agents") {
      return json({
        items: [
          { id: "lea-l1", name: "Lea Muster", role: "level_1_agent", kind: "human", suspended: false, policy: {} },
          { id: "marco-l2", name: "Marco Beispiel", role: "level_2_specialist", kind: "human", suspended: false, policy: {} },
        ],
      });
    }
    if (method === "GET" && url.startsWith("/api/v1/crm/tickets/stats")) {
      return json(SAMPLE_STATS);
    }
    if (method === "GET" && url.startsWith("/api/v1/crm/tickets")) {
      return json({ items: [TICKET_TECH_IT, TICKET_VIP_FR], stats: SAMPLE_STATS });
    }
    if (method === "GET" && url.startsWith("/api/v1/crm/customers/")) {
      return json(MINI_OVERVIEW);
    }
    if (method === "POST" && url.endsWith("/reply")) {
      const req = body as { body: string; internal_note?: boolean; status?: Ticket["status"] };
      return json({
        ...TICKET_TECH_IT,
        status: req.status ?? TICKET_TECH_IT.status,
        messages: [
          ...TICKET_TECH_IT.messages,
          {
            id: "TKT-4003-M3",
            sender: req.internal_note ? "internal_note" : "agent",
            author_name: "Lea Muster",
            body: req.body,
            created_at: NOW_ISO,
          },
        ],
      });
    }
    if (method === "POST" && url.endsWith("/assign")) {
      return json({ ...TICKET_VIP_FR, assigned_agent: "lea-l1", status: "assigned" });
    }
    if (method === "POST" && url.endsWith("/diagnostics")) {
      return json({
        device_id: "D-3001",
        status: "degraded",
        fault: "OPTICAL_LOW_RX",
        recommended_action: "optical_dispatch",
        checks: [{ name: "optical_signal", result: "fail", detail: "Receive level -29.4 dBm" }],
      });
    }
    if (method === "POST" && url === "/api/v1/crm/tickets/generate") {
      return json({
        items: [{ ...TICKET_VIP_FR, id: "TKT-4099", subject: "Generated ticket" }],
        stats: { ...SAMPLE_STATS, total: 6, open: 5 },
      });
    }
    if (method === "POST" && url.endsWith("/auto-resolve/preview")) {
      return json(AR_PREVIEW);
    }
    if (method === "POST" && url.endsWith("/auto-resolve/decision")) {
      const req = body as { decision: "accept" | "deny"; reason?: string };
      const accepted = req.decision === "accept";
      return json({
        preview: {
          ...AR_PREVIEW,
          status: accepted ? "accepted" : "denied",
          decided_by: "lea-l1",
          decision_reason: req.reason ?? "",
          audit_seq: 42,
          audit_hash: "abcdef0123456789",
        },
        ticket: { ...TICKET_TECH_IT, status: accepted ? "resolved" : TICKET_TECH_IT.status },
        audit: { seq: 42, ts: NOW_ISO, actor: "lea-l1", kind: "inbox.auto_resolve_decided", hash: "abcdef0123456789", prev: "" },
      });
    }
    return json({ error: "not found", code: "not_found" }, 404);
  });
});

afterEach(() => {
  cleanup();
  sessionStorage.clear();
  history.replaceState(null, "", "/");
});

describe("formatTicketSLA", () => {
  it("reports remaining time, at-risk, breached and paused states", () => {
    const base = Date.parse("2026-12-21T10:00:00Z");
    expect(formatTicketSLA({ status: "new", sla_due_at: "2026-12-21T18:00:00Z", sla_target_hours: 24 }, base)).toEqual({
      label: "8h 00m left",
      state: "ok",
    });
    expect(formatTicketSLA({ status: "new", sla_due_at: "2026-12-21T10:45:00Z", sla_target_hours: 4 }, base)).toEqual({
      label: "45m 00s left",
      state: "risk",
    });
    expect(formatTicketSLA({ status: "assigned", sla_due_at: "2026-12-21T09:00:00Z", sla_target_hours: 4 }, base)).toEqual({
      label: "SLA Breached · 1h 00m",
      state: "breached",
    });
    expect(formatTicketSLA({ status: "resolved", sla_due_at: "2026-12-21T09:00:00Z", sla_target_hours: 4 }, base)).toEqual({
      label: "Resolved",
      state: "paused",
    });
  });
});

describe("Written Inbox (/inbox)", () => {
  it("renders KPIs, queue, conversation thread, AI triage and Mini Customer 360", async () => {
    render(<InboxPage />);
    await waitFor(() => expect(screen.getByTestId("kpi-unassigned").textContent).toBe("1"));
    expect(screen.getByTestId("kpi-confidence").textContent).toContain("91%");
    expect(await screen.findByText("Optical RX looks weak on HelvetiaBox 7.")).toBeTruthy();
    const mini = await screen.findByTestId("mini-360");
    expect(await within(mini).findByText("Kombi Trio")).toBeTruthy();
    expect(within(mini).getByText("HelvetiaBox 7")).toBeTruthy();
  });

  it("inserts the AI multilingual draft and resolves the ticket", async () => {
    render(<InboxPage />);
    await screen.findByTestId("ticket-thread");
    fireEvent.click(screen.getByTestId("insert-ai-draft"));
    const textarea = screen.getByLabelText("Reply to customer") as HTMLTextAreaElement;
    expect(textarea.value).toContain("Buongiorno Luca Beispiel");

    fireEvent.click(screen.getByRole("button", { name: "Send Reply & Resolve" }));
    await waitFor(() => expect(calls.some((c) => c.url.endsWith("/TKT-4003/reply"))).toBe(true));
    const replyCall = calls.find((c) => c.url.endsWith("/TKT-4003/reply"));
    expect(replyCall?.body).toMatchObject({ internal_note: false, status: "resolved" });
  });

  it("runs 1-click suggested diagnostics and generates an incoming batch", async () => {
    render(<InboxPage />);
    const mini = await screen.findByTestId("mini-360");
    await within(mini).findByText("HelvetiaBox 7");

    fireEvent.click(screen.getByTestId("suggested-action"));
    expect(await screen.findByTestId("action-outcome")).toBeTruthy();
    expect(screen.getByTestId("action-outcome").textContent).toContain("OPTICAL_LOW_RX");
    expect(calls.some((c) => c.url === "/api/v1/crm/customers/C-1007/devices/D-3001/diagnostics")).toBe(true);

    fireEvent.click(screen.getByTestId("generate-batch"));
    await waitFor(() => expect(calls.some((c) => c.url === "/api/v1/crm/tickets/generate")).toBe(true));
    await waitFor(() =>
      expect(screen.getByTestId("inbox-toast").textContent).toContain("Generated 1 incoming multilingual"),
    );
  });

  it("saves yellow internal notes and executes 1-click credit draft action", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ method, url, body });
      if (method === "GET" && url === "/api/v1/crm/agents") return json({ items: [] });
      if (method === "GET" && url.startsWith("/api/v1/crm/tickets/stats")) return json(SAMPLE_STATS);
      if (method === "GET" && url.startsWith("/api/v1/crm/tickets")) {
        return json({ items: [TICKET_VIP_FR], stats: SAMPLE_STATS });
      }
      if (method === "GET" && url.startsWith("/api/v1/crm/customers/")) return json(MINI_OVERVIEW);
      if (method === "POST" && url === "/api/v1/crm/changes") {
        return json({ id: "CHG-000101", customer_id: "C-1012", kind: "credit", outcome: "draft", summary: "Credit", trace: [] });
      }
      if (method === "POST" && url.endsWith("/reply")) {
        return json({
          ...TICKET_VIP_FR,
          messages: [
            ...TICKET_VIP_FR.messages,
            { id: "TKT-4002-M2", sender: "internal_note", author_name: "Lea Muster", body: (body as { body: string }).body, created_at: NOW_ISO },
          ],
        });
      }
      return json({ error: "not found", code: "not_found" }, 404);
    });

    render(<InboxPage />);
    await screen.findByTestId("ticket-thread");

    fireEvent.click(screen.getByRole("button", { name: "Internal Note" }));
    fireEvent.input(screen.getByLabelText("Internal note"), { target: { value: "Verified duplicate line item." } });
    fireEvent.click(screen.getByRole("button", { name: "Add Internal Note" }));
    await waitFor(() => expect(calls.some((c) => c.url.endsWith("/TKT-4002/reply"))).toBe(true));
    expect(calls.find((c) => c.url.endsWith("/TKT-4002/reply"))?.body).toEqual({
      body: "Verified duplicate line item.",
      internal_note: true,
    });

    fireEvent.click(screen.getByTestId("suggested-action"));
    await waitFor(() => expect(screen.getByTestId("action-outcome").textContent).toContain("CHG-000101"));
    expect(calls.find((c) => c.url === "/api/v1/crm/changes")?.body).toMatchObject({
      customer_id: "C-1012",
      kind: "credit",
      amount_rappen: 2350,
      target: "R-2026-11-1012",
    });
  });

  it("filters tickets by sentiment and supports deep link selection + Assign to me", async () => {
    history.replaceState(null, "", "/inbox?ticket=TKT-4002");
    render(<InboxPage />);
    expect(await screen.findByRole("heading", { name: /Facture R-2026-11-1012/ })).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Assign to me" }));
    await waitFor(() => expect(calls.some((c) => c.url.endsWith("/TKT-4002/assign"))).toBe(true));

    fireEvent.change(screen.getByLabelText("Sentiment"), { target: { value: "angry" } });
    const list = screen.getByTestId("ticket-list");
    expect(within(list).getByTestId("ticket-row-TKT-4002")).toBeTruthy();
    expect(within(list).queryByTestId("ticket-row-TKT-4003")).toBeNull();
  });

  it("previews an L1 auto-resolve decision and accepts it", async () => {
    render(<InboxPage />);
    const card = await screen.findByTestId("auto-resolve-card");
    // No preview (and no LLM spend) before the agent asks for one.
    expect(calls.some((c) => c.url.includes("/auto-resolve/"))).toBe(false);
    fireEvent.click(within(card).getByTestId("ar-analyze"));
    expect(await within(card).findByTestId("ar-tier")).toBeTruthy();
    expect(within(card).getByTestId("ar-tier").textContent).toBe("Privat CHF 20");
    expect(within(card).getByTestId("ar-mode").textContent).toBe("Simulated · 0 CHF");
    expect(within(card).getByTestId("ar-confidence").textContent).toBe("87%");
    expect(within(card).getByTestId("ar-credit").textContent).toContain("15.00");
    expect(within(card).getByTestId("ar-reply").textContent).toContain("gesto di cortesia");
    expect(card.querySelector(".ar-meter-fill.ar-w-85.ar-meter-ok")).toBeTruthy();
    expect(card.querySelector("[style]")).toBeNull();

    fireEvent.click(within(card).getByTestId("ar-accept"));
    await waitFor(() => expect(within(card).getByTestId("ar-outcome").textContent).toContain("audit #42"));
    expect(calls.find((c) => c.url.endsWith("/TKT-4003/auto-resolve/decision"))?.body).toEqual({
      decision: "accept",
      preview_id: "ARP-000001",
    });
  });

  it("denies an auto-resolve preview only with a reason", async () => {
    render(<InboxPage />);
    const card = await screen.findByTestId("auto-resolve-card");
    fireEvent.click(within(card).getByTestId("ar-analyze"));
    fireEvent.click(await within(card).findByTestId("ar-deny"));
    const confirm = within(card).getByTestId("ar-deny-confirm") as HTMLButtonElement;
    expect(confirm.disabled).toBe(true);
    fireEvent.input(within(card).getByTestId("ar-reason"), { target: { value: "Needs a technician first" } });
    expect(confirm.disabled).toBe(false);
    fireEvent.click(confirm);
    await waitFor(() => expect(within(card).getByTestId("ar-outcome").textContent).toContain("Denied"));
    expect(calls.find((c) => c.url.endsWith("/auto-resolve/decision"))?.body).toEqual({
      decision: "deny",
      reason: "Needs a technician first",
      preview_id: "ARP-000001",
    });
  });
});

describe("auto-resolve helpers", () => {
  it("steps the confidence bar and labels the mode", () => {
    expect(confidenceStep(87)).toBe(85);
    expect(confidenceStep(88)).toBe(90);
    expect(confidenceStep(-4)).toBe(0);
    expect(confidenceStep(140)).toBe(100);
    expect(confidenceStep(Number.NaN)).toBe(0);
    expect(modeLabel({ mode: "simulated" })).toBe("Simulated · 0 CHF");
    expect(modeLabel({ mode: "live_llm" })).toBe("Live LLM");
  });
});
