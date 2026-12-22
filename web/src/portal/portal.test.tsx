import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { Customer, CustomerOverview } from "../api/crm.ts";
import type { PortalCustomerBundle, Ticket } from "../api/inbox.ts";
import { checkSwissFiber, Page as PortalPage } from "./index.tsx";

const CUSTOMERS: Customer[] = [
  {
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
  {
    id: "C-1013",
    name: "Céline Baumann",
    segment: "private",
    language: "de",
    city: "Zug",
    phone: "+41 00 000 00 13",
    email: "celine@example.invalid",
    iban: "CH00 **** 0013",
    status: "active",
    customer_since: "2022-05-01",
  },
];

const OVERVIEW_1007: CustomerOverview = {
  customer: CUSTOMERS[0] as Customer,
  bundle: { name: "Kombi Trio", components: ["K-2001", "K-2002"], monthly_rappen: 12300, discount_rappen: 2000 },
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
      last_seen: "2026-12-21T10:00:00+01:00",
    },
    {
      id: "D-3002",
      customer_id: "C-1007",
      kind: "tv_box",
      model: "HelvetiaTV 4K",
      status: "online",
      firmware: "4.0.9",
      last_seen: "2026-12-21T10:00:00+01:00",
    },
  ],
  invoices: [
    {
      id: "R-2026-12-1007",
      customer_id: "C-1007",
      period: "2026-12",
      amount_rappen: 12300,
      status: "overdue",
      due_date: "2026-12-15",
    },
  ],
  open_cases: [],
};

const CREATED_TICKET: Ticket = {
  id: "TKT-4050",
  customer_id: "C-1007",
  customer_name: "Luca Beispiel",
  segment: "private",
  channel: "web_form",
  language: "it",
  subject: "Contestazione fattura R-2026-12-1007 (CHF 123.00)",
  category: "billing",
  priority: "normal",
  vq: "VQ_WRITTEN_INBOX",
  assigned_agent: "",
  status: "new",
  sla_target_hours: 24,
  sla_due_at: "2026-12-22T10:00:00+01:00",
  created_at: "2026-12-21T10:00:00+01:00",
  updated_at: "2026-12-21T10:00:00+01:00",
  linked_case_id: "",
  messages: [],
  triage: {
    detected_intent: "disputed_charge",
    detected_language: "it",
    sentiment: "neutral",
    confidence: 92,
    extracted_refs: ["R-2026-12-1007"],
    summary: "Billing dispute",
    suggested_reply: "Buongiorno...",
    suggested_action: { kind: "credit_draft", label: "Draft credit", params: {} },
    category: "billing",
  },
};

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

let calls: { method: string; url: string; body: unknown }[] = [];

beforeEach(() => {
  calls = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, url, body });

    if (method === "GET" && url.startsWith("/api/v1/crm/customers?")) {
      return json({ items: CUSTOMERS });
    }
    if (method === "GET" && url.startsWith("/api/v1/crm/portal/customers/")) {
      const id = url.split("/").pop();
      const cust = CUSTOMERS.find((c) => c.id === id) ?? (CUSTOMERS[0] as Customer);
      const bundle: PortalCustomerBundle = {
        overview: { ...OVERVIEW_1007, customer: cust },
        tickets: [CREATED_TICKET],
      };
      return json(bundle);
    }
    if (method === "POST" && url.endsWith("/self-service-action")) {
      return json({
        device_id: "D-3001",
        action: "reboot_router",
        outcome: "ok",
        message: "The router restarted and is back online; the fault ROUTER_MEMORY_LEAK is resolved.",
        trace: [],
      });
    }
    if (method === "POST" && url.endsWith("/submit")) {
      const req = body as { channel: Ticket["channel"]; category?: Ticket["category"]; subject: string };
      return json(
        {
          ...CREATED_TICKET,
          channel: req.channel,
          category: req.category ?? "billing",
          subject: req.subject,
          triage: { ...CREATED_TICKET.triage, category: req.category ?? "billing" },
        },
        201,
      );
    }
    return json({ error: "not found", code: "not_found" }, 404);
  });
});

