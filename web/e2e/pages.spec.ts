// Accessibility, layout and headers of every page, on desktop and phone and
// in both colour schemes.
import AxeBuilder from "@axe-core/playwright";
import type { Page } from "@playwright/test";

import { expect, test } from "./base.ts";

interface PageCase {
  path: string;
  heading: string;
  /** Waits until the page shows its content. */
  ready: (page: Page) => Promise<void>;
  /** Opens what only shows after a click, so axe sees it too. */
  open?: (page: Page) => Promise<void>;
}

const PAGES: PageCase[] = [
  {
    path: "/",
    heading: "Live wallboard",
    ready: (page) => expect(page.getByTestId("offered")).toHaveText(/\d/),
  },
  {
    path: "/flow",
    heading: "Traffic flow",
    ready: (page) => expect(page.getByTestId("flow-connection")).toHaveText("Live"),
    open: (page) => page.getByText("Show recent events as table").click(),
  },
  {
    path: "/crm?customer=C-1007",
    heading: "Customer 360",
    ready: (page) => expect(page.getByTestId("customer-360")).toBeVisible(),
    open: async (page) => {
      await page.getByRole("button", { name: /^Run diagnostics on .*D-3001/ }).click();
      await expect(page.getByTestId("diagnostics")).toBeVisible();
    },
  },
  {
    path: "/catalog",
    heading: "Catalog studio",
    ready: (page) => expect(page.getByTestId("catalog-products").locator("tbody tr").first()).toBeVisible(),
  },
  {
    path: "/queues",
    heading: "Second-level queue",
    ready: (page) => expect(page.getByTestId("cases").locator("tbody tr").first()).toBeVisible(),
    open: async (page) => {
      await page.getByRole("button", { name: /^Review case / }).first().click();
      await expect(page.getByTestId("counter-check")).toBeVisible();
      await page.getByRole("button", { name: "Verify audit chain" }).click();
      await expect(page.getByTestId("audit-verify")).toContainText("Chain valid");
    },
  },
  {
    path: "/agents",
    heading: "Agents and permissions",
    ready: (page) => expect(page.getByTestId("rbac-matrix")).toBeVisible(),
  },
  {
    path: "/call-lab",
    heading: "Call Lab",
    ready: (page) => expect(page.getByRole("button", { name: /^Run / })).toBeEnabled(),
    open: async (page) => {
      await page.getByRole("button", { name: /^Run / }).click();
      await expect(page.getByTestId("mcp-inspector")).toBeVisible();
    },
  },
  {
    path: "/voice",
    heading: "Live AI Voice Studio",
    ready: (page) => expect(page.getByTestId("voice-cheat-sheet")).toContainText("6900"),
    open: async (page) => {
      await page.getByRole("button", { name: "Start Live Call" }).click();
      await page.getByRole("button", { name: "Send opening line" }).click();
      await expect(page.getByTestId("voice-transcript")).toContainText("your date of birth");
    },
  },
  {
    path: "/report",
    heading: "Report",
    ready: (page) => expect(page.getByTestId("offered")).toHaveText(/\d/),
    open: async (page) => {
      for (const summary of await page.getByText("Show as table").all()) await summary.click();
    },
  },
  {
    path: "/warroom",
    heading: "Executive war room",
    ready: (page) => expect(page.getByTestId("wr-ticker")).toHaveText(/^CHF /),
    open: async (page) => {
      // Walk one step of the chaos director and undo it: the server is shared.
      await page.getByRole("button", { name: /^(Trigger|Restart)$/ }).click();
      await expect(page.getByTestId("wr-narrate")).toBeVisible();
      await page.getByRole("button", { name: "Reset" }).click();
      await expect(page.getByTestId("wr-narrate")).toBeHidden();
    },
  },
  {
    path: "/twin",
    heading: "Time machine · what-if fork",
    ready: (page) => expect(page.getByRole("button", { name: "Fork and compare" })).toBeEnabled(),
    open: async (page) => {
      await page.getByRole("button", { name: "Fork and compare" }).click();
      await expect(page.getByTestId("tw-saved")).toHaveText(/^CHF /);
    },
  },
  {
    path: "/admin/users",
    heading: "Accounts and governance",
    ready: (page) => expect(page.getByTestId("role-matrix")).toBeVisible(),
  },
  // The edu suite, a site of its own (edu.spec.ts plays a call).
  {
    path: "/edu",
    heading: "Practise the hard calls before they are real",
    ready: (page) => expect(page.getByTestId("edu-kpis")).toContainText(/XP\s*0/),
  },
  {
    path: "/edu/desk?scenario=scn_tv_box_reset",
    heading: "Practice Desk",
    ready: (page) => expect(page.getByRole("button", { name: "Answer the call" })).toBeVisible(),
    open: async (page) => {
      await page.getByRole("button", { name: "Answer the call" }).click();
      await page.getByLabel("Your reply").fill("?");
      await page.keyboard.press("Enter");
      await expect(page.getByText("Tip:")).toBeVisible();
    },
  },
  {
    path: "/edu/workspace",
    heading: "Agent Workspace",
    ready: (page) => expect(page.getByTestId("edu-presence")).not.toHaveText("Loading…"),
    open: async (page) => {
      // Away and back opens a new idle window, whatever the test before did.
      await page.getByRole("button", { name: "Offline" }).click();
      await expect(page.getByTestId("edu-presence")).toHaveText(/Offline/);
      await page.getByRole("button", { name: "Sim Idle" }).click();
      await expect(page.getByRole("alertdialog")).toBeVisible();
    },
  },
  {
    path: "/edu/transcripts",
    heading: "Transcripts & Missions",
    ready: (page) => expect(page.getByText("No call is recorded yet.")).toBeVisible(),
  },
  {
    path: "/edu/board",
    heading: "Suitability Board",
    ready: (page) => expect(page.getByTestId("edu-team")).toBeVisible(),
    open: async (page) => {
      await page.getByRole("button", { name: "Pseudonymised learners" }).click();
      await expect(page.getByRole("heading", { name: "Mandate matrix" })).toBeVisible();
    },
  },
  {
    path: "/edu/wbt/pack_helvetiatel_v1/wbt_billing",
    heading: "Rechnungen klären",
    ready: (page) => expect(page.getByRole("button", { name: "Next card" })).toBeVisible(),
  },
  {
    path: "/edu/quests",
    heading: "Catalog Quests",
    ready: (page) => expect(page.getByText("Locked", { exact: true }).first()).toBeVisible(),
  },
  {
    path: "/edu/studio",
    heading: "Authoring Studio",
    ready: (page) => expect(page.getByText("No issues. The pack can be saved.")).toBeVisible(),
    open: async (page) => {
      await page.getByRole("button", { name: "Scenarios" }).click();
      await page.getByRole("button", { name: /scn_tv_box_reset/ }).click();
      await expect(page.getByRole("button", { name: "Duplicate" })).toBeVisible();
      await expect(page.getByText("No issues. The pack can be saved.")).toBeVisible();
    },
  },
];

