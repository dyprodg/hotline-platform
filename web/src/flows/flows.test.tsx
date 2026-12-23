import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { DebugView, FlowDocument } from "../api/v4.ts";
import { deleteNode, edgePath, nodeEdges } from "./graph.ts";
import { Page } from "./index.tsx";

const FLOW: FlowDocument = {
  id: "flow_inbound_main",
  type: "inbound_voice",
  version: 1,
  state: "draft",
  start: "n1",
  nodes: [
    { id: "n1", type: "entry", x: 40, y: 120, next: "n2" },
    { id: "n2", type: "data_action", x: 220, y: 120, on: { success: "n3", failure: "n4" }, config: { action_id: "da_crm_customer_lookup" } },
    { id: "n3", type: "decision", x: 400, y: 60, config: { cases: [{ when: "flow.segment == 'business'", next: "n4" }], default: "n4" } },
    { id: "n4", type: "transfer_acd", x: 580, y: 120, config: { vq: "VQ_FIBER_TECH_DE" } },
  ],
};

const DEBUG: DebugView = {
  session_id: "dbg_1",
  version: 1,
  current_node: "",
  done: true,
  vars: {},
  steps: [],
  trace: [
    { step_number: 1, node: "n1", node_type: "entry", next: "n2" },
    {
      step_number: 2,
      node: "n2",
      node_type: "data_action",
      next: "n3",
      action_request: { action_id: "da_crm_customer_lookup" },
      action_response: { action_id: "da_crm_customer_lookup", status: 200, latency_ms: 3, outputs: { segment: "business" } },
    },
    { step_number: 3, node: "n4", node_type: "transfer_acd", done: true, effects: ["transfer:VQ_FIBER_TECH_DE"] },
  ],
};

describe("graph helpers", () => {
  it("derives edges like flowengine.NodeEdges", () => {
    expect(nodeEdges(FLOW.nodes[0]!)).toEqual([{ from: "n1", label: "next", to: "n2" }]);
    expect(nodeEdges(FLOW.nodes[1]!).map((e) => e.label)).toEqual(["on.failure", "on.success"]);
    expect(nodeEdges(FLOW.nodes[2]!)).toEqual([
      { from: "n3", label: "case[0]", to: "n4" },
      { from: "n3", label: "default", to: "n4" },
    ]);
    expect(edgePath(FLOW.nodes[0]!, FLOW.nodes[1]!)).toMatch(/^M180,144 C/);
  });

  it("deletes a node and the references to it", () => {
    const left = deleteNode(FLOW.nodes, "n2");
    expect(left.map((n) => n.id)).toEqual(["n1", "n3", "n4"]);
    expect(left[0]!.next).toBeUndefined();
  });
});

describe("Flow Studio (/flows)", () => {
  beforeEach(() => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const ok = (v: unknown) => new Response(JSON.stringify(v), { status: 200 });
      if (url.endsWith("/flows")) {
        return ok([{ id: FLOW.id, type: FLOW.type, has_draft: true, active_version: 1, latest_version: 1, sha256: "abcdef0123456789" }]);
      }
      if (url.endsWith("/flows/meta")) return ok({ node_types: ["entry", "play_prompt", "disconnect"], references: {} });
      if (url.endsWith(`/flows/${FLOW.id}`) && method === "GET") {
        return ok({ id: FLOW.id, draft: FLOW, published: { ...FLOW, state: "published" }, versions: [{ version: 1, sha256: "abcdef0123456789", state: "published" }] });
      }
      if (url.endsWith("/debug/start")) return ok({ ...DEBUG, done: false, current_node: "n1", trace: [] });
      if (url.endsWith("/debug/step")) return ok(DEBUG);
      return new Response(JSON.stringify({ error: "not found", code: "not_found" }), { status: 404 });
    });
  });

  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it("renders the canvas, inspects a node and runs the debugger", async () => {
    render(<Page />);
    expect(await screen.findByTestId("fls-node-n2")).toBeTruthy();
    expect(screen.getByTestId("fls-node-n4")).toBeTruthy();

    fireEvent.click(screen.getByTestId("fls-node-n2"));
    const inspector = screen.getByTestId("fls-inspector");
    expect(within(inspector).getByText("n2")).toBeTruthy();
    expect(within(inspector).getByLabelText("on.success")).toBeTruthy();
    expect(screen.getByTestId("fls-node-n2").getAttribute("class")).toContain("fls-node-sel");

    const dbg = screen.getByTestId("fls-debugger");
    fireEvent.click(within(dbg).getByRole("button", { name: "Start call" }));
    fireEvent.click(await within(dbg).findByRole("button", { name: "Continue" }));
    await waitFor(() => expect(screen.getByTestId("fls-steps").textContent).toContain("HTTP 200"));
    expect(screen.getByText("Call finished.")).toBeTruthy();
    expect(screen.getByTestId("fls-node-n4").getAttribute("class")).toContain("fls-node-vis");
  });
});
