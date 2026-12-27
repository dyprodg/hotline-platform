// The second half of the edu suite against the real crm-service: a pushed
// lesson, the fair-play lock across tabs, and a recorded call that leads to
// missions and to the board.
import AxeBuilder from "@axe-core/playwright";
import type { Page } from "@playwright/test";

import { expect, test } from "./base.ts";

const violations = async (page: Page) => (await new AxeBuilder({ page }).analyze()).violations.map((v) => `${v.id}: ${v.nodes[0]?.target.join(" ")}`);

async function toQuiz(page: Page) {
  await expect(page.getByTestId("edu-module")).toBeVisible();
  while (await page.getByRole("button", { name: "Next card" }).isVisible()) await page.getByRole("button", { name: "Next card" }).click();
  await page.getByRole("button", { name: "Start quiz" }).click();
}

test("Sim Idle pushes a lesson; snoozing keeps it, accepting starts it", async ({ page }) => {
  await page.goto("/edu/workspace");
  await page.getByRole("button", { name: "Sim Idle" }).click();
  const popup = page.getByRole("alertdialog");
  await expect(popup).toContainText("Mandatory lesson");
  await expect(page.getByTestId("edu-countdown")).toHaveText(/^2\d s/); // it counts down
  await popup.getByRole("button", { name: "Snooze / Later" }).click();
  await expect(popup).toBeHidden();
  await expect(page.getByText(/snoozed 1×/)).toBeVisible();

  // Leaving and coming back is the next idle window.
  await page.getByRole("button", { name: "Offline" }).click();
  await expect(page.getByTestId("edu-presence")).toHaveText(/Offline/);
  await page.getByRole("button", { name: "Sim Idle" }).click();
  await popup.getByRole("button", { name: "Accept & Start" }).click();
  await expect(page).toHaveURL(/\/edu\/wbt\/pack_helvetiatel_v1\/wbt_security\?from=workspace$/);
  await page.getByRole("link", { name: "Back to the workspace" }).click();
  await expect(page.getByTestId("edu-presence")).toHaveText(/In training/);
});

test("a quiz closes the lessons in every other tab until it ends", async ({ page, context }) => {
  const reference = await context.newPage();
  await reference.goto("/edu/wbt/wbt_billing");
  await expect(reference.getByRole("button", { name: "Next card" })).toBeVisible();
  await page.goto("/edu/wbt/pack_helvetiatel_v1/wbt_roaming");
  await toQuiz(page);

  await expect(reference.getByTestId("edu-locked").first()).toContainText("A quiz is running in another tab");
  await expect(reference.getByRole("button", { name: "Next card" })).toBeHidden();
  expect(await violations(reference)).toEqual([]);
  await expect(page.getByTestId("edu-locked")).toHaveCount(0);
  // A page opened during the quiz is closed as well.
  const late = await context.newPage();
  await late.goto("/edu/quests");
  await expect(late.getByTestId("edu-locked")).toBeVisible();

  await page.getByRole("button", { name: /Cancel the quiz/ }).click();
  await expect(reference.getByRole("button", { name: "Next card" })).toBeVisible();
  await expect(late.getByRole("heading", { name: "Catalog Quests" })).toBeVisible();

  // Closing the tab ends its quiz, too.
  await toQuiz(page);
  await expect(reference.getByTestId("edu-locked").first()).toBeVisible();
  await page.close();
  await expect(reference.getByTestId("edu-locked")).toHaveCount(0);
});

test("a ready agent takes a call that is recorded, replayed and turned into missions", async ({ page }, info) => {
  await page.goto("/edu/workspace");
  await page.getByRole("button", { name: "Ready" }).click();
  await page.getByTestId("edu-incoming").getByRole("link", { name: "Answer" }).click();
  await expect(page.getByTestId("edu-timer")).toBeVisible();
  await expect(page).toHaveURL(/\/edu\/desk\?scenario=scn_\w+$/);
  await page.getByLabel("Your reply").fill("No idea.");
  await page.getByLabel("Your reply").press("Enter");
  await expect(page.getByText("Tip:")).toBeVisible();
  await page.getByRole("button", { name: "End call now" }).click();
  await expect(page.getByTestId("edu-scorecard")).toContainText(/This call has assigned \d mission/);

  await page.getByRole("link", { name: "Replay this call" }).click();
  const replay = page.getByTestId("edu-recording");
  await expect(replay).toContainText("✗ Rubric miss");
  await expect(replay.getByRole("log")).toContainText("No idea.");
  expect(await violations(page)).toEqual([]);
  await page.screenshot({ fullPage: true, path: info.outputPath("transcripts.png") });
  const done = page.getByRole("button", { name: /^Mark as done/ });
  const before = await done.count();
  await done.first().click();
  await expect(done).toHaveCount(before - 1);

  await page.getByRole("link", { name: "Board", exact: true }).click();
  await page.getByRole("button", { name: "Pseudonymised learners" }).click();
  await expect(page.getByTestId("edu-matrix")).toContainText(/Agent [0-9A-F]{8}/);
  const learner = await page.evaluate(() => localStorage.getItem("edu.learner"));
  expect(await page.content()).not.toContain(learner!);
  await page.screenshot({ fullPage: true, path: info.outputPath("board.png") });
});
