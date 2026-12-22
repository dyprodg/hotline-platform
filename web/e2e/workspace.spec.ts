// The operations workspace end to end: through wallboard-api's proxy to
// crm-service, with the persona header and the contract's request bodies.
import type { APIRequestContext } from "@playwright/test";

import { expect, test } from "./base.ts";
import { actAs, actAsId } from "./workspace.ts";

const control = async (request: APIRequestContext, command: string) =>
  expect((await request.post(`/test/${command}`)).status()).toBe(204);

test.beforeEach(({ request }) => control(request, "reset"));

test("the wallboard projects what AI deflection buys and reports monitoring", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByTestId("offered")).toHaveText(/\d/);
  await expect(page.getByTestId("monitoring")).toContainText("not connected");
  await expect(page.getByTestId("deflection-share")).toHaveText("30%");
  const at30 = await page.getByTestId("deflection-level").textContent();
  const slider = page.getByLabel(/Contacts the level-1 voice AI resolves/);
  await slider.fill("0");
  await expect(page.getByTestId("deflection-share")).toHaveText("0%");
  await expect(page.getByTestId("deflection-saved")).toHaveText("0");
  await slider.fill("60");
  await expect(page.getByTestId("deflection-share")).toHaveText("60%");
  const at60 = await page.getByTestId("deflection-level").textContent();
  expect(parseFloat(at60 ?? "0")).toBeGreaterThanOrEqual(parseFloat(at30 ?? "0"));
  await expect(page.getByTestId("deflection-saved")).toHaveText(/^[1-9]\d*$/);
});

test("the flow follows the stream, can pause and has a table", async ({ page, request }) => {
  await page.goto("/flow");
  await expect(page.getByTestId("flow-connection")).toHaveText("Live");
  const canvas = page.getByTestId("flow-canvas");
  await expect(canvas).toHaveAttribute("role", "img");
  await expect(canvas).toHaveAttribute("aria-label", /contacts offered/);
  expect(await canvas.getAttribute("aria-live")).toBeNull();
  // A fixed aspect ratio: the box has its height before anything is drawn.
  const box = await page.locator(".flow-stage").boundingBox();
  expect(Math.round(((box?.width ?? 0) / (box?.height ?? 1)) * 10)).toBe(18);

  await control(request, "advance?minutes=15");
  await page.getByText("Show recent events as table").click();
  await expect(page.getByTestId("flow-events").locator("tbody tr").first()).toContainText("offered");

  await page.getByRole("button", { name: "Pause animation" }).click();
  await expect(page.getByRole("button", { name: "Resume animation" })).toHaveAttribute("aria-pressed", "true");

  await page.getByRole("button", { name: /^Abandoned/ }).click();
  await expect(page.getByTestId("flow-inspector")).toContainText("Contacts abandoned today");
});

test.describe("reduced motion", () => {
  test.use({ contextOptions: { reducedMotion: "reduce" } });

  test("draws a still picture without a pause button", async ({ page }) => {
    await page.goto("/flow");
    await expect(page.getByTestId("flow-connection")).toHaveText("Live");
    await expect(page.getByTestId("flow-pause")).toHaveCount(0);
  });
});

test("Customer 360: search, diagnostics, remote action, quote and change", async ({ page }) => {
  await page.goto("/crm");
  await expect(page.getByTestId("customer-results").getByRole("link").first()).toBeVisible();
  await page.getByTestId("customer-results").getByRole("link").first().click();
  await expect(page).toHaveURL(/\/crm\?customer=C-\d+$/);
  await expect(page.getByTestId("customer-360")).toBeVisible();

  await page.goto("/crm?customer=C-1007");
  await actAs(page, "Level 1");
  const router = page.getByTestId("device-D-3001");
  await router.getByRole("button", { name: /^Run diagnostics/ }).click();
  await expect(router.getByTestId("diagnostics")).toBeVisible();
  const action = page.waitForRequest((r) => r.url().endsWith("/devices/D-3001/actions"));
  await router.getByRole("button", { name: /^Reboot router/ }).click();
  expect((await action).postDataJSON()).toEqual({ action: "reboot_router" });
  await expect(router.getByRole("status")).toContainText(/router/i);

  await page.getByRole("button", { name: "Get quote" }).click();
  await expect(page.getByTestId("quote")).toContainText("Total");
  const change = page.waitForRequest((r) => r.url().endsWith("/api/v1/crm/changes") && r.method() === "POST");
  await page.getByRole("button", { name: /^Propose change to / }).click();
  const sent = await change;
  expect(sent.postDataJSON()).toMatchObject({ customer_id: "C-1007", kind: "add_option", target: "landline" });
  expect(sent.headers()["x-hotline-persona"]).toMatch(/^[a-z0-9-]+$/);
  const dialog = page.getByTestId("change-dialog");
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole("button", { name: /^Confirm change / })).toBeVisible();
  await expect(dialog.getByTestId("trace")).toBeVisible();
  await dialog.getByRole("button", { name: /^(Close|Cancel)$/ }).click();
  await expect(dialog).toBeHidden();
});

