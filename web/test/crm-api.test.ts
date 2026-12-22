import { afterEach, describe, expect, it, vi } from "vitest";

import { ApiError, crm, describeError, getPersona, monitoringStatus, onPersona, request, setPersona } from "../src/api/crm.ts";

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

afterEach(() => {
  sessionStorage.clear();
});

describe("persona", () => {
  it("is kept in sessionStorage and only in the shape of an agent id", () => {
    expect(getPersona()).toBe("");
    const seen: string[] = [];
    const off = onPersona((p) => seen.push(p));
    setPersona("marco-l2");
    setPersona("<script>");
    off();
    setPersona("sara-sup");
    expect(getPersona()).toBe("sara-sup");
    expect(seen).toEqual(["marco-l2"]);
    sessionStorage.setItem("hotline.persona", "Bad Value");
    expect(getPersona()).toBe("");
  });
});

describe("request", () => {
  it("sends the persona, JSON and no-store, under /api/v1/crm", async () => {
    setPersona("marco-l2");
    const fetcher = vi.fn(async (..._: Parameters<typeof fetch>) => json(200, { items: [] }));
    await crm.decide("L2-0004", { decision: "approve", reason: "Outage confirmed." }, { fetcher });
    const [url, init] = fetcher.mock.calls[0] ?? [];
    expect(url).toBe("/api/v1/crm/cases/L2-0004/decision");
    expect(init?.method).toBe("POST");
    expect(init?.cache).toBe("no-store");
    expect(init?.headers).toMatchObject({ "X-Hotline-Persona": "marco-l2", "Content-Type": "application/json" });
    expect(JSON.parse(String(init?.body))).toEqual({ decision: "approve", reason: "Outage confirmed." });
  });

  it("escapes ids and clamps limits", async () => {
    const fetcher = vi.fn(async (..._: Parameters<typeof fetch>) => json(200, { items: [] }));
    await crm.customer("C-1/../x", { fetcher });
    await crm.searchCustomers("a b", 500, { fetcher });
    await crm.audit(9999, { fetcher });
    expect(fetcher.mock.calls.map((c) => c[0])).toEqual([
      "/api/v1/crm/customers/C-1%2F..%2Fx",
      "/api/v1/crm/customers?q=a%20b&limit=50",
      "/api/v1/crm/audit?limit=200",
    ]);
  });

  it("sends the visitor to the login on 401", async () => {
    const onUnauthorized = vi.fn();
    const fetcher = async () => json(401, { error: "authentication required" });
    await expect(request("GET", "/agents", undefined, { fetcher, onUnauthorized })).rejects.toBeInstanceOf(ApiError);
    expect(onUnauthorized).toHaveBeenCalledOnce();
  });

  it("reads the error code of the contract: read-only, four-eyes, not implemented", async () => {
    const fail = async (status: number, body: unknown) => {
      try {
        await request("POST", "/changes", {}, { fetcher: async () => json(status, body) });
      } catch (e) {
        return e as ApiError;
      }
      throw new Error("no error");
    };
    const readOnly = await fail(403, { error: "read only", code: "read_only" });
    expect(readOnly.readOnly).toBe(true);
    expect(describeError(readOnly)).toContain("Read-only mode");
    expect(describeError(await fail(403, { error: "x", code: "four_eyes" }))).toContain("Four-eyes rule");
    const stub = await fail(501, { error: "not implemented yet", code: "not_implemented" });
    expect(stub.notImplemented).toBe(true);
    expect(describeError(stub)).toContain("not available in this build");
    const bare = await fail(502, null);
    expect(bare.code).toBe("unavailable");
    expect(describeError(bare)).toContain("not connected");
  });

  it("reports a network failure without throwing anything else", async () => {
    const error = await request("GET", "/agents", undefined, {
      fetcher: async () => {
        throw new TypeError("Failed to fetch");
      },
    }).catch((e: unknown) => e);
    expect(error).toBeInstanceOf(ApiError);
    expect(describeError(error)).toContain("cannot be reached");
  });
});

describe("monitoringStatus", () => {
  it("reduces the answer and is null when it cannot tell", async () => {
    const spy = vi.spyOn(globalThis, "fetch");
    spy.mockResolvedValueOnce(json(200, { configured: true, targets: { up: 9, down: 1 }, alerts: [{ name: "A", severity: "critical", since: "x" }] }));
    expect(await monitoringStatus()).toEqual({
      configured: true,
      targets: { up: 9, down: 1 },
      alerts: [{ name: "A", severity: "critical", since: "x" }],
    });
    spy.mockResolvedValueOnce(json(200, { configured: false }));
    expect(await monitoringStatus()).toEqual({ configured: false, targets: { up: 0, down: 0 }, alerts: [] });
    spy.mockResolvedValueOnce(json(503, {}));
    expect(await monitoringStatus()).toBeNull();
    spy.mockRejectedValueOnce(new TypeError("offline"));
    expect(await monitoringStatus()).toBeNull();
  });
});
