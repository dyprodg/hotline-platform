// Unit and component tests for v3 Wave A:
// session View-As & roles, typed v3 CRM API, Cmd+K switcher, Swiss QR-Bill,
// Customer 360 onboarding/move/lifecycle/billing/timeline, Catalog Studio,
// and Multi-User RBAC & Audit Governance.
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, describe, expect, it, vi } from "vitest";

import { Page as AdminPage, passwordStrength } from "../src/admin/index.tsx";
import { auditToCSV, csvCell } from "../src/admin/audit.tsx";
import {
  ALL_TOOLS,
  ApiError,
  type CatalogView,
  CREDITOR_IBAN,
  crm,
  type CustomerOverview,
  describeError,
  type Invoice,
  type LifecycleStatus,
  type UserAccount,
} from "../src/api/crm.ts";
import { Page as CatalogPage } from "../src/catalog/index.tsx";
import { Palette } from "../src/cmdk.tsx";
import { Page as CrmPage } from "../src/crm/index.tsx";
import { buildQRMatrix, formatQRReference, QRBillDialog } from "../src/crm/qrbill.tsx";
import { allowed, ROUTES, routesFor } from "../src/routes.ts";
import { getViewAs, loadSession, onViewAs, setViewAs, withViewAs } from "../src/session.ts";

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

afterEach(() => {
  cleanup();
  sessionStorage.clear();
  history.replaceState(null, "", "/");
  vi.restoreAllMocks();
});

const SAMPLE_CATALOG: CatalogView = {
  products: [
    {
      code: "fiber_10g",
      name: "Fiber 10G",
      kind: "internet",
      contract_kind: "internet",
      monthly_rappen: 7900,
      one_off_rappen: 0,
      includes: "hw_fiberbox_pro",
      description: "10 Gbit/s symmetric fibre.",
      min_term_months: 24,
      notice_days: 60,
      active: true,
    },
    {
      code: "home_5g",
      name: "5G Home",
      kind: "internet",
      contract_kind: "internet",
      monthly_rappen: 4900,
      one_off_rappen: 0,
      description: "5G home internet.",
      min_term_months: 12,
      notice_days: 60,
      active: true,
    },
    {
      code: "mobile_plus_5g",
      name: "Mobile Plus 5G",
      kind: "mobile",
      contract_kind: "mobile",
      monthly_rappen: 4900,
      one_off_rappen: 0,
      description: "Unlimited 5G in Switzerland.",
      min_term_months: 12,
      notice_days: 60,
      active: true,
    },
    {
      code: "hw_fiberbox_pro",
      name: "FiberBox Pro Wi-Fi 7",
      kind: "hardware",
      contract_kind: "",
      monthly_rappen: 0,
      one_off_rappen: 24900,
      description: "Wi-Fi 7 router.",
      min_term_months: 0,
      notice_days: 0,
      active: true,
    },
  ],
  bundles: [
    {
      code: "kombi_duo",
      name: "Kombi Duo",
      discount_rappen: 1500,
      requires: ["internet"],
      any_of: ["mobile", "tv"],
    },
  ],
  family_discount_percent: 20,
  retention_offers: [
    {
      code: "ret_20_12m",
      name: "Stay & Save 20",
      discount_percent: 20,
      duration_months: 12,
      description: "20% off for 12 months.",
      active: true,
    },
  ],
  price_announcements: [],
};

const SAMPLE_LIFECYCLE: LifecycleStatus = {
  lifecycle_date: "2026-12-21",
  pending_cancellations: [
    {
      customer_id: "C-1023",
      customer_name: "Petra Hofmann",
      contract_id: "K-2101",
      product: "Fiber 1G",
      status: "pending_cancellation",
      effective_date: "2026-12-31",
      cancelled_by: "customer",
      days_left: 10,
    },
  ],
  terminated_count: 0,
  suspended_customers_count: 1,
  dunning_invoices_count: 4,
};

const SAMPLE_INVOICE: Invoice = {
  id: "R-2026-12-1023",
  customer_id: "C-1023",
  period: "2026-12",
  amount_rappen: 10810,
  subtotal_rappen: 10000,
  vat_rappen: 810,
  dunning_level: 0,
  dunning_fee_rappen: 0,
  qr_reference: "000000102320261200000000017",
  creditor_iban: CREDITOR_IBAN,
  status: "open",
  due_date: "2026-12-31",
  line_items: [{ description: "Fiber 1G", quantity: 1, unit_rappen: 10810, total_rappen: 10810, vat_rate_bps: 810 }],
};

