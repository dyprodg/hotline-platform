import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { AdherenceSnapshot, AgentAdherence } from "../api/v4.ts";
import { Page, scaleX } from "./index.tsx";

const metrics = {
  scheduled_sec: 21600,
  out_of_adherence_sec: 900,
  excused_sec: 0,
  scheduled_productive_sec: 18000,
  actual_productive_sec: 17100,
  adherence_pct: 95.8,
  conformance_pct: 95,
};

function agent(id: string, name: string, pseudo: boolean): AgentAdherence {
  return {
    agent_id: pseudo ? `agent-${id.slice(-2)}` : id,
    name: pseudo ? `Agent ${id.slice(-2).toUpperCase()}7F` : name,
    team_id: "team_zh_fiber",
    planning_group_id: "pg_voice_de",
    current_severity: "late_break_return",
    current_presence: "BREAK",
    current_routing: "OFF_QUEUE",
    metrics,
    timeline: {
      agent_id: id,
      name,
      planned: [
        { start: "2026-12-23T08:00:00Z", end: "2026-12-23T10:00:00Z", activity: "on_queue" },
        { start: "2026-12-23T10:00:00Z", end: "2026-12-23T10:15:00Z", activity: "break" },
      ],
      actual: [
        { start: "2026-12-23T08:00:00Z", end: "2026-12-23T10:00:00Z", presence: "ON_QUEUE", routing: "IDLE" },
        { start: "2026-12-23T10:00:00Z", end: "2026-12-23T10:20:00Z", presence: "BREAK", routing: "OFF_QUEUE" },
      ],
      comparison: [
        {
          start: "2026-12-23T10:15:00Z",
          end: "2026-12-23T10:20:00Z",
          planned: "on_queue",
          actual_presence: "BREAK",
          actual_routing: "OFF_QUEUE",
          severity: "late_break_return",
          in_adherence: false,
          exception_id: "exc-1",
          duration_seconds: 300,
        },
      ],
    },
    exceptions: [
      {
        id: "exc-1",
        agent_id: id,
        severity: "late_break_return",
        start: "2026-12-23T10:15:00Z",
        end: "2026-12-23T10:20:00Z",
        duration_sec: 300,
        planned_activity: "on_queue",
        actual_presence: "BREAK",
        actual_routing: "OFF_QUEUE",
        excused: false,
      },
    ],
  };
}

function snapshot(pseudo: boolean): AdherenceSnapshot {
  return {
    window_start: "2026-12-23T06:00:00Z",
    window_end: "2026-12-23T12:00:00Z",
    pseudonymized: pseudo,
    tolerance_sec: 60,
    overall: metrics,
    agents: [agent("a-zh-01", "Lena Meier", pseudo)],
    by_team: [{ id: "team_zh_fiber", agent_count: 1, metrics, exception_count: 1, excused_count: 0 }],
    by_planning_group: [],
    open_exceptions: 1,
    pending_adjustments: 0,
  };
}

let requests: { method: string; url: string; body?: unknown }[] = [];

beforeEach(() => {
  requests = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    requests.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    if (url.includes("/rta/snapshot")) {
      return new Response(JSON.stringify(snapshot(url.includes("pseudonymize=1"))), { status: 200 });
    }
    if (url.endsWith("/rta/reason-codes")) {
      return new Response(JSON.stringify(["medical", "technical_issue"]), { status: 200 });
    }
    if (url.endsWith("/rta/adjustments")) return new Response("[]", { status: 200 });
    if (method === "POST" && url.includes("/excuse")) {
      return new Response(JSON.stringify({ exception: { id: "exc-1", excused: true } }), { status: 200 });
    }
    return new Response(JSON.stringify({ error: "not found", code: "not_found" }), { status: 404 });
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("/adherence", () => {
  it("maps time onto the timeline width", () => {
    const start = Date.parse("2026-12-23T06:00:00Z");
    const end = Date.parse("2026-12-23T12:00:00Z");
    expect(scaleX("2026-12-23T09:00:00Z", start, end)).toBe(360);
    expect(scaleX("2026-12-23T01:00:00Z", start, end)).toBe(0);
  });

  it("names agents by default, pseudonymizes on request and excuses an exception", async () => {
    render(<Page />);
    expect(await screen.findByText("Lena Meier")).toBeTruthy();
    expect(screen.getByText("Named (namentlich)")).toBeTruthy();

    fireEvent.click(screen.getByTestId("adh-pseudo"));
    await waitFor(() => expect(screen.queryByText("Lena Meier")).toBeNull());
    expect(requests.some((r) => r.url.includes("pseudonymize=1"))).toBe(true);

    fireEvent.click(screen.getByTestId("adh-pseudo"));
    const name = await screen.findByText("Lena Meier");
    const row = name.closest("li") as HTMLElement;
    fireEvent.click(within(row).getByRole("button", { name: /Excuse Late from break of Lena Meier/ }));
    const dialog = await screen.findByTestId("adh-excuse");
    fireEvent.click(within(dialog).getByRole("button", { name: "Excuse" }));
    await waitFor(() => expect(requests.some((r) => r.method === "POST" && r.url.endsWith("/rta/exceptions/exc-1/excuse"))).toBe(true));
    const post = requests.find((r) => r.method === "POST");
    expect(post?.body).toEqual({ reason_code: "medical", note: "" });
  });
});
