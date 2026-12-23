import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { RoutingConfig, VersionRecord } from "../api/v4.ts";
import { Page } from "./index.tsx";

const config = (emergency: boolean): RoutingConfig => ({
  skills: [{ id: "fiber", name: "Fiber Diagnostics", category: "technical" }],
  languages: [{ code: "de", name: "Deutsch" }],
  wrap_up_codes: [],
  queues: [
    {
      id: "VQ_FIBER_TECH_DE",
      name: "Fiber Technical Support (DE)",
      channel: "voice",
      method: "ring_routing",
      sl_target_pct: 80,
      sl_target_sec: 20,
      acw_sec: 30,
      aging: { every_sec: 30, step: 1, max: 5 },
      required_skills: ["fiber", "de"],
      languages: ["de"],
      rings: [
        { ring: 1, label: "Ring 1 (Expert)", wait_threshold_sec: 0, min_proficiency: 4 },
        { ring: 2, label: "Ring 2 (Standard)", wait_threshold_sec: 20, min_proficiency: 3 },
      ],
      emergency_group: "eg_fiber_outage",
    },
  ],
  schedule_groups: [],
  capacity: {
    voice: { max_concurrent: 1, interruptible: false },
    chat: { max_concurrent: 3, interruptible: true },
    email: { max_concurrent: 5, interruptible: true },
  },
  emergency_groups: [
    { id: "eg_fiber_outage", name: "Fiber Regional Outage", scope: "queue", queue_ids: ["VQ_FIBER_TECH_DE"], active: emergency, reason: emergency ? "Fibre cut" : "" },
  ],
});

let emergency = false;
let requests: { method: string; url: string; body?: unknown }[] = [];

beforeEach(() => {
  emergency = false;
  requests = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    requests.push({ method, url, body });
    const ok = (v: unknown) => new Response(JSON.stringify(v), { status: 200 });
    const active: VersionRecord = { version: emergency ? 2 : 1, sha256: "abcdef0123456789", author: "seed", published_at: "2026-12-23T08:00:00Z", config: config(emergency) };
    if (url.endsWith("/routing/config")) {
      return ok({ active, draft: config(emergency), versions: [{ ...active, config: undefined }] });
    }
    if (method === "PUT" && url.endsWith("/routing/draft")) return ok({ draft: body, validation: { valid: true, errors: [] } });
    if (method === "POST" && url.endsWith("/routing/publish")) return ok({ ...active, version: 3 });
    if (method === "POST" && url.endsWith("/routing/emergency")) {
      emergency = (body as { active: boolean }).active;
      return ok({ ...active, version: 2 });
    }
    return new Response(JSON.stringify({ error: "not found", code: "not_found" }), { status: 404 });
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("/routing", () => {
  it("edits a ring threshold, publishes the draft and toggles the emergency banner", async () => {
    render(<Page />);
    await screen.findByTestId("rt-queue-editor");
    expect(screen.getByText(/Ring-Routing \(expanding rings\)/)).toBeTruthy();

    fireEvent.input(screen.getByLabelText("Ring 2 wait threshold"), { target: { value: "35" } });
    fireEvent.click(screen.getByRole("button", { name: "Publish" }));
    await screen.findByText(/Published v3/);
    const put = requests.find((r) => r.method === "PUT");
    expect((put?.body as RoutingConfig).queues[0]?.rings?.[1]?.wait_threshold_sec).toBe(35);

    fireEvent.click(screen.getByRole("tab", { name: "Emergency" }));
    fireEvent.click(await screen.findByTestId("rt-switch-eg_fiber_outage"));
    expect(await screen.findByTestId("rt-emergency-banner")).toBeTruthy();
    await waitFor(() => expect(requests.some((r) => r.url.endsWith("/routing/emergency"))).toBe(true));
  });
});