test.beforeEach(async ({ request }) => {
  await request.post("/test/reset");
});

for (const colorScheme of ["light", "dark"] as const) {
  for (const { path, heading, ready, open } of PAGES) {
    test(`${path} is accessible and fits the screen (${colorScheme})`, async ({ page }, info) => {
      await page.emulateMedia({ colorScheme });
      await page.goto(path);
      await ready(page);
      await expect(page.getByRole("heading", { level: 1 })).toHaveText(heading);
      await expect(page.getByText("HelvetiaTel AG does not exist.")).toBeVisible();
      if (open) await open(page);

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
  await page.goto("/");
  await expect(page.getByTestId("offered")).toHaveText(/\d/);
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

test("every page loads as its own chunk and keeps the shell small", async ({ page }) => {
  const scripts: string[] = [];
  page.on("request", (r) => r.resourceType() === "script" && scripts.push(new URL(r.url()).pathname));
  await page.goto("/");
  await expect(page.getByTestId("offered")).toHaveText(/\d/);
  expect(scripts.some((s) => /\/(flow|crm|catalog|queues|agents|calllab|report|admin|cmdk)-/.test(s))).toBe(false);
  for (const [label, heading] of [
    ["Flow", "Traffic flow"],
    ["CRM", "Customer 360"],
    ["Catalog", "Catalog studio"],
    ["2nd Level", "Second-level queue"],
    ["Agents", "Agents and permissions"],
    ["Call Lab", "Call Lab"],
    ["Admin", "Accounts and governance"],
  ] as const) {
    await page.getByRole("link", { name: label, exact: true }).click();
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(heading);
  }
  await expect.poll(() => scripts.filter((s) => /\/(flow|crm|catalog|queues|agents|calllab|admin)-/.test(s)).length).toBe(7);
});

test("sends the security headers", async ({ request }) => {
  const headers = (await request.get("/report")).headers();
  expect(headers["content-security-policy"]).toContain("default-src 'none'");
  expect(headers["x-content-type-options"]).toBe("nosniff");
  expect(headers["referrer-policy"]).toBe("no-referrer");
  expect((await request.get("/admin")).status()).toBe(404);
});
