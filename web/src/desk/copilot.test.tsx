import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { DialogTurn } from "../api/arena.ts";
import type { CopilotAdvice } from "../api/flex.ts";
import { Copilot, fillHeight } from "./copilot.tsx";

const advice: CopilotAdvice = {
  language: "fr",
  sentiment: -0.6,
  sentiment_label: "negative",
  markers: [{ marker: "churn_intent", evidence: "résili" }],
  next_best_action: {
    id: "retention_offer",
    title: "Offer retention: CHF 15 loyalty credit and a plan review",
    why: ["churn_intent: “résili”", "sentiment -0.60"],
    script: "Je comprends votre agacement. Pour votre fidélité, je vous crédite CHF 15.",
    policy_refs: ["POL-RET-LOYALTY-15"],
    confidence: 0.8,
  },
  wrapups: [
    { code: "retention_saved", label: "Retention Saved (Churn Prevented)", confidence: 0.6, why: "churn_intent" },
    { code: "cancellation_processed", label: "Cancellation Processed", confidence: 0.2, why: "churn_intent" },
  ],
  engine: "rule-based, explainable (DE/FR/IT lexicon, no model call)",
  cost_chf: 0,
};

const turns: DialogTurn[] = [
  { index: 0, speaker: "agent", text: "Bonjour, HelvetiaTel.", at: "2026-12-23T09:00:00Z" },
  { index: 1, speaker: "customer", text: "Je veux résilier, c'est inadmissible!", at: "2026-12-23T09:00:05Z" },
];

let sent: unknown[] = [];

beforeEach(() => {
  sent = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    if (String(input).endsWith("/copilot/suggest")) {
      sent.push(JSON.parse(String(init?.body)));
      return new Response(JSON.stringify(advice), { status: 200 });
    }
    return new Response("{}", { status: 404 });
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("desk copilot", () => {
  it("maps sentiment onto the thermometer", () => {
    expect(fillHeight(-1)).toBe(0);
    expect(fillHeight(0)).toBe(60);
    expect(fillHeight(1)).toBe(120);
    expect(fillHeight(3)).toBe(120);
  });

  it("shows sentiment, the next best action and two one-click wrap-ups", async () => {
    const onPick = vi.fn();
    const { container } = render(<Copilot turns={turns} onPick={onPick} picked="info_only" />);
    const nba = await screen.findByTestId("cop-nba");
    expect(nba.textContent).toContain("Offer retention");
    expect(within(nba).getAllByRole("listitem")).toHaveLength(2);
    expect(nba.querySelector("blockquote")?.getAttribute("lang")).toBe("fr");
    expect(screen.getByTestId("cop-thermo").getAttribute("aria-label")).toBe("Caller sentiment -0.60, negative");
    expect(screen.getByText(/CHF 0\.00/)).toBeTruthy();
    const group = screen.getByRole("group", { name: "Suggested wrap-up codes" });
    const buttons = within(group).getAllByRole("button");
    expect(buttons).toHaveLength(2);
    fireEvent.click(buttons[0] as HTMLElement);
    expect(onPick).toHaveBeenCalledWith("retention_saved");
    expect(sent[0]).toEqual({ transcript: turns.map((t) => ({ speaker: t.speaker, text: t.text })) });
    expect(container.querySelector("[style]")).toBeNull();
  });

  it("says so when the copilot is unavailable", async () => {
    vi.restoreAllMocks();
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("{}", { status: 500 }));
    render(<Copilot turns={turns} onPick={() => undefined} />);
    await waitFor(() => expect(screen.getByText("Copilot unavailable.")).toBeTruthy());
  });
});
