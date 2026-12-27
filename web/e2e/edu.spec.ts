// The edu suite against the real crm-service: a call with Pause & Learn, a
// module on its own, and a pack that goes out as a file and comes back.
import { readFile } from "node:fs/promises";

import AxeBuilder from "@axe-core/playwright";
import type { Page } from "@playwright/test";

import { expect, test } from "./base.ts";

const violations = async (page: Page) => (await new AxeBuilder({ page }).analyze()).violations.map((v) => `${v.id}: ${v.nodes[0]?.target.join(" ")}`);

/** Reads the cards of the open module and picks the right answers. */
async function passModule(page: Page, module: string) {
  const pack = (await (await page.request.get("/api/v1/crm/edu/packs/pack_helvetiatel_v1")).json()) as {
    wbt_modules: { id: string; cards: unknown[]; quiz: { correct_index: number }[] }[];
  };
  const { cards, quiz } = pack.wbt_modules.find((m) => m.id === module)!;
  for (let i = 1; i < cards.length; i++) await page.getByRole("button", { name: "Next card" }).click();
  await page.getByRole("button", { name: "Start quiz" }).click();
  for (const [i, q] of quiz.entries()) {
    await page.getByTestId("edu-module").getByRole("group").nth(i).getByRole("radio").nth(q.correct_index).check();
  }
  await page.getByRole("button", { name: "Check answers" }).click();
  await expect(page.getByRole("heading", { name: /✓ Passed: 100 %/ })).toBeVisible();
}

test("a call with Pause & Learn ends in a scorecard without a penalty", async ({ page }, info) => {
  const shot = (name: string) => page.screenshot({ fullPage: true, path: info.outputPath(`${name}.png`) });
  await page.goto("/edu");
  await page.getByRole("link", { name: /Take a call/ }).click();
  await page.getByRole("radio", { name: /TV Box/ }).check();
  await page.getByLabel("Language").selectOption("en");
  await page.getByLabel("Temper").selectOption("impatient");
  await page.getByLabel("Difficulty").selectOption("intermediate");
  await page.getByRole("button", { name: "Answer the call" }).click();
  await expect(page.getByRole("log")).toContainText("black screen");

  await page.getByRole("button", { name: /Pause & Learn/ }).click();
  await expect(page.getByTestId("edu-timer")).toContainText("Clock frozen");
  const frozen = await page.getByRole("timer").textContent();
  await shot("paused");
  await passModule(page, "wbt_diagnostics");
  expect(await violations(page)).toEqual([]);
  await expect(page.getByRole("timer")).toHaveText(frozen!);
  await page.getByRole("button", { name: /Resume with Hint Card/ }).click();
  await expect(page.getByTestId("edu-hint")).toBeVisible();

  // A reload finds the call again, with its hint card.
  await page.reload();
  await expect(page.getByTestId("edu-hint")).toBeVisible();

  const say = async (text: string, action?: string) => {
    if (action) await page.getByRole("button", { name: action }).click();
    await page.getByLabel("Your reply").fill(text);
    await page.getByLabel("Your reply").press("Enter");
  };
  await say("May I have your postcode and date of birth to verify you?", "Verify identity");
  await expect(page.getByRole("log")).toContainText("8400 Winterthur");
  await shot("call");
  await say("Does the internet still work?");
  await expect(page.getByRole("log")).toContainText("It is just the TV");
  await say("I will restart the box now. Your recordings stay.", "Restart TV Box");
  await page.getByRole("button", { name: "Show my scorecard" }).click();
  await expect(page.getByTestId("edu-scorecard")).toContainText("With learning aid — no penalty");
  await expect(page.getByTestId("edu-scorecard")).toContainText("100 / 100");
  expect(await violations(page)).toEqual([]);
  await shot("scorecard");

  // The quest it belongs to has moved on, and its boss call is open now.
  await page.getByRole("link", { name: "Back to the quests" }).click();
  const quest = page.getByRole("region", { name: "Internet und TV entstören" });
  await expect(quest.getByRole("meter")).toHaveAttribute("aria-valuenow", "60");
  await expect(quest.locator('[data-boss="true"]')).toHaveAttribute("data-locked", "false");
  await shot("quests");
});

