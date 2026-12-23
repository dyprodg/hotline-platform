import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { IntegrationsOverview } from "../api/v4.ts";
import { Page, sampleInputs } from "./index.tsx";

const overview: IntegrationsOverview = {
  mode: "mock_only",
  mock_host: "mock.hotline.internal",
  egress: false,
  blueprints: [
    { id: "int_helvetiatel_crm", name: "HelvetiaTel CRM", vendor: "HelvetiaTel", description: "Customer master data", base_path: "/v1/customers" },
    { id: "int_salesforce", name: "Salesforce Query", vendor: "Salesforce", description: "SOQL", base_path: "/services/data/v61.0/query" },
  ],
  actions: [
    {
      id: "da_crm_customer_lookup",
      integration_id: "int_helvetiatel_crm",
      version: 3,
      state: "published",
      method: "GET",
      url_template: "{{base_url}}/v1/customers/{{input.customer_id}}",
      input_schema: { type: "object", required: ["customer_id"], properties: { customer_id: { type: "string", pattern: "^C-[0-9]{4}$" } } },
    },
  ],
  breakers: { int_helvetiatel_crm: "closed", int_salesforce: "open" },
  secrets: [{ id: "auth_crm_bearer", name: "HelvetiaTel CRM bearer", type: "bearer", backend: "memory", fingerprint: "sha256:ab12cd34ef56", version: 1 }],
  dlq: 1,
};

let requests: { method: string; url: string; body?: unknown }[] = [];

beforeEach(() => {
  requests = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    requests.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    const ok = (v: unknown) => new Response(JSON.stringify(v), { status: 200 });
    if (url.endsWith("/integrations/overview")) return ok(overview);
    if (url.endsWith("/integrations/webhooks")) {
      return ok({
        subscriptions: [
          {
            label: "Legacy BI (failing)",
            subscription: { id: "sub_legacy_bi", url: "https://mock.hotline.internal/hooks/legacy-bi", events: ["*"], active: true, sequence: 3, secret_fingerprint: "sha256:999" },
          },
        ],
        deliveries: [],
      });
    }
    if (url.endsWith("/integrations/dlq")) {
      return ok([
        { id: "d-1", subscription_id: "sub_legacy_bi", event: "queue.sla_breach", sequence: 1, timestamp: 1798012443, payload: "{}", signature_header: "v1=aa", attempts: 8, last_status: 503, state: "dead_lettered" },
      ]);
    }
    if (method === "POST" && url.includes("/execute")) {
      return ok({
        response: { action_id: "da_crm_customer_lookup", status: 200, latency_ms: 4, outputs: { name: "Anna Muster", segment: "consumer" } },
        calls: [{ method: "GET", url: "https://mock.hotline.internal/v1/customers/C-0042", headers: {}, status: 200, latency_ms: 4, timestamp: "2026-12-23T10:00:00Z" }],
        breaker: "closed",
      });
    }
    if (method === "POST" && url.endsWith("/dlq/replay")) return ok([]);
    return new Response(JSON.stringify({ error: "not found", code: "not_found" }), { status: 404 });
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("/integrations", () => {
  it("fills sample inputs from the schema", () => {
    expect(sampleInputs(overview.actions[0])).toEqual({ customer_id: "C-0042" });
  });

  it("is labelled mock-only, runs a data action and replays a dead letter", async () => {
    render(<Page />);
    expect((await screen.findByTestId("int-banner")).textContent).toContain("no network egress");
    expect(await screen.findByText("sha256:ab12cd34ef56")).toBeTruthy();

    fireEvent.click(await screen.findByRole("button", { name: "Execute against mock" }));
    const result = await screen.findByTestId("int-result");
    expect(result.textContent).toContain("HTTP 200");
    expect(within(result).getByText("https://mock.hotline.internal/v1/customers/C-0042")).toBeTruthy();
    expect(requests.find((r) => r.url.includes("/execute"))?.body).toEqual({ inputs: { customer_id: "C-0042" } });

    const dlq = await screen.findByTestId("int-dlq");
    fireEvent.click(within(dlq).getByRole("button", { name: "Replay" }));
    await waitFor(() => expect(requests.some((r) => r.url.endsWith("/dlq/replay") && (r.body as { delivery_id?: string }).delivery_id === "d-1")).toBe(true));
  });
});
