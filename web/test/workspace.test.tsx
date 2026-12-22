// The CRM pages against the contract fixtures of internal/telco/api, the same
// files the stub crm-service answers with.
import { readFileSync } from "node:fs";
import { join } from "node:path";

import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { type SecondLevelCase, setPersona } from "../src/api/crm.ts";
import { Page as AgentsPage } from "../src/agents/index.tsx";
import { linksOf, Page as CallLabPage, speaker } from "../src/calllab/index.tsx";
import { Page as CrmPage, proposedChange } from "../src/crm/index.tsx";
import { blockedReason, Page as QueuesPage, riskTags, slaText } from "../src/queues/index.tsx";
import { MonitoringView } from "../src/wallboard/monitoring.tsx";

// Vitest runs from web/.
const fixture = (name: string): unknown =>
  JSON.parse(readFileSync(join(process.cwd(), "../internal/telco/api/fixtures", `${name}.json`), "utf8"));

const ROUTES: [method: string, pattern: RegExp, name: string, first?: boolean][] = [
  ["GET", /^\/api\/v1\/crm\/customers\?/, "customers"],
  ["GET", /^\/api\/v1\/crm\/customers\/[^/]+$/, "customer_overview"],
  ["POST", /\/diagnostics$/, "diagnostics_result"],
  ["POST", /\/actions$/, "remote_action_result"],
  ["POST", /\/quotes$/, "quote_result"],
  ["POST", /\/changes$/, "change_draft"],
  ["GET", /\/cases\?/, "cases"],
  ["POST", /\/cases\/[^/]+\/decision$/, "cases", true],
  ["GET", /\/agents$/, "agents"],
  ["PATCH", /\/agents\/[^/]+\/policy$/, "agents", true],
  ["GET", /\/audit\?/, "audit"],
  ["GET", /\/audit\/verify$/, "audit_verify"],
  ["POST", /\/calllab\/runs$/, "calllab_run_result"],
];

let calls: { method: string; url: string; body: unknown; headers: Record<string, string> }[] = [];

beforeEach(() => {
  calls = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined, headers: (init?.headers ?? {}) as Record<string, string> });
    const route = ROUTES.find(([m, p]) => m === method && p.test(url));
    if (!route) return new Response(JSON.stringify({ error: "no such route", code: "not_found" }), { status: 404 });
    let body = fixture(route[2]);
    if (route[3]) body = (body as { items: unknown[] }).items[0];
    return new Response(JSON.stringify(body), { status: 200 });
  });
});

afterEach(() => {
  cleanup();
  sessionStorage.clear();
  history.replaceState(null, "", "/");
});

