import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/preact";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { Dataset, Engine, Report } from "../src/report/engine.ts";
import type { Filter } from "../src/report/sql.ts";

import { niceStep } from "../src/report/chart.tsx";
import { FileError } from "../src/report/errors.ts";
import { ReportPage } from "../src/report/view.tsx";

// The real engine needs a worker and WebAssembly; the end-to-end tests cover it.

const queue = { offered: 100, answered: 90, abandoned: 10, transfers: 1, overflow: 2, serviceLevel: 0.7, abandonRate: 0.1, asaMs: 12_000, ahtMs: 300_000 };
const outcome = { contacts: 95, firstContactResolution: 0.77, repeatShare: 0.09, csat: 4, surveys: 30 };
const dataset: Dataset = { scenario: "normal-week", days: ["2026-01-05", "2026-01-06"], queues: ["q-billing", "q-sales"] };

const report = (filter: Filter): Report => ({
  filter,
  unit: filter.day ? "hour" : "day",
  totals: { ...queue, ...outcome, occupancy: 0.6, offered: filter.queue ? 40 : 100 },
  queues: [{ ...queue, key: "q-billing", slTarget: 0.8, slThresholdMs: 20_000 }],
  time: [
    { ...queue, key: filter.day ? "10" : "2026-01-05" },
    { ...queue, key: filter.day ? "11" : "2026-01-06", serviceLevel: null },
  ],
  intents: [{ ...outcome, key: "billing" }],
});

const engine = { load: vi.fn<Engine["load"]>(), report: vi.fn<Engine["report"]>() };
const start = async () => engine;
const text = (id: string) => screen.getByTestId(id).textContent;

beforeEach(() => {
  engine.load.mockReset().mockResolvedValue(dataset);
  engine.report.mockReset().mockImplementation(async (filter) => report(filter));
  vi.stubGlobal("fetch", vi.fn(async () => new Response("PAR1")));
});
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

async function open() {
  render(<ReportPage start={start} />);
  await waitFor(() => expect(text("offered")).toBe("100"));
}

describe("ReportPage", () => {
  it("loads the sample and shows its figures", async () => {
    render(<ReportPage start={start} />);
    expect(text("report-status")).toContain("Loading");
    expect(text("service-level")).toBe("–");
    await waitFor(() => expect(text("service-level")).toBe("70.0%"));
    expect(text("source")).toBe("Sample: Normal week");
    expect(text("period")).toBe("5–6 Jan 2026");
    expect(text("report-status")).toBe("");
    const row = within(screen.getByTestId("queues")).getByRole("row", { name: /Billing/ });
    expect(row.textContent).toContain("80% in 20s");
    expect(row.textContent).toContain("below target");
  });

  it("filters by queue and marks figures that have no queue", async () => {
    await open();
    expect(screen.queryByText("whole hotline")).toBeNull();
    fireEvent.change(screen.getByLabelText("Queue"), { target: { value: "q-billing" } });
    await waitFor(() => expect(text("offered")).toBe("40"));
    expect(engine.report).toHaveBeenLastCalledWith({ day: null, queue: "q-billing" }, dataset.days);
    expect(screen.getAllByText("whole hotline")).toHaveLength(3);
  });

  it("switches to hours when one day is selected", async () => {
    await open();
    expect(screen.getByText("Contacts per day")).toBeTruthy();
    fireEvent.change(screen.getByLabelText("Day"), { target: { value: "2026-01-06" } });
    await waitFor(() => expect(screen.getByText("Contacts per hour")).toBeTruthy());
  });

  it("shows the newest selection when an older one answers late", async () => {
    await open();
    let late = (_: Report) => {};
    engine.report.mockImplementationOnce(() => new Promise((resolve) => (late = resolve)));
    fireEvent.change(screen.getByLabelText("Queue"), { target: { value: "q-billing" } });
    fireEvent.change(screen.getByLabelText("Queue"), { target: { value: "" } });
    await waitFor(() => expect(text("report-status")).toBe(""));
    late(report({ day: null, queue: "q-billing" }));
    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(text("offered")).toBe("100");
  });

  it("opens a file, and keeps the old report when it is not one", async () => {
    await open();
    const choose = (name: string) => {
      const input = screen.getByTestId("file");
      Object.defineProperty(input, "files", { value: [new File(["PAR1"], name)], configurable: true });
      fireEvent.change(input);
    };
    engine.load.mockRejectedValueOnce(new FileError("This is not a Parquet file."));
    choose("wrong.parquet");
    await waitFor(() => expect(screen.getByRole("alert").textContent).toBe("This is not a Parquet file."));
    expect(text("source")).toBe("Sample: Normal week");
    expect(text("offered")).toBe("100");

    engine.load.mockResolvedValueOnce({ ...dataset, scenario: "outage-monday" });
    choose("mine.parquet");
    await waitFor(() => expect(text("source")).toBe("mine.parquet: Outage monday"));
    expect(screen.queryByRole("alert")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Back to the sample" }));
    await waitFor(() => expect(text("source")).toContain("Sample"));
  });

  it("explains a missing sample and a failed engine", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response("", { status: 404 })));
    render(<ReportPage start={start} />);
    await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("sample report is not available"));
    cleanup();
    vi.stubGlobal("fetch", vi.fn(async () => new Response("PAR1")));
    render(<ReportPage start={() => Promise.reject(new Error("no wasm"))} />);
    await waitFor(() => expect(screen.getByRole("alert").textContent).toContain("could not be loaded"));
  });

  it("reads chart values with the arrow keys", async () => {
    await open();
    const chart = screen.getByRole("img", { name: /Service level per day/ });
    const tooltip = chart.parentElement!.querySelector(".tooltip")!;
    fireEvent.keyDown(chart, { key: "ArrowRight" });
    expect(tooltip.textContent).toContain("70.0%");
    fireEvent.keyDown(chart, { key: "End" });
    expect(tooltip.textContent).toContain("–");
    fireEvent.keyDown(chart, { key: "Escape" });
    expect(tooltip.textContent).toBe("");
  });
});

it("chooses round axis steps", () => {
  expect([0, 1, 7, 18, 40, 410, 2300].map((max) => niceStep(max))).toEqual([1, 1, 2, 5, 10, 200, 1000]);
});