const SAMPLE_OVERVIEW: CustomerOverview = {
  customer: {
    id: "C-1023",
    name: "Petra Hofmann",
    segment: "private",
    language: "de",
    street: "Musterweg 58",
    postal_code: "8400",
    city: "Winterthur",
    phone: "+41 00 000 00 23",
    email: "petra.hofmann@example.com",
    iban: "CH00 0000 0000 0000 1023 X",
    status: "active",
    customer_since: "2020-10-01",
  },
  contracts: [
    {
      id: "K-2101",
      customer_id: "C-1023",
      product: "Fiber 1G",
      code: "fiber_1g",
      kind: "internet",
      status: "pending_cancellation",
      start_date: "2020-10-01",
      min_term_end: "2022-09-30",
      monthly_rappen: 5900,
      effective_date: "2026-12-31",
      cancelled_by: "customer",
    },
  ],
  devices: [],
  open_cases: [],
  invoices: [SAMPLE_INVOICE],
};

describe("session view-as & routes", () => {
  it("stores valid view-as roles, notifies listeners and attaches X-Hotline-View-As", async () => {
    expect(getViewAs()).toBe("");
    const spy = vi.fn();
    const off = onViewAs(spy);
    setViewAs("agent_l1");
    expect(getViewAs()).toBe("agent_l1");
    expect(spy).toHaveBeenCalledOnce();
    expect(withViewAs({ Accept: "application/json" })).toEqual({
      Accept: "application/json",
      "X-Hotline-View-As": "agent_l1",
    });

    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValueOnce(
      json(200, {
        auth: true,
        user: "demo",
        display_name: "Demo Admin",
        role: "admin",
        effective_role: "agent_l1",
        allowed_routes: ["/", "/flow", "/crm", "/catalog", "/call-lab"],
      }),
    );
    const session = await loadSession();
    expect(fetchSpy).toHaveBeenCalledWith("/api/v1/session", {
      cache: "no-store",
      headers: { "X-Hotline-View-As": "agent_l1" },
    });
    expect(session?.role).toBe("admin");
    expect(session?.effectiveRole).toBe("agent_l1");
    expect(routesFor(session).map((r) => r.path)).toEqual(["/", "/flow", "/crm", "/catalog", "/call-lab"]);
    expect(allowed(ROUTES.find((r) => r.path === "/admin/users")!, session)).toBe(false);
    off();
    setViewAs("");
    expect(getViewAs()).toBe("");
  });
});

describe("v3 CRM API client", () => {
  it("exposes all 19 MCP tools and formats role-based forbidden errors", () => {
    expect(ALL_TOOLS).toHaveLength(19);
    expect(ALL_TOOLS).toContain("list_catalog");
    expect(ALL_TOOLS).toContain("check_fiber_availability");
    expect(ALL_TOOLS).toContain("get_customer_timeline");
    expect(ALL_TOOLS).toContain("schedule_cancellation");
    expect(ALL_TOOLS).toContain("apply_retention_offer");

    const err = new ApiError(403, "forbidden", "this needs the role product_manager or admin");
    expect(describeError(err)).toContain("platform role");
    expect(describeError(err)).toContain("product_manager or admin");
  });

  it("sends correct methods, paths and X-Hotline-View-As across v3 endpoints", async () => {
    setViewAs("product_manager");
    const fetcher = vi.fn(async (..._: Parameters<typeof fetch>) => json(200, { ok: true, items: [] }));
    await crm.coverage("7000", { fetcher });
    await crm.archiveProduct("mobile_start", { fetcher });
    await crm.patchBundle("kombi_duo", { discount_rappen: 1800 }, { fetcher });
    await crm.advanceLifecycle(30, { fetcher });
    await crm.payInvoice("C-1023", "R-2026-12-1023", { method: "twint" }, { fetcher });
    await crm.dunInvoice("C-1023", "R-2026-12-1023", "late", { fetcher });

    expect(fetcher.mock.calls.map(([u, init]) => `${init?.method} ${u}`)).toEqual([
      "GET /api/v1/crm/coverage?postal_code=7000",
      "DELETE /api/v1/crm/catalog/products/mobile_start",
      "PATCH /api/v1/crm/catalog/bundles/kombi_duo",
      "POST /api/v1/crm/lifecycle/advance",
      "POST /api/v1/crm/customers/C-1023/invoices/R-2026-12-1023/pay",
      "POST /api/v1/crm/customers/C-1023/invoices/R-2026-12-1023/dunning",
    ]);
    expect(fetcher.mock.calls[0]?.[1]?.headers).toMatchObject({ "X-Hotline-View-As": "product_manager" });
  });
});