describe("Customer 360", () => {
  it("opens the customer of a deep link and runs diagnostics", async () => {
    history.replaceState(null, "", "/crm?customer=C-1007");
    render(<CrmPage />);
    expect(await screen.findByRole("heading", { name: "Luca Beispiel · C-1007" })).toBeTruthy();
    expect(screen.getByText("Kombi Trio: CHF 123.00/mo, saves CHF 20.00/mo")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Run diagnostics on HelvetiaBox 7 (D-3001)" }));
    expect(await screen.findByText("Fault ROUTER_MEMORY_LEAK")).toBeTruthy();
    expect(calls.at(-1)).toMatchObject({ method: "POST", url: "/api/v1/crm/customers/C-1007/devices/D-3001/diagnostics" });
  });

  it("gives every button of a row its own name", async () => {
    history.replaceState(null, "", "/crm?customer=C-1007");
    render(<CrmPage />);
    await screen.findByRole("heading", { name: "Luca Beispiel · C-1007" });
    expect(screen.getByRole("button", { name: "Request credit on invoice R-2026-12-1007" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Reboot router on HelvetiaBox 7 (D-3001)" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "Reset TV box on HelvetiaTV 4K (D-3002)" })).toBeTruthy();
  });

  it("quotes a bundle and itemises it", async () => {
    history.replaceState(null, "", "/crm?customer=C-1007");
    render(<CrmPage />);
    await screen.findByRole("heading", { name: "Luca Beispiel · C-1007" });
    fireEvent.click(screen.getByRole("button", { name: "Get quote" }));
    const quote = await screen.findByTestId("quote");
    expect(within(quote).getByText("Kombi Quattro discount")).toBeTruthy();
    expect(within(quote).getByText("+CHF 5.00/mo")).toBeTruthy();
    expect(calls.at(-1)?.body).toEqual({ customer_id: "C-1007", bundle: "Kombi Quattro", options: ["landline"] });
  });

  it("maps quote selections to valid catalog changes", () => {
    const overview = fixture("customer_overview") as Parameters<typeof proposedChange>[0];
    expect(proposedChange(overview, "Kombi Quattro", "", ["landline"])).toMatchObject({
      customer_id: "C-1007",
      kind: "add_option",
      target: "landline",
    });
    expect(proposedChange(overview, "Kombi Trio", "fiber_10g", [])).toMatchObject({
      customer_id: "C-1007",
      kind: "plan_change",
      target: "fiber_10g",
    });
  });
});

describe("second-level queue", () => {
  const item = (fixture("cases") as { items: SecondLevelCase[] }).items[0] as SecondLevelCase;
  const agents = (fixture("agents") as { items: Parameters<typeof blockedReason>[2][] }).items;

  it("enforces the four-eyes rule and the human-only kinds in the console", () => {
    expect(blockedReason(item, "", undefined)).toContain("Pick a persona");
    expect(blockedReason(item, "ai-voice-l1", agents[0])).toContain("Four-eyes rule");
    expect(blockedReason(item, "lea-l1", agents[2])).toContain("may not decide");
    expect(blockedReason(item, "marco-l2", agents[3])).toBeNull();
    expect(blockedReason({ ...item, kind: "sim_swap" }, "ai-voice-l2", agents[1])).toContain("human");
  });

  it("tags risk and tells the service level in words", () => {
    expect(riskTags(item)).toEqual(["Above CHF 100", "Requested by AI"]);
    expect(slaText(item.due_at, Date.parse(item.due_at) - 3_600_000)).toBe("due in 1h 00m");
    expect(slaText(item.due_at, Date.parse(item.due_at) + 300_000)).toBe("overdue by 5m 00s");
  });

  it("approves with a reason as a level-2 specialist and verifies the chain", async () => {
    setPersona("marco-l2");
    render(<QueuesPage />);
    fireEvent.click(await screen.findByRole("button", { name: "Review case L2-0004" }));
    const approve = await screen.findByRole("button", { name: "Approve case L2-0004" });
    expect((approve as HTMLButtonElement).disabled).toBe(true);
    fireEvent.input(screen.getByLabelText(/^Reason/), { target: { value: "Outage confirmed by diagnostics." } });
    await waitFor(() => expect((approve as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(approve);
    await waitFor(() => expect(calls.some((c) => c.url.endsWith("/decision"))).toBe(true));
    const decision = calls.find((c) => c.url.endsWith("/decision"));
    expect(decision?.body).toEqual({ decision: "approve", reason: "Outage confirmed by diagnostics." });
    expect(decision?.headers["X-Hotline-Persona"]).toBe("marco-l2");

    fireEvent.click(screen.getByRole("button", { name: "Verify audit chain" }));
    expect(await screen.findByText("Chain valid")).toBeTruthy();
  });

  it("shows the four-eyes rule to the requester", async () => {
    setPersona("ai-voice-l1");
    render(<QueuesPage />);
    fireEvent.click(await screen.findByRole("button", { name: "Review case L2-0004" }));
    expect((await screen.findByTestId("four-eyes")).textContent).toContain("Four-eyes rule");
  });
});

describe("agents", () => {
  it("shows the matrix and lets only a supervisor change limits", async () => {
    setPersona("lea-l1");
    render(<AgentsPage />);
    const matrix = await screen.findByTestId("rbac-matrix");
    expect(within(matrix).getByText("decide_case")).toBeTruthy();
    const save = screen.getByRole("button", { name: "Save policy of Marco Beispiel" }) as HTMLButtonElement;
    expect(save.disabled).toBe(true);
    cleanup();

    setPersona("sara-sup");
    render(<AgentsPage />);
    const card = await screen.findByTestId("policy-marco-l2");
    fireEvent.input(within(card).getByLabelText("Max credit, CHF"), { target: { value: "250" } });
    fireEvent.click(within(card).getByRole("button", { name: "Save policy of Marco Beispiel" }));
    await waitFor(() => expect(calls.some((c) => c.method === "PATCH")).toBe(true));
    expect(calls.find((c) => c.method === "PATCH")).toMatchObject({
      url: "/api/v1/crm/agents/marco-l2/policy",
      body: { max_credit_rappen: 25_000, max_discount_percent: 20, suspended: false },
    });
  });
});

describe("Call Lab", () => {
  it("runs a scenario and inspects the tool calls", async () => {
    render(<CallLabPage />);
    fireEvent.click(screen.getByRole("button", { name: "Run Router fault" }));
    const inspector = await screen.findByTestId("mcp-inspector");
    expect(within(inspector).getAllByText("run_diagnostics").length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole("button", { name: /request_change/ }));
    expect(await screen.findByText("credit.max_l1")).toBeTruthy();
    expect(screen.getByRole("link", { name: "Open C-1007 in Customer 360" }).getAttribute("href")).toBe("/crm?customer=C-1007");
    expect(calls.at(-1)?.body).toEqual({ scenario: "router_fault" });
  });

  it("names the speakers and finds the ids worth a link", () => {
    expect(speaker("caller")).toBe("Caller");
    expect(speaker("ai-voice-l1")).toBe("AI L1");
    expect(speaker("ai-voice-l2")).toBe("AI L2 specialist");
    expect(linksOf(fixture("calllab_run_result") as Parameters<typeof linksOf>[0])).toEqual({ customer: "C-1007", caseId: "L2-0004" });
  });
});

describe("monitoring strip", () => {
  it("says plainly whether monitoring is connected", () => {
    const { rerender } = render(<MonitoringView status={null} />);
    expect(screen.getByTestId("monitoring").textContent).toContain("not connected");
    rerender(<MonitoringView status={fixture("monitoring_status") as never} />);
    expect(screen.getByTestId("monitoring").textContent).toContain("9 of 10 targets up · 1 alert firing");
    expect(screen.getByText("HotlineTargetDown")).toBeTruthy();
  });
});