test("Customer 360: a credit request goes through the policy", async ({ page }) => {
  await page.goto("/crm?customer=C-1007");
  await page.getByRole("button", { name: /^Request credit on invoice / }).first().click();
  await page.getByLabel("Credit in CHF").fill("120");
  await page.getByLabel("Reason (required)").fill("Internet outage of four days.");
  const change = page.waitForRequest((r) => r.url().endsWith("/api/v1/crm/changes"));
  await page.getByRole("button", { name: "Request credit of CHF 120.00" }).click();
  expect((await change).postDataJSON()).toMatchObject({ kind: "credit", amount_rappen: 12000 });
  await expect(page.getByTestId("change-dialog").getByTestId("trace")).toBeVisible();
});

test("second level: four-eyes rule, decision with a reason, audit chain", async ({ page }) => {
  await page.goto("/queues");
  const row = page.getByTestId("cases").locator("tbody tr").first();
  const caseId = (await row.locator("th").textContent())?.trim() ?? "";
  const requester = (await row.locator("td").nth(3).textContent())?.trim() ?? "";
  await page.getByRole("button", { name: `Review case ${caseId}` }).click();
  await expect(page.getByTestId("counter-check")).toBeVisible();

  if (await actAsId(page, requester)) await expect(page.getByTestId("four-eyes")).toContainText("Four-eyes rule");

  await actAs(page, "Level 2 specialist");
  await expect(page.getByTestId("four-eyes")).toHaveCount(0);
  const approve = page.getByRole("button", { name: `Approve case ${caseId}` });
  await expect(approve).toBeDisabled();
  await page.getByLabel(/^Reason/).fill("Outage confirmed by diagnostics.");
  const decision = page.waitForRequest((r) => r.url().endsWith(`/cases/${caseId}/decision`));
  await approve.click();
  expect((await decision).postDataJSON()).toEqual({ decision: "approve", reason: "Outage confirmed by diagnostics." });

  await page.getByRole("button", { name: "Verify audit chain" }).click();
  await expect(page.getByTestId("audit-verify")).toContainText("Chain valid");
});

test("agents: the matrix, and limits only for a supervisor", async ({ page }) => {
  await page.goto("/agents");
  await expect(page.getByTestId("rbac-matrix")).toContainText("decide_case");
  await actAs(page, "Level 1");
  await expect(page.getByRole("button", { name: /^Save policy of / }).first()).toBeDisabled();
  await actAs(page, "Supervisor");
  const card = page.locator("[data-testid^=policy-]").first();
  await card.getByLabel("Max credit, CHF").fill("25");
  const patch = page.waitForRequest((r) => r.method() === "PATCH");
  await card.getByRole("button", { name: /^Save policy of / }).click();
  expect((await patch).postDataJSON()).toMatchObject({ max_credit_rappen: 2500 });
  await expect(card.getByRole("status")).toHaveText("Saved and audited.");
});

test("Call Lab: every scenario runs, the inspector shows the trace", async ({ page }) => {
  await page.goto("/call-lab");
  for (const name of ["Router fault", "Small billing dispute", "Large billing dispute", "SIM swap", "Plan upgrade"]) {
    await page.getByRole("radio", { name: new RegExp(`^${name}`) }).check();
    const run = page.waitForRequest((r) => r.url().endsWith("/api/v1/crm/calllab/runs"));
    await page.getByRole("button", { name: `Run ${name}` }).click();
    expect((await run).postDataJSON()).toHaveProperty("scenario");
    await expect(page.getByTestId("call-lab-run")).toBeVisible();
  }
  await page.getByRole("radio", { name: /^Router fault/ }).check();
  await page.getByRole("button", { name: "Run Router fault" }).click();
  await expect(page.getByTestId("mcp-inspector")).toBeVisible();
  await page.getByRole("link", { name: /in Customer 360$/ }).click();
  await expect(page).toHaveURL(/\/crm\?customer=C-\d+$/);
  await expect(page.getByTestId("customer-360")).toBeVisible();
});
