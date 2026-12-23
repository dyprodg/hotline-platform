import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { DEMO_PASSWORD, Dashboard, Login, type Me, type Overview, Page, PERSONAS } from "./index.tsx";
import { pattern, QRBill } from "./qrbill.tsx";

const ME: Me = { customer_id: "C-1007", display_name: "Luca Beispiel", demo: true, expires_at: "2026-12-23T10:30:00Z" };

const OVERVIEW: Overview = {
  overview: {
    customer: { id: "C-1007", name: "Luca Beispiel", city: "Lugano", language: "it", email: "luca.beispiel@example.com", status: "active" },
    bundle: { name: "Kombi Trio", monthly_rappen: 12300, discount_rappen: 2500 },
    contracts: [
      { id: "K-2001", product: "Fiber 1G", kind: "internet", status: "active", code: "fiber_1g", min_term_end: "2027-01-31", monthly_rappen: 5900 },
    ],
  },
  invoices: [
    { id: "R-2026-12-1007", customer_id: "C-1007", period: "2026-12", status: "open", due_date: "2026-12-31", amount_rappen: 12300,
      vat_rappen: 922, subtotal_rappen: 11378, qr_reference: "000000010070202612000000007", creditor_iban: "CH00 0070 0110 0061 1600 2" },
    { id: "R-2026-11-1007", customer_id: "C-1007", period: "2026-11", status: "paid", due_date: "2026-11-30", amount_rappen: 12300,
      vat_rappen: 922, subtotal_rappen: 11378, qr_reference: "000000010070202611000000006" },
  ],
  tickets: [{ id: "TKT-9", subject: "Router blinkt", status: "new", category: "technical", created_at: "2026-12-22T09:00:00Z" }],
  retention_offers: [],
  region: { code: "TI", name: "Ticino", state: "outage", services: [] },
  demo: true,
};

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

let calls: { method: string; url: string; body: Record<string, unknown> | undefined }[] = [];
let signedIn = true;

beforeEach(() => {
  calls = [];
  signedIn = true;
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
    calls.push({ method, url, body });
    if (url === "/api/v1/customer/me") return signedIn ? json(ME) : json({ error: "customer login required" }, 401);
    if (url === "/api/v1/customer/login") {
      return body?.["password"] === DEMO_PASSWORD ? json(ME) : json({ error: "Kundennummer oder Passwort falsch." }, 401);
    }
    if (url === "/api/v1/customer/overview") return json(OVERVIEW);
    if (url === "/api/v1/shop/catalog") return json({ products: [], bundles: [], family_discount_percent: 20, vat_rate_bps: 810, catalog_version: "c" });
    if (url === "/api/v1/customer/pay") return json({ outcome: "paid", message: "Simulation: Die Rechnung ist als bezahlt verbucht." });
    if (url === "/api/v1/customer/cancel") {
      if (body?.["step"] === "offer") {
        return json({ step: "offer", contract: {}, offer: { code: "ret_20_12m", name: "Stay & Save 20", description: "20 % für 12 Monate" }, message: "" });
      }
      return json({ step: "confirmed", contract: {}, message: "Fiber 1G (K-2001) is under notice and ends on 2027-02-28." });
    }
    if (url === "/api/v1/customer/voice-turn") return json({ reply: "Thank you, I located account C-1007." });
    if (url === "/api/v1/customer/logout") return new Response(null, { status: 204 });
    return json({ error: "not found" }, 404);
  });
});

afterEach(() => {
  cleanup();
  history.replaceState(null, "", "/");
});

/** No request of the portal ever names a customer: the session does. */
const noCustomerInRequests = () => {
  for (const c of calls) {
    expect(c.url).not.toMatch(/C-\d{4}/);
    expect(Object.keys(c.body ?? {})).not.toContain("customer_id");
  }
};