describe("Swiss QR-Bill helpers & dialog", () => {
  it("formats 27-digit QR reference and builds a deterministic 29x29 QR matrix", () => {
    expect(formatQRReference("000000102320261200000000017")).toBe("00 00001 02320 26120 00000 00017");
    const m1 = buildQRMatrix("seed-a");
    const m2 = buildQRMatrix("seed-a");
    expect(m1).toHaveLength(29);
    expect(m1[0]).toHaveLength(29);
    expect(m1).toEqual(m2);
    // Finder top-left corner is solid and center Swiss-Cross clearance (14,14) is empty.
    expect(m1[0]?.[0]).toBe(true);
    expect(m1[14]?.[14]).toBe(false);
  });

  it("renders itemized MWST 8.1%, Creditor IBAN, 27-digit reference and SVG mark", () => {
    render(<QRBillDialog invoice={SAMPLE_INVOICE} customer={SAMPLE_OVERVIEW.customer} onClose={() => {}} />);
    expect(screen.getByTestId("qrbill-iban").textContent).toBe(CREDITOR_IBAN);
    expect(screen.getByTestId("qrbill-ref").textContent).toBe("00 00001 02320 26120 00000 00017");
    expect(screen.getByTestId("qrbill-svg")).toBeTruthy();
    expect(screen.getByText("CHF 8.10")).toBeTruthy();
  });
});

describe("Cmd+K quick switcher", () => {
  it("filters routes and searches customers with keyboard Enter navigation", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(json(200, { items: [SAMPLE_OVERVIEW.customer] }));
    const onClose = vi.fn();
    render(<Palette routes={ROUTES} onClose={onClose} />);
    const input = screen.getByRole("combobox");
    fireEvent.input(input, { target: { value: "Catalog" } });
    expect(await screen.findByText("Catalog studio")).toBeTruthy();
    fireEvent.keyDown(input, { key: "Enter" });
    expect(onClose).toHaveBeenCalledOnce();
    expect(location.pathname).toBe("/catalog");
  });
});

describe("CRM v3 UI: onboarding, lifecycle ticker, retention & timeline", () => {
  it("loads lifecycle strip, customer timeline, and opens onboarding dialog with live PLZ check", async () => {
    history.replaceState(null, "", "/crm?customer=C-1023");
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = String(input);
      if (url.includes("/lifecycle/status")) return json(200, SAMPLE_LIFECYCLE);
      if (url.includes("/customers?q=")) return json(200, { items: [SAMPLE_OVERVIEW.customer] });
      if (url.endsWith("/customers/C-1023")) return json(200, SAMPLE_OVERVIEW);
      if (url.includes("/customers/C-1023/timeline")) {
        return json(200, {
          items: [
            { seq: 1, ts: "2026-12-21T10:00:00Z", kind: "contract.cancellation_scheduled", actor: "lea-l1", summary: "Cancellation scheduled." },
          ],
        });
      }
      if (url.endsWith("/catalog")) return json(200, SAMPLE_CATALOG);
      if (url.includes("/coverage?postal_code=7000")) {
        return json(200, {
          postal_code: "7000",
          city: "Chur",
          fiber_10g: false,
          fiber_1g: false,
          home_5g: true,
          max_down_mbit: 1000,
          recommended_product: "home_5g",
          note: "No fibre in this Alpine area yet.",
        });
      }
      if (url.includes("/coverage?postal_code=8004")) {
        return json(200, {
          postal_code: "8004",
          city: "Zürich",
          fiber_10g: true,
          fiber_1g: true,
          home_5g: true,
          max_down_mbit: 10000,
          recommended_product: "fiber_10g",
          note: "Fibre to the home with up to 10 Gbit/s.",
        });
      }
      return json(404, { error: "not found", code: "not_found" });
    });

    render(<CrmPage />);
    expect(await screen.findByTestId("lifecycle-date")).toBeTruthy();
    await waitFor(() => expect(screen.getByTestId("lifecycle-date").textContent).toBe("2026-12-21"));
    expect(await screen.findByText("Cancellation scheduled.")).toBeTruthy();

    fireEvent.click(screen.getByTestId("new-customer-btn"));
    const dialog = await screen.findByTestId("onboard-dialog");
    fireEvent.input(within(dialog).getByLabelText("Swiss postcode (PLZ)"), { target: { value: "7000" } });
    expect(await within(dialog).findByText("5G Home only")).toBeTruthy();
  });
});

