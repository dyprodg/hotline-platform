// The demo, recorded: every CI run keeps a fresh video of this storyline in
// the web-reports artifact (project "demo", video on). It doubles as an end
// to end test: wallboard and AI deflection → traffic flow → Call Lab router
// fault and MCP inspector → Customer 360 diagnostics → second-level decision
// and the audit chain.
import type { Page } from "@playwright/test";

import { expect, test } from "./base.ts";
import { actAs } from "./workspace.ts";

// Pauses so a viewer can follow; the test itself does not need them.
const beat = (page: Page, ms = 900) => page.waitForTimeout(ms);

test("demo: from a ringing phone to a verified audit chain", async ({ page, request }) => {
  test.setTimeout(120_000);
  expect((await request.post("/test/reset")).status()).toBe(204);

  // 1. The live wallboard, and what AI deflection buys.
  await page.goto("/");
  await expect(page.getByTestId("connection")).toHaveText("Live");
  await page.getByRole("heading", { name: "What AI deflection buys you" }).scrollIntoViewIfNeeded();
  await beat(page);
  const slider = page.getByLabel(/Contacts the level-1 voice AI resolves/);
  for (const value of ["10", "20", "30", "40", "50"]) {
    await slider.fill(value);
    await beat(page, 400);
  }
  await expect(page.getByTestId("deflection-share")).toHaveText("50%");

  // 2. The traffic flow, with the stream moving.
  await page.getByRole("link", { name: "Flow", exact: true }).click();
  await expect(page.getByTestId("flow-connection")).toHaveText("Live");
  for (let i = 0; i < 4; i++) {
    expect((await request.post("/test/advance?minutes=5")).status()).toBe(204);
    await beat(page, 1200);
  }
  await page.getByRole("button", { name: /^Second-level queue/ }).click();
  await beat(page);

  // 3. Call Lab: the router fault, and the MCP inspector with its policy trace.
  await page.getByRole("link", { name: "Call Lab", exact: true }).click();
  await page.getByRole("button", { name: "Run Router fault" }).click();
  await expect(page.getByTestId("mcp-inspector")).toBeVisible();
  await beat(page);
  const policyCall = page.locator(".tool-call", { hasText: "Policy" }).first();
  if (await policyCall.count()) await policyCall.click();
  await page.getByTestId("mcp-inspector").scrollIntoViewIfNeeded();
  await expect(page.getByTestId("mcp-inspector").getByTestId("trace")).toBeVisible();
  await beat(page, 1500);

  // 4. Customer 360: diagnostics on the router.
  await page.getByRole("link", { name: /in Customer 360$/ }).click();
  await expect(page.getByTestId("customer-360")).toBeVisible();
  const router = page.locator("[data-testid^=device-]").first();
  await router.scrollIntoViewIfNeeded();
  await router.getByRole("button", { name: /^Run diagnostics/ }).click();
  await expect(router.getByTestId("diagnostics")).toBeVisible();
  await beat(page, 1500);

  // 5. Second level: a specialist decides, the audit chain is verified.
  await page.getByRole("link", { name: "2nd Level", exact: true }).click();
  await actAs(page, "Level 2 specialist");
  await page.getByRole("button", { name: /^Review case / }).first().click();
  await expect(page.getByTestId("counter-check")).toBeVisible();
  await page.getByTestId("counter-check").scrollIntoViewIfNeeded();
  await page.getByLabel(/^Reason/).pressSequentially("Outage confirmed by diagnostics.", { delay: 15 });
  await beat(page, 600);
  await page.getByRole("button", { name: /^Approve case / }).click();
  await beat(page);
  await page.getByRole("button", { name: "Verify audit chain" }).scrollIntoViewIfNeeded();
  await page.getByRole("button", { name: "Verify audit chain" }).click();
  await expect(page.getByTestId("audit-verify")).toContainText("Chain valid");
  await beat(page, 2000);
});