test("a caller who hears nothing asks and gets impatient", async ({ page }, info) => {
  await page.goto("/edu/desk");
  await page.getByRole("radio", { name: /TV Box/ }).check();
  await page.getByLabel("Language").selectOption("en");
  await page.getByLabel("Temper").selectOption("angry");
  await page.getByLabel("Difficulty").selectOption("advanced"); // speaks up every 9 s
  await expect(page.getByRole("checkbox", { name: /Caller impatience/ })).toBeChecked();
  await page.getByRole("button", { name: "Answer the call" }).click();
  await expect(page.getByRole("log")).toContainText("Are you still there?");
  await expect(page.getByTestId("edu-silence")).toHaveAttribute("data-level", "breach");
  await expect(page.getByText("Patience 45 %")).toBeVisible();
  expect(await violations(page)).toEqual([]);
  await page.screenshot({ fullPage: true, path: info.outputPath("silence.png") });
});

test("a module runs on its own from the quests", async ({ page }) => {
  await page.goto("/edu/quests");
  await page.getByRole("button", { name: /^Learn: / }).first().click();
  await passModule(page, "wbt_roaming");
  await page.getByRole("button", { name: "Back to the quests" }).click();
  await expect(page.getByRole("meter").first()).toHaveAttribute("aria-valuenow", "20");
});

test.describe("authoring", () => {
  // The refused import (422) is the point; the browser logs it as an error.
  test.use({ allowNetworkErrors: true });

  test("a pack is exported, changed, imported, edited and deleted", async ({ page }, info) => {
    await page.goto("/edu/studio");
    const [download] = await Promise.all([page.waitForEvent("download"), page.getByRole("link", { name: /Export pack JSON/ }).click()]);
    expect(download.suggestedFilename()).toBe("pack_helvetiatel_v1.json");
    const pack = JSON.parse(await readFile(await download.path(), "utf8")) as { id: string; client: string; products: { name: string }[] };
    pack.id = "pack_e2e_v1";
    pack.client = "Alpen Test AG";

    await page.getByRole("button", { name: "Import & AI" }).click();
    await expect(page.getByRole("textbox", { name: "Generator prompt" })).toHaveValue(/edu-pack\.v1/);
    expect(await violations(page)).toEqual([]);
    await page.getByLabel("Pack JSON").fill(JSON.stringify({ ...pack, products: [{ ...pack.products[0], name: "" }, ...pack.products.slice(1)] }));
    await page.getByRole("button", { name: "Import pack" }).click();
    await expect(page.getByText("products[0].name", { exact: true })).toBeVisible();
    expect(await violations(page)).toEqual([]);
    await page.screenshot({ fullPage: true, path: info.outputPath("import.png") });
    await page.getByLabel("Pack JSON").fill(JSON.stringify(pack));
    await page.getByRole("button", { name: "Import pack" }).click();
    await expect(page.getByRole("combobox", { name: "Pack", exact: true })).toHaveValue("pack_e2e_v1");

    await page.getByRole("button", { name: /prod_mobile_unlimited/ }).click();
    await page.getByLabel("Name", { exact: true }).fill("");
    await expect(page.getByText(/Errors: 1/)).toBeVisible();
    await expect(page.getByRole("button", { name: "Save product" })).toBeDisabled();
    await page.screenshot({ fullPage: true, path: info.outputPath("studio.png") });
    await page.getByLabel("Name", { exact: true }).fill("Alpen Mobile");
    await page.getByRole("button", { name: "Save product" }).click();
    await expect(page.getByText("✓ Saved.")).toBeVisible();

    page.on("dialog", (d) => void d.accept());
    await page.getByRole("button", { name: "Import & AI" }).click();
    await page.getByRole("button", { name: "Delete pack_e2e_v1" }).click();
    await expect(page.getByRole("combobox", { name: "Pack", exact: true })).toHaveValue("pack_helvetiatel_v1");
  });
});
