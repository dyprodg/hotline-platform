// The browser must arrive at the same figures as Go. hotline-sim writes both
// the Parquet file and, with -kpis, the figures internal/kpi computes.
import { readFileSync } from "node:fs";

import type { Page } from "@playwright/test";

import { formatCount, formatDuration, formatPercent, formatScore } from "../src/format.ts";
import { expect, test } from "./base.ts";

interface QueueFigures {
  offered: number;
  answered: number;
  abandoned: number;
  transfers: number;
  overflow: number;
  serviceLevel: number;
  abandonRate: number;
  asaMs: number;
  ahtMs: number;
}
interface HotlineFigures extends QueueFigures {
  occupancy: number;
  firstContactResolution: number;
  csat: number;
}
interface Summary {
  total: HotlineFigures;
  queues: Record<string, QueueFigures>;
  days: Record<string, HotlineFigures>;
  queuesByDay: Record<string, Record<string, QueueFigures>>;
}

const fixture = (name: string) => new URL(`fixtures/${name}`, import.meta.url).pathname;
const summary = (name: string) => JSON.parse(readFileSync(fixture(`${name}.json`), "utf8")) as Summary;

async function expectTiles(page: Page, queue: QueueFigures, hotline: HotlineFigures) {
  const figures = {
    offered: formatCount(queue.offered),
    "service-level": formatPercent(queue.serviceLevel),
    "abandon-rate": formatPercent(queue.abandonRate),
    asa: formatDuration(queue.asaMs),
    aht: formatDuration(queue.ahtMs),
    occupancy: formatPercent(hotline.occupancy),
    fcr: formatPercent(hotline.firstContactResolution),
    csat: formatScore(hotline.csat),
  };
  for (const [id, value] of Object.entries(figures)) await expect(page.getByTestId(id), id).toHaveText(value);
}

async function expectQueues(page: Page, queues: Record<string, QueueFigures>) {
  await expect(page.locator("[data-queue]")).toHaveCount(Object.keys(queues).length);
  for (const [id, q] of Object.entries(queues)) {
    const cells = page.locator(`[data-queue="${id}"] td`);
    await expect(cells.nth(0)).toHaveText(formatCount(q.offered));
    await expect(cells.nth(1)).toHaveText(formatCount(q.answered));
    await expect(cells.nth(2)).toContainText(formatPercent(q.serviceLevel));
    await expect(cells.nth(4)).toHaveText(formatPercent(q.abandonRate));
    await expect(cells.nth(5)).toHaveText(formatDuration(q.asaMs));
    await expect(cells.nth(6)).toHaveText(formatDuration(q.ahtMs));
    await expect(cells.nth(7)).toHaveText(formatCount(q.transfers));
    await expect(cells.nth(8)).toHaveText(formatCount(q.overflow));
  }
}

test("computes the same figures as Go, in total and filtered", async ({ page }) => {
  const go = summary("normal-week");
  expect(go.total.offered).toBeGreaterThan(9000);
  await page.goto("/report");
  await expectTiles(page, go.total, go.total);
  await expectQueues(page, go.queues);

  const [day, figures] = Object.entries(go.days)[1]!;
  await page.getByRole("combobox", { name: "Day" }).selectOption(day);
  await expectTiles(page, figures, figures);
  await expectQueues(page, go.queuesByDay[day]!);
  await expect(page.getByText("Contacts per hour")).toBeVisible();

  await page.getByRole("combobox", { name: "Queue" }).selectOption("q-expert");
  await expectTiles(page, go.queuesByDay[day]!["q-expert"]!, figures);
  await expect(page.getByText("whole hotline", { exact: true })).toHaveCount(3);

  await page.getByRole("combobox", { name: "Day" }).selectOption("");
  await expectTiles(page, go.queues["q-expert"]!, go.total);
});

test("opens a file from the visitor's disk", async ({ page }) => {
  const go = summary("outage");
  await page.goto("/report");
  await expect(page.getByTestId("source")).toHaveText("Sample: Normal week");
  await page.getByTestId("file").setInputFiles(fixture("outage.parquet"));
  await expect(page.getByTestId("source")).toHaveText("outage.parquet: Outage monday");
  await expectTiles(page, go.total, go.total);
  await expectQueues(page, go.queues);

  // Files that are no report leave the current one in place.
  await page.getByTestId("file").setInputFiles({ name: "a.parquet", mimeType: "", buffer: Buffer.from("hello") });
  await expect(page.getByRole("alert")).toHaveText("This is not a Parquet file.");
  await page.getByTestId("file").setInputFiles({ name: "b.parquet", mimeType: "", buffer: Buffer.from("PAR1 broken PAR1") });
  await expect(page.getByRole("alert")).toHaveText("The file is damaged or cannot be read.");
  await expectTiles(page, go.total, go.total);

  await page.getByRole("button", { name: "Back to the sample" }).click();
  await expectTiles(page, summary("normal-week").total, summary("normal-week").total);
});