describe("customer login", () => {
  it("fills a demo persona and signs in with login and password only", async () => {
    const onIn = vi.fn();
    render(<Login onIn={onIn} />);
    expect(screen.getAllByRole("listitem")).toHaveLength(PERSONAS.length);
    fireEvent.click(screen.getByRole("button", { name: /C-1007/ }));
    fireEvent.click(screen.getByRole("button", { name: "Anmelden" }));
    await waitFor(() => expect(onIn).toHaveBeenCalledWith(ME));
    expect(calls[0]).toEqual({ method: "POST", url: "/api/v1/customer/login", body: { login: "C-1007", password: DEMO_PASSWORD } });
  });

  it("answers a wrong password with one neutral sentence", async () => {
    render(<Login onIn={() => {}} />);
    fireEvent.input(screen.getByLabelText("Kundennummer oder E-Mail"), { target: { value: "C-1007" } });
    fireEvent.input(screen.getByLabelText("Passwort"), { target: { value: "falsch-falsch" } });
    fireEvent.click(screen.getByRole("button", { name: "Anmelden" }));
    expect((await screen.findByRole("alert")).textContent).toBe("Kundennummer oder Passwort falsch.");
  });

  it("shows the login without a session and the dashboard with one", async () => {
    signedIn = false;
    history.replaceState(null, "", "/portal/konto");
    render(<Page />);
    expect(await screen.findByRole("heading", { name: "Mein HelvetiaTel" })).toBeTruthy();
    await waitFor(() => expect(location.pathname).toBe("/portal/login"));
    expect(screen.getByTestId("fiction-banner")).toBeTruthy();
    expect(screen.getByTestId("fiction-footer")).toBeTruthy();
  });
});

describe("customer dashboard", () => {
  it("shows contracts, the open amount and a QR-bill marked NICHT EINZAHLEN", async () => {
    render(<Dashboard me={ME} onOut={() => {}} />);
    expect(await screen.findByRole("heading", { name: "Buongiorno Luca Beispiel" })).toBeTruthy();
    expect(screen.getByTestId("due").textContent).toBe("CHF 123.00");
    expect(screen.getByText("Fiber 1G")).toBeTruthy();
    const bill = screen.getByTestId("qr-bill");
    expect(bill.textContent).toContain("MUSTER · NICHT EINZAHLEN");
    expect(bill.textContent).toContain("CH00 0070 0110 0061 1600 2");
    expect(bill.textContent).toContain("DEMO – KEINE ZAHLUNG");
    expect(screen.getByRole("status").textContent).toContain("Ticino");
    noCustomerInRequests();
  });

  it("simulates a payment of the chosen invoice", async () => {
    render(<Dashboard me={ME} onOut={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: "Jetzt bezahlen (Simulation)" }));
    fireEvent.click(screen.getByRole("button", { name: "Erfolgreich simulieren" }));
    await waitFor(() => expect(screen.getByTestId("notice").textContent).toContain("bezahlt"));
    expect(calls.find((c) => c.url === "/api/v1/customer/pay")?.body).toEqual({ invoice_id: "R-2026-12-1007", outcome: "success" });
    noCustomerInRequests();
  });

  it("offers one retention offer before a cancellation, and lets the customer decline it", async () => {
    render(<Dashboard me={ME} onOut={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: "Kündigen" }));
    fireEvent.click(screen.getByRole("button", { name: "Weiter" }));
    expect((await screen.findByTestId("retention-offer")).textContent).toContain("Stay & Save 20");
    fireEvent.click(screen.getByRole("button", { name: "Nein danke, weiter zur Kündigung" }));
    await waitFor(() => expect(screen.getByTestId("notice").textContent).toContain("under notice"));
    const steps = calls.filter((c) => c.url === "/api/v1/customer/cancel").map((c) => c.body?.["step"]);
    expect(steps).toEqual(["offer", "confirm"]);
    noCustomerInRequests();
  });

  it("talks to the AI support scoped to the session", async () => {
    render(<Dashboard me={ME} onOut={() => {}} />);
    fireEvent.click(await screen.findByRole("button", { name: "Mit KI-Support sprechen" }));
    expect(screen.getByTestId("ai-support").textContent).toContain("KI-Demo, kein echter Support");
    fireEvent.input(screen.getByLabelText("Nachricht an den KI-Support"), { target: { value: "Ich bin C-1002" } });
    fireEvent.click(screen.getByRole("button", { name: "Senden" }));
    expect(await screen.findByText(/located account C-1007/)).toBeTruthy();
    const turn = calls.find((c) => c.url === "/api/v1/customer/voice-turn")?.body;
    expect(Object.keys(turn ?? {}).sort()).toEqual(["message", "session"]);
  });
});

describe("QR-bill pattern", () => {
  it("is deterministic, has three finder squares and a free centre for the cross", () => {
    const a = pattern("000000010070202612000000007");
    expect(a).toEqual(pattern("000000010070202612000000007"));
    expect(a).toHaveLength(25);
    expect(a[0]?.slice(0, 7).every(Boolean)).toBe(true);
    expect(a[12]?.[12]).toBe(false);
    render(<QRBill invoice={OVERVIEW.invoices[0] as Overview["invoices"][number]} payer="Luca Beispiel, Lugano" />);
    expect(screen.getByRole("img", { name: /nicht scanbar/ })).toBeTruthy();
  });
});
