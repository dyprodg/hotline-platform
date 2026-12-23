import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { Catalog, NetworkStatus, Quote } from "./api.ts";
import { Checkout, fantasy } from "./checkout.tsx";
import { codesOf, Configurator, EMPTY, prune } from "./configurator.tsx";
import { Contact } from "./contact.tsx";
import { FICTION, FictionBanner, FictionFooter } from "./fiction.tsx";
import { chf, chfExact, qrGroups, vatRate } from "./format.ts";
import { availability, Page } from "./index.tsx";
import { particles, startPulse } from "./pulse.ts";
import { inside, REGIONS, regionForPostal } from "./swiss.ts";

const product = (code: string, name: string, kind: string, monthly: number, contract_kind = kind) => ({
  code,
  name,
  kind,
  contract_kind,
  monthly_rappen: monthly,
  one_off_rappen: 0,
  description: name,
  min_term_months: 12,
  notice_days: 60,
  active: true,
});

export const CATALOG = {
  products: [
    product("mobile_start", "Mobile Start", "mobile", 2900),
    product("mobile_plus_5g", "Mobile Plus 5G", "mobile", 4900),
    product("fiber_1g", "Fiber 1G", "internet", 5900),
    product("fiber_10g", "Fiber 10G", "internet", 7900),
    product("home_5g", "5G Home", "internet", 4900),
    product("tv_plus_4k", "TV Plus 4K", "tv", 2900),
    product("landline", "Landline Flat", "landline", 1000),
    product("tv_replay", "TV Replay Plus", "addon", 500, "tv"),
  ],
  bundles: [],
  family_discount_percent: 20,
  vat_rate_bps: 810,
  catalog_version: "c-test",
} as unknown as Catalog;

// The server's answer for Mobile Plus 5G + Fiber 10G + TV Plus 4K: the VAT
// is inside the CHF 132.00, never on top.
export const QUOTE: Quote = {
  lines: [
    { label: "Mobile Plus 5G", monthly_rappen: 4900 },
    { label: "Fiber 10G", monthly_rappen: 7900 },
    { label: "TV Plus 4K", monthly_rappen: 2900 },
    { label: "Kombi Trio discount", monthly_rappen: -2500 },
    { label: "Wi-Fi 7 Mesh Pod free with Kombi Trio", monthly_rappen: 0 },
  ],
  bundle: "kombi_trio",
  bundle_name: "Kombi Trio",
  list_rappen: 15700,
  monthly_rappen: 13200,
  monthly_vat_rappen: 989,
  one_off_rappen: 0,
  one_off_vat_rappen: 0,
  savings_rappen: 2500,
  vat_rate_bps: 810,
  vat_included: true,
  next_bundle_hint: {
    bundle: "kombi_quattro",
    bundle_name: "Kombi Quattro",
    add_product: "landline",
    add_product_name: "Landline Flat",
    add_monthly_rappen: 500,
    extra_savings_rappen: 500,
  },
  catalog_version: "c-test",
};

const STATUS: NetworkStatus = {
  updated_at: "2026-12-23T10:00:00+01:00",
  state: "outage",
  calls_waiting: 7,
  regions: [
    { code: "ZH", name: "Zürich", state: "operational", site_up: true, services: [{ kind: "internet", state: "operational" }] },
    { code: "BE", name: "Bern", state: "operational", site_up: true, services: [{ kind: "internet", state: "operational" }] },
    { code: "GE", name: "Genève", state: "operational", site_up: true, services: [{ kind: "internet", state: "operational" }] },
    { code: "TI", name: "Ticino", state: "outage", site_up: true, services: [{ kind: "internet", state: "outage" }] },
  ],
  incidents: [{ id: "fiber_outage_lugano", title: "Glasfaser-Unterbruch im Sottoceneri (Lugano)", state: "outage", regions: ["TI"], services: ["internet"] }],
};

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

let calls: { method: string; url: string; body: Record<string, unknown> | undefined }[] = [];

beforeEach(() => {
  calls = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : undefined;
    calls.push({ method, url, body });
    if (url === "/api/v1/shop/catalog") return json(CATALOG);
    if (url === "/api/v1/shop/status") return json(STATUS);
    if (url === "/api/v1/shop/quote") return json(QUOTE);
    if (url.startsWith("/api/v1/shop/coverage")) {
      return json({ postal_code: "6900", city: "Lugano", fiber_10g: false, fiber_1g: true, home_5g: true, max_down_mbit: 1000,
        recommended_product: "fiber_1g", note: "", region: "TI", products: ["fiber_1g", "home_5g"] });
    }
    if (url === "/api/v1/shop/triage") {
      return json({ category: "technical", intent: "internet_outage", language: "de", sentiment: "neutral", confidence: 82, summary: "",
        deflection: "Bekannte Störung: Glasfaser-Unterbruch im Sottoceneri (Lugano). Unsere Technik arbeitet bereits daran, Sie müssen uns nicht anrufen." });
    }
    if (url === "/api/v1/shop/contact") return json({ ticket_id: "TKT-42", status: "new", triage: { category: "technical", intent: "internet_outage" } }, 201);
    if (url === "/api/v1/shop/orders") {
      return json({ order_id: "O-1031", customer_id: "C-1031", login: "C-1031", email: "mira.beispiel@example.com", status: "received",
        bundle: "kombi_trio", monthly_rappen: 13200, monthly_vat_rappen: 989, invoice_id: "R-2026-12-1031", ticket_id: "TKT-43", price_changed: false }, 201);
    }
    return json({ error: "not found" }, 404);
  });
});