afterEach(() => {
  cleanup();
  history.replaceState(null, "", "/");
});

describe("checkSwissFiber", () => {
  it("validates 4-digit Swiss postcodes and classifies availability", () => {
    expect(checkSwissFiber("7000")?.tier).toContain("Fiber 10G");
    expect(checkSwissFiber("9001")?.tier).toContain("Fiber 1G");
    expect(checkSwissFiber("9000")?.tier).toContain("5G Home");
    expect(checkSwissFiber("0999")).toBeNull();
    expect(checkSwissFiber("abc")).toBeNull();
  });
});

describe("My HelvetiaTel Customer Portal (/portal)", () => {
  it("renders subscriptions, Kombi savings and switches impersonated customer", async () => {
    render(<PortalPage />);
    expect(await screen.findByRole("heading", { name: "Buongiorno, Luca Beispiel" })).toBeTruthy();
    expect(screen.getByTestId("portal-kombi").textContent).toContain("Kombi savings: CHF 20.00/mo");

    fireEvent.change(screen.getByTestId("portal-customer-select"), { target: { value: "C-1013" } });
    expect(await screen.findByRole("heading", { name: "Grüezi, Céline Baumann" })).toBeTruthy();
  });

  it("runs self-service router restart right from the portal", async () => {
    render(<PortalPage />);
    await screen.findByTestId("portal-devices");
    fireEvent.click(screen.getByRole("button", { name: /Restart Router/ }));
    const res = await screen.findByTestId("device-result-D-3001");
    expect(res.textContent).toContain("The router restarted and is back online");
    expect(calls.some((c) => c.url === "/api/v1/crm/portal/customers/C-1007/self-service-action")).toBe(true);
  });

  it("disputes an invoice with 1 click and shows confirmation with /inbox and /flow links", async () => {
    render(<PortalPage />);
    await screen.findByTestId("portal-invoices");
    fireEvent.click(screen.getByRole("button", { name: /Dispute \/ Ask About This Invoice.*R-2026-12-1007/ }));

    const subject = screen.getByLabelText("Subject") as HTMLInputElement;
    expect(subject.value).toContain("R-2026-12-1007");
    fireEvent.click(screen.getByTestId("portal-submit-btn"));

    const confirm = await screen.findByTestId("portal-confirmation");
    expect(confirm.textContent).toContain("TKT-4050");
    expect(confirm.textContent).toContain("24h Standard SLA");
    expect(within(confirm).getByRole("link", { name: "Watch TKT-4050 in /inbox" }).getAttribute("href")).toBe(
      "/inbox?ticket=TKT-4050",
    );
    expect(within(confirm).getByRole("link", { name: "Watch live event in /flow" }).getAttribute("href")).toBe("/flow");
  });

  it("submits an official cancellation request and checks fiber availability for moves", async () => {
    render(<PortalPage />);
    await screen.findByTestId("portal-contracts");

    fireEvent.click(screen.getByTestId("toggle-cancellation"));
    fireEvent.input(screen.getByLabelText("Reason (optional)"), { target: { value: "Moving abroad" } });
    fireEvent.click(screen.getByTestId("submit-cancellation"));

    await waitFor(() => expect(calls.some((c) => c.url.endsWith("/submit"))).toBe(true));
    const submitCall = calls.find((c) => c.url.endsWith("/submit"));
    expect(submitCall?.body).toMatchObject({ channel: "registered_letter", category: "cancellation" });

    fireEvent.input(screen.getByLabelText("New Swiss postal code (PLZ)"), { target: { value: "7000" } });
    fireEvent.click(screen.getByRole("button", { name: "Check Fiber Availability" }));
    expect((await screen.findByTestId("fiber-result")).textContent).toContain("Fiber 10G");
  });
});
