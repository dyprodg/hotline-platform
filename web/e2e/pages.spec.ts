// Accessibility, layout and headers of both pages, on desktop and phone and
// in both colour schemes.
import AxeBuilder from "@axe-core/playwright";
import type { Page } from "@playwright/test";

import { expect, test } from "./base.ts";

const PAGES = [
  { path: "/", heading: "Live wallboard" },
  { path: "/report", heading: "Report" },
];

async function open(page: Page, path: string) {
  await page.goto(path);
  await expect(page.getByTestId("offered")).toHaveText(/\d/);
}

test.beforeEach(async ({ request }) => {
  await request.post("/test/reset");
});

for (const colorScheme of ["light", "dark"] as const) {
  for (const { path, heading } of PAGES) {
    test(`${path} is accessible and fits the screen (${colorScheme})`, async ({ page }, info) => {
      await page.emulateMedia({ colorScheme });
      await open(page, path);
      await expect(page.getByRole("heading", { level: 1 })).toHaveText(heading);
      for (const summary of await page.getByText("Show as table").all()) await summary.click();

      const { violations } = await new AxeBuilder({ page }).analyze();
      expect(violations.map((v) => `${v.impact} ${v.id}: ${v.nodes.map((n) => n.target.join(" ")).join(", ")}`)).toEqual([]);

      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      expect(overflow).toBe(0);
      await info.attach("page", { body: await page.screenshot({ fullPage: true }), contentType: "image/png" });
      await page.screenshot({ fullPage: true, path: info.outputPath("page.png") });
    });
  }
}

test("the offline state is accessible", async ({ page }) => {
  await page.route("**/api/v1/**", (route) => route.fulfill({ status: 502, body: "" }));
  test.info().annotations.push({ type: "note", description: "a proxy without a backend" });
  page.removeAllListeners("console"); // 502 answers are the point here
  await page.goto("/");
  await expect(page.getByTestId("connection")).toHaveText("Offline");
  expect((await new AxeBuilder({ page }).analyze()).violations).toEqual([]);
});

test("moves between the pages with the keyboard and the back button", async ({ page }) => {
  await open(page, "/");
  await expect(page).toHaveTitle("Live wallboard · Hotline platform");
  await page.keyboard.press("Tab");
  await expect(page.getByText("Skip to content")).toBeFocused();
  await page.getByRole("link", { name: "Report" }).focus();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/\/report$/);
  await expect(page).toHaveTitle("Report · Hotline platform");
  await expect(page.locator("main")).toBeFocused();
  await expect(page.getByRole("link", { name: "Report" })).toHaveAttribute("aria-current", "page");
  await page.goBack();
  await expect(page.getByRole("heading", { level: 1 })).toHaveText("Live wallboard");
});

test("sends the security headers", async ({ request }) => {
  const headers = (await request.get("/report")).headers();
  expect(headers["content-security-policy"]).toContain("default-src 'none'");
  expect(headers["x-content-type-options"]).toBe("nosniff");
  expect(headers["referrer-policy"]).toBe("no-referrer");
  expect((await request.get("/admin")).status()).toBe(404);
});
