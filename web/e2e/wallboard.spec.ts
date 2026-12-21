import type { APIRequestContext, Page } from "@playwright/test";

import { formatCount, formatDuration, formatMoment, formatPercent, formatScore } from "../src/format.ts";
import { parseSnapshot, type Snapshot } from "../src/wallboard/snapshot.ts";
import { expect, test } from "./base.ts";

const control = async (request: APIRequestContext, command: string) =>
  expect((await request.post(`/test/${command}`)).status()).toBe(204);

const snapshot = async (request: APIRequestContext) => parseSnapshot(await (await request.get("/api/v1/snapshot")).text());

/** The page shows exactly what the API reports. */
async function expectFigures(page: Page, s: Snapshot) {
  await expect(page.getByTestId("as-of")).toHaveText(formatMoment(s.asOf));
  const figures = {
    waiting: formatCount(s.queues.reduce((n, q) => n + q.waiting, 0)),
    "service-level": formatPercent(s.today.serviceLevel),
    "abandon-rate": formatPercent(s.today.abandonRate),
    asa: formatDuration(s.today.asaMs),
    aht: formatDuration(s.today.ahtMs),
    occupancy: formatPercent(s.agents.occupancyToday),
    fcr: formatPercent(s.today.firstContactResolution),
    csat: formatScore(s.today.csat),
    offered: formatCount(s.today.offered),
    "agents-interacting": formatCount(s.agents.interacting),
    "agents-idle": formatCount(s.agents.idle),
  };
  for (const [id, value] of Object.entries(figures)) await expect(page.getByTestId(id), id).toHaveText(value);
  for (const q of s.queues) {
    const cells = page.locator(`[data-queue="${q.id}"] td`);
    await expect(cells.nth(0)).toHaveText(formatCount(q.waiting));
    await expect(cells.nth(4)).toHaveText(formatCount(q.today.offered));
    await expect(cells.nth(5)).toHaveText(formatPercent(q.today.serviceLevel));
  }
}

test.beforeEach(({ request }) => control(request, "reset"));

test("shows the snapshot and follows the stream", async ({ page, request }) => {
  await page.goto("/");
  await expect(page.getByTestId("connection")).toHaveText("Live");
  const before = await snapshot(request);
  expect(before.today.offered).toBeGreaterThan(100);
  await expectFigures(page, before);

  // Only the stream can bring this: the page polls after a minute at most.
  await control(request, "advance?minutes=30");
  await expect(page.getByTestId("as-of")).not.toHaveText(formatMoment(before.asOf), { timeout: 5000 });
  const after = await snapshot(request);
  expect(after.today.offered).toBeGreaterThan(before.today.offered);
  await expectFigures(page, after);
});

test("a full simulated day at top speed ends with the right figures", async ({ page, request }) => {
  await page.goto("/");
  await expect(page.getByTestId("connection")).toHaveText("Live");
  // Layout shifts and long tasks would show as flicker or stutter on a wall.
  await page.evaluate(() => {
    const seen = { shift: 0, updates: 0 };
    Object.assign(window, { seen });
    new PerformanceObserver((list) => {
      for (const entry of list.getEntries()) seen.shift += (entry as PerformanceEntry & { value: number }).value;
    }).observe({ type: "layout-shift" });
    const asOf = document.querySelector("[data-testid=as-of]");
    if (asOf) new MutationObserver(() => seen.updates++).observe(asOf, { characterData: true, subtree: true });
  });
  await control(request, "play?step=5");
  await expectFigures(page, await snapshot(request));
  const seen = await page.evaluate(() => (window as unknown as { seen: { shift: number; updates: number } }).seen);
  expect(seen.updates).toBeGreaterThan(50);
  expect(seen.shift).toBeLessThan(0.02);
});

test.describe("connection problems", () => {
  test.use({ allowNetworkErrors: true });

  test("keeps the last figures while offline and catches up afterwards", async ({ page, request }) => {
    await page.goto("/");
    await expect(page.getByTestId("connection")).toHaveText("Live");
    const before = await snapshot(request);

    await control(request, "offline");
    await expect(page.getByTestId("connection")).toHaveText("Reconnecting");
    await expect(page.getByTestId("connection")).toHaveText("Offline");
    await expect(page.getByTestId("connection-note")).toContainText("Showing the last figures received");
    await expectFigures(page, before);

    await control(request, "advance?minutes=15");
    await control(request, "online");
    await expect(page.getByTestId("connection")).toHaveText("Live");
    await expectFigures(page, await snapshot(request));
  });

  test("explains an unreachable service and recovers without a reload", async ({ page, request }) => {
    await control(request, "offline");
    await page.goto("/wallboard");
    await expect(page.getByTestId("connection")).toHaveText("Offline");
    await expect(page.getByTestId("connection-note")).toContainText("There are no figures to show yet");
    await expect(page.getByTestId("waiting")).toHaveText("–");
    await control(request, "online");
    await expect(page.getByTestId("connection")).toHaveText("Live");
  });

  test("tells a service without figures from a broken one", async ({ page }) => {
    await page.route("**/api/v1/snapshot", (route) => route.fulfill({ status: 503, body: "no data yet" }));
    await page.route("**/api/v1/stream", (route) => new Promise(() => void route));
    await page.goto("/");
    await expect(page.getByTestId("connection")).toHaveText("Waiting for figures");
  });
});
