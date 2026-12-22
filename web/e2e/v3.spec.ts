// Wave A end-to-end tests against the real Go crm-service + wallboard-api:
// Cmd+K quick switcher, Customer onboarding + live Swiss PLZ coverage + address
// move warning, Contract lifecycle (cancel, retain, ticker), Swiss QR-Bill +
// payments + dunning + manual invoices, Catalog Studio, and Multi-User RBAC +
// Audit Explorer.
import AxeBuilder from "@axe-core/playwright";
import type { APIRequestContext, Page } from "@playwright/test";

import { expect, test } from "./base.ts";
import { actAs } from "./workspace.ts";

async function resetCRM(request: APIRequestContext) {
  expect((await request.post("/test/reset")).status()).toBe(204);
  const res = await request.post("/api/v1/crm/demo/reset", {
    headers: { "Content-Type": "application/json", "X-Hotline-Persona": "sara-sup" },
    data: {},
  });
  expect(res.status()).toBe(200);
}

async function axeClean(page: Page) {
  const { violations } = await new AxeBuilder({ page }).analyze();
  expect(violations.map((v) => `${v.impact} ${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);
}

test.beforeEach(({ request }) => resetCRM(request));
test.afterAll(({ request }) => resetCRM(request));

test("Cmd+K quick switcher jumps to a customer and is accessible", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByTestId("offered")).toHaveText(/\d/);
  await page.keyboard.press("Control+k");
  const cmdk = page.getByTestId("cmdk");
  await expect(cmdk).toBeVisible();
  await axeClean(page);

  await cmdk.getByRole("combobox").fill("Petra Hofmann");
  await expect(cmdk.getByText("C-1023 · Winterthur")).toBeVisible();
  await cmdk.getByText("Petra Hofmann").click();
  await expect(page).toHaveURL(/\/crm\?customer=C-1023$/);
  await expect(page.getByTestId("customer-360")).toBeVisible();
});

test("CRM onboarding: live Swiss PLZ coverage check, provisioning, rural move warning & timeline", async ({ page }) => {
  await page.goto("/crm");
  await actAs(page, "Level 1");
  await page.getByTestId("new-customer-btn").click();
  const dialog = page.getByTestId("onboard-dialog");
  await expect(dialog).toBeVisible();

  await dialog.getByLabel("Full name / Company").fill("Elena Muster");
  await dialog.getByLabel("Street & number").fill("Bahnhofstrasse 42");
  await dialog.getByLabel("Swiss postcode (PLZ)").fill("7000");
  await expect(dialog.getByTestId("coverage-result")).toContainText("5G Home only");

  await dialog.getByLabel("Swiss postcode (PLZ)").fill("8004");
  await expect(dialog.getByTestId("coverage-result")).toContainText("Fiber 10G");
  await dialog.getByLabel(/Fiber 10G/).check();
  await dialog.getByRole("button", { name: "Create customer & provision" }).click();

  await expect(page).toHaveURL(/\/crm\?customer=C-1031$/);
  await expect(page.getByRole("heading", { name: "Elena Muster · C-1031" })).toBeVisible();

  // Move to rural PLZ 7000 (Chur) -> triggers move warning for Fiber.
  await page.getByTestId("edit-customer-btn").click();
  const edit = page.getByTestId("edit-customer-dialog");
  await expect(edit).toBeVisible();
  await edit.getByLabel("Swiss postcode (PLZ)").fill("7000");
  await expect(edit.getByTestId("move-preview-warning")).toBeVisible();
  await edit.getByRole("button", { name: "Save changes" }).click();
  await expect(page.getByTestId("move-warning")).toContainText("5G Home");

  // Unified Customer 360 Timeline records both onboarding and master data update.
  const timeline = page.getByTestId("customer-timeline");
  await expect(timeline).toContainText("customer.created");
  await expect(timeline).toContainText("customer.updated");
});

test("CRM contract lifecycle: retention save, extraordinary cancellation & lifecycle ticker", async ({ page }) => {
  await page.goto("/crm?customer=C-1023");
  await actAs(page, "Supervisor");
  await expect(page.getByTestId("lifecycle-date")).toHaveText("2026-12-21");

  // C-1023 has a Fiber 1G contract under pending_cancellation -> save with retention offer!
  const pendingRow = page.getByTestId("contracts-table").locator("tbody tr", { hasText: "Pending cancellation" }).first();
  await expect(pendingRow).toBeVisible();
  const contractTestId = (await pendingRow.getAttribute("data-testid")) ?? "";
  const contractId = contractTestId.replace(/^contract-/, "");
  const contractRow = page.getByTestId(contractTestId);
  await contractRow.getByRole("button", { name: /^Retention save/ }).click();
  const retainDialog = page.getByTestId("retain-contract-dialog");
  await expect(retainDialog).toBeVisible();
  await retainDialog.getByRole("button", { name: "Apply retention save" }).click();
  await expect(retainDialog.getByTestId("retain-receipt")).toContainText("ret_20_12m");
  await retainDialog.getByRole("button", { name: "Done" }).click();
  await expect(contractRow).toContainText("Active");
  await expect(contractRow).toContainText("−20% retention");

  // Schedule extraordinary cancellation (14 days) on the contract -> advance ticker +30d!
  await contractRow.getByRole("button", { name: /^Cancel/ }).click();
  const cancelDialog = page.getByTestId("cancel-contract-dialog");
  await cancelDialog.getByLabel("Cancellation mode").selectOption("extraordinary");
  await cancelDialog.getByLabel("Reason (required)").fill("Customer relocating outside Switzerland.");
  await cancelDialog.getByRole("button", { name: "Schedule cancellation" }).click();
  await expect(cancelDialog.getByTestId("cancel-receipt")).toContainText("2027-01-04");
  await cancelDialog.getByRole("button", { name: "Done" }).click();

  // Open lifecycle ticker and advance +30 days -> contract terminated, device deprovisioned, final invoice generated.
  await page.getByTestId("lifecycle-toggle").click();
  const panel = page.getByTestId("lifecycle-panel");
  await expect(panel).toBeVisible();
  await panel.getByRole("button", { name: "+30d" }).click();
  const result = panel.getByTestId("lifecycle-result");
  await expect(result).toContainText("2027-01-20");
  await expect(result).toContainText(contractId);
  await expect(result).toContainText("Final settlement invoice");
});

test("CRM billing: printable Swiss QR-Bill, line item, manual invoice, dunning & payment", async ({ page }) => {
  await page.goto("/crm?customer=C-1024");
  await actAs(page, "Level 2 specialist");

  // Inspect Swiss QR-Bill on open/overdue invoice and verify accessibility.
  const firstInvoice = page.getByTestId("invoices-table").locator("tbody tr").first();
  await firstInvoice.getByRole("button", { name: /^QR-Bill/ }).click();
  const qr = page.getByTestId("qrbill-dialog");
  await expect(qr).toBeVisible();
  await expect(qr.getByTestId("qrbill-iban")).toHaveText("CH00 0070 0110 0061 1600 2");
  await expect(qr.getByTestId("qrbill-ref")).toHaveText(/^\d{2} \d{5} \d{5} \d{5} \d{5} \d{5}$/);
  await expect(qr.getByTestId("qrbill-svg")).toBeVisible();
  await axeClean(page);
  await qr.getByRole("button", { name: "Close", exact: true }).click();

  // Create manual invoice.
  await page.getByTestId("new-invoice-btn").click();
  const newInv = page.getByTestId("new-invoice-dialog");
  await newInv.getByRole("button", { name: "Create manual invoice" }).click();
  await expect(page.getByTestId("invoices-table")).toContainText("-M");

  // Add a line item to the newest manual invoice.
  const manualRow = page.getByTestId("invoices-table").locator("tbody tr", { hasText: "-M" }).first();
  await manualRow.getByRole("button", { name: /^\+ Item/ }).click();
  const addItem = page.getByTestId("add-item-dialog");
  await addItem.getByLabel("Description").fill("Express router shipping");
  await addItem.getByLabel("Unit price, CHF (incl. MWST)").fill("12.50");
  await addItem.getByRole("button", { name: /^Add line item/ }).click();
  await expect(manualRow).toContainText("CHF 111.50");

  // Escalate dunning on the overdue invoice -> reminder_1 (+CHF 20.00).
  const overdueRow = page.getByTestId("invoice-R-2026-11-1024");
  await overdueRow.getByRole("button", { name: /^Dun/ }).click();
  const dun = page.getByTestId("dun-invoice-dialog");
  await dun.getByRole("button", { name: /^Escalate to/ }).click();
  await expect(overdueRow).toContainText("Reminder 1");
  await expect(overdueRow).toContainText("CHF 20.00");

  // Record TWINT payment on the manual invoice.
  await manualRow.getByRole("button", { name: /^Pay/ }).click();
  const pay = page.getByTestId("pay-invoice-dialog");
  await pay.getByLabel("Payment method").selectOption("twint");
  await pay.getByRole("button", { name: /^Record .* payment$/ }).click();
  await expect(manualRow).toContainText("Paid");
  await expect(manualRow).toContainText("TWINT");
});

test("Catalog studio: product CRUD, Kombi bundle edit, retention offers & price announcement", async ({ page }) => {
  await page.goto("/catalog");
  await expect(page.getByTestId("kpi-active-products")).toHaveText("20");
  await expect(page.getByTestId("kpi-family")).toHaveText("20%");

  // Create a new product.
  await page.getByTestId("create-product-btn").click();
  const pDialog = page.getByTestId("product-dialog");
  await pDialog.getByLabel("Catalog code").fill("mobile_alpine_5g");
  await pDialog.getByLabel("Product name").fill("Mobile Alpine 5G");
  await pDialog.getByLabel("Monthly price, CHF (incl. MWST)").fill("54.00");
  await pDialog.getByLabel("Description").fill("Unlimited 5G across every Swiss canton.");
  await pDialog.getByRole("button", { name: "Create product" }).click();
  await expect(page.getByTestId("product-mobile_alpine_5g")).toBeVisible();
  await expect(page.getByTestId("kpi-active-products")).toHaveText("21");

  // Archive the new product.
  await page.getByTestId("product-mobile_alpine_5g").getByRole("button", { name: /^Archive/ }).click();
  await expect(page.getByTestId("kpi-archived-products")).toHaveText("1");

  // Update Kombi Duo monthly discount.
  const duo = page.getByTestId("bundle-kombi_duo");
  await duo.getByLabel("Monthly discount, CHF").fill("18.00");
  await duo.getByRole("button", { name: "Save Kombi Duo" }).click();
  await expect(duo).toContainText("Saved and audited.");

  // Create & delete a retention offer.
  await page.getByTestId("new-retention-btn").click();
  const rDialog = page.getByTestId("retention-dialog");
  await rDialog.getByLabel("Offer code").fill("ret_vip_25");
  await rDialog.getByLabel("Offer name").fill("VIP Stay 25");
  await rDialog.getByLabel("Monthly discount (0–50%)").fill("25");
  await rDialog.getByLabel("Duration (months)").fill("12");
  await rDialog.getByRole("button", { name: "Save retention offer" }).click();
  await expect(page.getByTestId("offer-ret_vip_25")).toBeVisible();
  await page.getByTestId("offer-ret_vip_25").getByRole("button", { name: /^Delete/ }).click();
  await expect(page.getByTestId("offer-ret_vip_25")).toHaveCount(0);

  // Announce price change and confirm affected live contracts.
  await page.getByTestId("announce-price-btn").click();
  const paDialog = page.getByTestId("announce-price-dialog");
  await paDialog.getByLabel("Product").selectOption("fiber_1g");
  await paDialog.getByLabel("New monthly price, CHF").fill("63.00");
  await paDialog.getByRole("button", { name: "Publish price announcement" }).click();
  await expect(page.getByTestId("announcement-result")).toContainText("PA-0001");
  await expect(page.getByTestId("price-announcements")).toContainText("fiber_1g");
});

test("Admin governance: account CRUD, live View-as-Role switcher & hash-chained audit explorer", async ({ page }) => {
  await page.goto("/admin/users");
  await expect(page.getByTestId("users-table")).toBeVisible();
  await expect(page.getByTestId("admin-audit-verify")).toContainText("Chain valid");

  // Create a new Argon2id CRM user account.
  await page.getByTestId("create-user-btn").click();
  const cu = page.getByTestId("create-user-dialog");
  await cu.getByLabel("Username").fill("clara.ops");
  await cu.getByLabel("Display name").fill("Clara Ops");
  await cu.getByLabel("Synthetic email (@example.com)").fill("clara.ops@example.com");
  await cu.getByLabel("Platform role").selectOption("agent_l1");
  await cu.getByLabel(/Password/).fill("HelvetiaTel-2026!");
  await cu.getByRole("button", { name: "Create account" }).click();

  const row = page.getByTestId("user-clara.ops");
  await expect(row).toBeVisible();
  await expect(row).toContainText("CRM · Argon2id");

  // Edit user role to Agent L2.
  await row.getByRole("button", { name: /^Edit/ }).click();
  const eu = page.getByTestId("edit-user-dialog");
  await eu.getByLabel("Platform role").selectOption("agent_l2");
  await eu.getByRole("button", { name: "Save account" }).click();
  await expect(row).toContainText("Agent L2");

  // Reset password.
  await row.getByRole("button", { name: /^Reset password/ }).click();
  const rp = page.getByTestId("reset-password-dialog");
  await rp.getByLabel(/New password/).fill("Rotated-Secret-2026!");
  await rp.getByRole("button", { name: "Reset password", exact: true }).click();
  await expect(rp).toBeHidden();

  // Verify audit explorer shows user.created with redacted password_hash.
  await page.getByLabel("Event kind").selectOption("user.created");
  await page.getByTestId("admin-audit").getByRole("button", { name: /^Payload/ }).first().click();
  await expect(page.locator("[data-testid^=audit-payload-]").first()).toContainText("[redacted]");

  // Delete the created account.
  await row.getByRole("button", { name: /^Delete/ }).click();
  await expect(row).toHaveCount(0);

  // Switch live View-as-Role to Agent L1 -> nav filters, header role-badge resets on click.
  await page.getByTestId("view-as-agent_l1").click();
  await expect(page.getByTestId("users-blocked-note")).toBeVisible();
  await expect(page.getByTestId("role-badge")).toContainText("View as Agent L1");
  await expect(page.getByRole("navigation", { name: "Pages" }).getByRole("link", { name: "Admin" })).toHaveCount(0);

  await page.getByTestId("role-badge").click();
  await expect(page.getByTestId("users-table")).toBeVisible();
  await expect(page.getByRole("navigation", { name: "Pages" }).getByRole("link", { name: "Admin" })).toBeVisible();
});