describe("Catalog Studio", () => {
  it("renders KPIs, filters products, updates Kombi bundle and announces price change", async () => {
    const calls: string[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      calls.push(`${method} ${url}`);
      if (url.endsWith("/catalog")) return json(200, SAMPLE_CATALOG);
      if (method === "PATCH" && url.endsWith("/bundles/kombi_duo")) {
        return json(200, { ...SAMPLE_CATALOG.bundles[0], discount_rappen: 2000 });
      }
      if (method === "POST" && url.endsWith("/price-announcement")) {
        return json(200, {
          id: "PA-0001",
          product_code: "fiber_10g",
          old_monthly_rappen: 7900,
          new_monthly_rappen: 8400,
          effective_date: "2027-01-20",
          special_cancellation_until: "2027-01-20",
          affected_customers: 6,
          announced_at: "2026-12-21T10:00:00Z",
        });
      }
      return json(200, {});
    });

    render(<CatalogPage />);
    await waitFor(() => expect(screen.getByTestId("kpi-active-products").textContent).toBe("4"));
    expect(screen.getByTestId("kpi-family").textContent).toBe("20%");

    const duo = screen.getByTestId("bundle-kombi_duo");
    fireEvent.input(within(duo).getByLabelText("Monthly discount, CHF"), { target: { value: "20.00" } });
    fireEvent.click(within(duo).getByRole("button", { name: "Save Kombi Duo" }));
    expect(await within(duo).findByText("Saved and audited.")).toBeTruthy();

    fireEvent.click(screen.getByTestId("announce-price-btn"));
    const dialog = await screen.findByTestId("announce-price-dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Publish price announcement" }));
    expect((await screen.findByTestId("announcement-result")).textContent).toContain("6 live customer contracts");
    expect(calls).toContain("POST /api/v1/crm/catalog/price-announcement");
  });
});

describe("Admin governance & Audit export", () => {
  it("evaluates password strength and escapes CSV formulas safely", () => {
    expect(passwordStrength("short").score).toBe(1);
    expect(passwordStrength("StrongPass123!").score).toBe(3);
    expect(csvCell("=CMD()")).toBe(`"'=CMD()"`);
    const csv = auditToCSV([
      { seq: 1, ts: "2026-12-21T10:00:00Z", actor: "admin", kind: "user.created", payload: { password_hash: "[redacted]" }, prev: "0", hash: "abc" },
    ]);
    expect(csv).toContain("seq,ts,actor,kind,prev,hash,payload");
    expect(csv).toContain("[redacted]");
  });

  it("renders users, role matrix, view-as switcher and redacted audit payload", async () => {
    const users: UserAccount[] = [
      {
        username: "demo",
        display_name: "demo",
        email: "",
        role: "admin",
        active: true,
        created_at: "",
        updated_at: "",
        source: "bootstrap",
        has_password: true,
      },
      {
        username: "lea.l1",
        display_name: "Lea Muster",
        email: "lea@example.com",
        role: "agent_l1",
        active: true,
        agent_id: "lea-l1",
        created_at: "2026-12-21T10:00:00Z",
        updated_at: "2026-12-21T10:00:00Z",
        source: "crm",
        has_password: true,
      },
    ];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = String(input);
      if (url.endsWith("/users")) return json(200, { items: users });
      if (url.endsWith("/agents")) return json(200, { items: [] });
      if (url.endsWith("/audit/verify")) return json(200, { ok: true, entries: 1, head: "abcdef0123456789abcdef" });
      if (url.includes("/audit?")) {
        return json(200, {
          items: [
            {
              seq: 1,
              ts: "2026-12-21T10:00:00Z",
              actor: "demo",
              kind: "user.created",
              payload: { user: { username: "lea.l1", password_hash: "[redacted]" } },
              prev: "000000000000",
              hash: "abcdef0123456789",
            },
          ],
        });
      }
      return json(200, {});
    });

    render(<AdminPage />);
    expect(await screen.findByText("Bootstrap · Sealed Secret")).toBeTruthy();
    expect(screen.getByTestId("user-lea.l1")).toBeTruthy();
    expect(screen.getByTestId("role-matrix")).toBeTruthy();
    expect(await screen.findByText("Chain valid")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: /Payload of entry #1/ }));
    expect((await screen.findByTestId("audit-payload-1")).textContent).toContain("[redacted]");

    fireEvent.click(screen.getByTestId("view-as-agent_l1"));
    expect(await screen.findByTestId("users-blocked-note")).toBeTruthy();
    expect(getViewAs()).toBe("agent_l1");
  });
});