afterEach(() => {
  cleanup();
  history.replaceState(null, "", "/");
});

describe("Swiss price typography", () => {
  it("writes round francs with .– and groups with the typographic apostrophe", () => {
    expect(chf(4900)).toBe("CHF 49.–");
    expect(chf(13250)).toBe("CHF 132.50");
    expect(chf(123450)).toBe("CHF 1’234.50");
    expect(chf(-2500)).toBe("−CHF 25.–");
    expect(chfExact(989)).toBe("CHF 9.89");
    expect(vatRate(810)).toBe("8.1 %");
    expect(qrGroups("000000010070000001000000014")).toBe("00 00000 10070 00000 10000 00014");
  });
});

describe("Kombi configurator", () => {
  it("shows the server's total with the VAT inside, never added on top", async () => {
    render(
      <Configurator catalog={CATALOG} selection={{ ...EMPTY, mobile: "mobile_plus_5g", internet: "fiber_10g", tv: "tv_plus_4k" }}
        onChange={() => {}} coverage={null} quote={QUOTE} error="" busy={false} onCheckout={() => {}} />,
    );
    expect(screen.getByTestId("cart-total").textContent).toBe("CHF132.–/ Mt.");
    expect(screen.getByTestId("cart-vat").textContent).toBe("inkl. 8.1 % MWST (CHF 9.89)");
    // 132.00 × 1.081 would be 142.69: it must not appear anywhere.
    expect(document.body.textContent).not.toContain("142.69");
    expect(screen.getByText(/Sie sparen CHF 25.–/)).toBeTruthy();
    expect(screen.getByTestId("cart-hint").textContent).toContain("Kombi Quattro");
  });

  it("disables internet products the postcode does not reach and drops orphaned options", () => {
    const cov = { postal_code: "3920", city: "Zermatt", fiber_10g: false, fiber_1g: false, home_5g: true, max_down_mbit: 1000, recommended_product: "home_5g", note: "" };
    render(<Configurator catalog={CATALOG} selection={EMPTY} onChange={() => {}} coverage={cov} quote={null} error="" busy={false} onCheckout={() => {}} />);
    const internet = screen.getByRole("group", { name: "Internet" });
    expect((within(internet).getByRole("radio", { name: /Fiber 10G/ }) as HTMLInputElement).disabled).toBe(true);
    expect((within(internet).getByRole("radio", { name: /5G Home/ }) as HTMLInputElement).disabled).toBe(false);
    expect(prune({ ...EMPTY, mobile: "mobile_start", addons: ["tv_replay"] }, CATALOG).addons).toEqual([]);
    expect(codesOf({ ...EMPTY, tv: "tv_plus_4k", addons: ["tv_replay"] })).toEqual(["tv_plus_4k", "tv_replay"]);
  });
});

describe("storefront page", () => {
  it("carries the fiction notice, prices from the server and the live status", async () => {
    render(<Page />);
    expect(screen.getByTestId("fiction-banner").textContent).toContain(FICTION);
    expect(screen.getByTestId("fiction-footer").textContent).toContain("DEMO · FIKTIV · SYNTHETISCH");
    await waitFor(() => expect(screen.getByTestId("cart-total").textContent).toContain("132.–"));
    await waitFor(() => expect(screen.getByTestId("region-TI").textContent).toContain("Störung"));
    const quote = calls.find((c) => c.url === "/api/v1/shop/quote");
    expect(quote?.body).toEqual({ products: ["mobile_plus_5g", "fiber_10g", "tv_plus_4k"] });
    // Only the customer realm's APIs and the public deploy board (rollout
    // toast), never the staff API.
    expect(calls.every((c) => c.url.startsWith("/api/v1/shop/") || c.url === "/api/v1/deploy/status")).toBe(true);
    expect(availability(STATUS)).toBeLessThan(availability(null));
  });

  it("checks coverage by postcode and highlights the region", async () => {
    render(<Page />);
    fireEvent.input(screen.getByPlaceholderText("8004"), { target: { value: "6900" } });
    fireEvent.click(screen.getByRole("button", { name: "Abdeckung prüfen" }));
    await waitFor(() => expect(screen.getByTestId("coverage-result").textContent).toContain("6900 Lugano"));
    expect(screen.getByRole("img", { name: /Region TI markiert/ })).toBeTruthy();
  });
});

