import { type BrowserContext, expect, type Page, test as base } from "@playwright/test";

/**
 * Every test fails if the page logs an error, violates the content security
 * policy or asks any other server for anything.
 */
export const test = base.extend<{ problems: string[]; allowNetworkErrors: boolean }>({
  allowNetworkErrors: [false, { option: true }],
  problems: [
    async ({ context, baseURL, allowNetworkErrors }, use) => {
      const problems: string[] = [];
      const watch = (page: Page) => {
        page.on("pageerror", (error) => problems.push(`page error: ${error.message}`));
        page.on("console", (message) => {
          if (message.type() !== "error") return;
          if (allowNetworkErrors && message.text().startsWith("Failed to load resource")) return;
          problems.push(`console: ${message.text()}`);
        });
      };
      context.on("page", watch);
      await blockOthers(context, baseURL ?? "", problems);
      await use(problems);
      expect(problems).toEqual([]);
    },
    { auto: true },
  ],
});

async function blockOthers(context: BrowserContext, own: string, problems: string[]) {
  await context.route(
    (url) => url.protocol.startsWith("http") && url.origin !== own,
    (route) => {
      problems.push(`request to another server: ${route.request().url()}`);
      return route.abort();
    },
  );
}

export { expect };
