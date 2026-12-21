// The login, against scripts/webtest -auth: the real wallboard handler with
// sessions switched on. Rate limits, expiry and key rotation are covered by
// the Go tests in internal/app/wallboard/auth_test.go.
import AxeBuilder from "@axe-core/playwright";
import type { Page } from "@playwright/test";

import { expect, test } from "./base.ts";

const USER = "demo";
const PASSWORD = process.env["WEBTEST_PASSWORD"] ?? "webtest-only-password";

async function signIn(page: Page, password = PASSWORD) {
  await page.getByLabel("Username").fill(USER);
  await page.getByLabel("Password").fill(password);
  await page.getByRole("button", { name: "Sign in" }).click();
}

async function axe(page: Page) {
  const { violations } = await new AxeBuilder({ page }).analyze();
  return violations.map((v) => `${v.impact} ${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`);
}

test.beforeEach(async ({ request }) => {
  await request.post("/test/reset");
});

test("the API refuses requests without a session", async ({ request }) => {
  for (const path of ["/api/v1/snapshot", "/api/v1/stream", "/api/v1/session"]) {
    const response = await request.get(path, { maxRedirects: 0 });
    expect(response.status(), path).toBe(401);
    expect(await response.json()).toEqual({ error: "authentication required" });
  }
  const page = await request.get("/report", { maxRedirects: 0 });
  expect(page.status()).toBe(303);
  expect(page.headers()["location"]).toBe("/login?next=%2Freport");
});

for (const colorScheme of ["light", "dark"] as const) {
  test(`the login page is accessible (${colorScheme})`, async ({ page }) => {
    await page.emulateMedia({ colorScheme });
    await page.goto("/report");
    await expect(page).toHaveURL(/\/login\?next=%2Freport$/);
    await expect(page).toHaveTitle("Sign in · Hotline platform");
    await expect(page.getByRole("heading", { level: 1 })).toHaveText("Sign in");
    await expect(page.getByLabel("Username")).toHaveAttribute("autocomplete", "username");
    await expect(page.getByLabel("Password")).toHaveAttribute("autocomplete", "current-password");
    expect(await axe(page)).toEqual([]);
    await page.setViewportSize({ width: 360, height: 740 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
  });
}

test.describe("a wrong password", () => {
  // The browser logs the 401 answer of the form post.
  test.use({ allowNetworkErrors: true });

  test("is reported next to the fields, accessibly", async ({ page }) => {
    await page.goto("/login");
    await signIn(page, "not-the-password");
    await expect(page.getByRole("alert")).toHaveText("Wrong username or password.");
    await expect(page.getByLabel("Username")).toHaveValue(USER);
    await expect(page.getByLabel("Password")).toHaveValue("");
    await expect(page.getByLabel("Password")).toHaveAttribute("aria-invalid", "true");
    expect(await axe(page)).toEqual([]);
    expect((await page.context().cookies()).length).toBe(0);
  });
});

test("signs in, returns to the page asked for, and signs out", async ({ page, context }) => {
  await page.goto("/report");
  await signIn(page);
  await expect(page).toHaveURL(/\/report$/);
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Report");

  const [cookie] = await context.cookies();
  expect(cookie).toMatchObject({ name: "hotline_session", httpOnly: true, sameSite: "Lax", path: "/" });

  await page.getByRole("link", { name: "Live" }).click();
  await expect(page.getByTestId("offered")).toHaveText(/\d/);
  await expect(page.getByTestId("connection")).toHaveText("Live");
  expect(await axe(page)).toEqual([]);

  await page.getByRole("button", { name: "Sign out" }).click();
  await expect(page).toHaveURL(/\/login$/);
  expect(await context.cookies()).toEqual([]);
  await page.goto("/");
  await expect(page).toHaveURL(/\/login\?next=%2F$/);
});

test.describe("an ended session", () => {
  // The browser logs the 401 answer of the snapshot request.
  test.use({ allowNetworkErrors: true });

  test("sends the wallboard back to the login", async ({ page, context }) => {
    await page.goto("/");
    await signIn(page);
    await expect(page.getByTestId("offered")).toHaveText(/\d/);
    await context.clearCookies();
    // Going offline and online again makes the page ask for the snapshot at once.
    await context.setOffline(true);
    await context.setOffline(false);
    await expect(page).toHaveURL(/\/login\?next=%2F$/);
  });
});