describe("checkout", () => {
  it("needs the fiction confirmation and sends synthetic data only", async () => {
    render(<Checkout codes={["mobile_plus_5g", "fiber_10g", "tv_plus_4k"]} quote={QUOTE} coverage={null} catalogVersion="c-test" onClose={() => {}} />);
    fireEvent.input(screen.getByLabelText("Strasse und Nr."), { target: { value: "Musterweg 1" } });
    fireEvent.input(screen.getByLabelText("PLZ"), { target: { value: "6900" } });
    fireEvent.click(screen.getByRole("button", { name: "Weiter" }));
    await screen.findByRole("button", { name: "Mit Fantasiedaten füllen" });
    fireEvent.click(screen.getByRole("button", { name: "Mit Fantasiedaten füllen" }));
    fireEvent.input(screen.getByLabelText(/Passwort fürs Kundenkonto/), { target: { value: "ein-langes-demo-passwort" } });
    expect(screen.queryByLabelText(/E-Mail/)).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Weiter" }));
    const order = await screen.findByRole("button", { name: "Bestellen (Simulation)" });
    expect((order as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(screen.getByTestId("consent"));
    expect((order as HTMLButtonElement).disabled).toBe(false);
    fireEvent.click(order);
    await waitFor(() => expect(screen.getByTestId("order-done").textContent).toContain("C-1031"));
    const sent = calls.find((c) => c.url === "/api/v1/shop/orders")?.body ?? {};
    expect(sent["accept_fiction"]).toBe(true);
    expect(Object.keys(sent)).not.toContain("email");
    expect(sent["catalog_version"]).toBe("c-test");
    expect(screen.getByRole("link", { name: /Kundenportal/ }).getAttribute("href")).toBe("/portal/login?login=C-1031");
  });

  it("makes up identities that look fictional", () => {
    const f = fantasy();
    expect(f.name).toMatch(/^[\p{L} -]{2,40}$/u);
    expect(Number(f.birthYear)).toBeGreaterThanOrEqual(1950);
  });
});

describe("contact form", () => {
  it("previews the AI triage, shows a known outage and files the request", async () => {
    render(<Contact />);
    fireEvent.input(screen.getByLabelText("Betreff"), { target: { value: "Internet geht nicht" } });
    fireEvent.input(screen.getByLabelText("Nachricht"), { target: { value: "Seit heute Morgen kein Internet in Lugano." } });
    fireEvent.input(screen.getByLabelText("PLZ (optional)"), { target: { value: "6900" } });
    await waitFor(() => expect(screen.getByTestId("triage-preview").textContent).toContain("Technik"), { timeout: 2000 });
    expect(screen.getByTestId("triage-preview").textContent).toContain("Bekannte Störung");
    fireEvent.click(screen.getByRole("button", { name: "Trotzdem senden" }));
    await waitFor(() => expect(screen.getByTestId("contact-sent").textContent).toContain("TKT-42"));
    const sent = calls.find((c) => c.url === "/api/v1/shop/contact")?.body ?? {};
    expect(sent).toMatchObject({ subject: "Internet geht nicht", postal_code: "6900" });
    expect(Object.keys(sent)).not.toContain("website");
  });
});

describe("fiction notice", () => {
  it("is a note landmark that cannot be closed", () => {
    render(
      <>
        <FictionBanner />
        <FictionFooter />
      </>,
    );
    const note = screen.getByRole("note", { name: "Hinweis: fiktive Demo" });
    expect(within(note).queryByRole("button")).toBeNull();
    expect(screen.getByText(/HelvetiaTel AG existiert nicht/)).toBeTruthy();
  });
});

describe("network pulse", () => {
  it("forms Switzerland from particles and does nothing without a canvas context", () => {
    const dots = particles(300);
    expect(dots).toHaveLength(300);
    expect(dots.every((d) => inside(d.x, d.y))).toBe(true);
    expect(new Set(dots.map((d) => d.region))).toEqual(new Set(["ZH", "BE", "GE", "TI"]));
    for (const r of REGIONS) expect(inside(r.x, r.y)).toBe(true);
    const canvas = document.createElement("canvas");
    canvas.getContext = (() => null) as unknown as HTMLCanvasElement["getContext"];
    const stop = startPulse(canvas, () => ({ regions: {}, load: 0 }));
    expect(() => stop()).not.toThrow();
  });

  it("maps postcodes to the same regions as crm-service", () => {
    expect(regionForPostal("6900")).toBe("TI");
    expect(regionForPostal("1203")).toBe("GE");
    expect(regionForPostal("3011")).toBe("BE");
    expect(regionForPostal("8004")).toBe("ZH");
    expect(regionForPostal("6003")).toBe("ZH");
  });
});
