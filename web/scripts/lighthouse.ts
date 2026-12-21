// Runs Lighthouse CI with the budgets in lighthouserc.json, in the Chromium
// that Playwright installs, so CI needs no second browser.
import { execFileSync } from "node:child_process";

import { chromium } from "@playwright/test";

execFileSync("npx", ["lhci", "autorun"], {
  stdio: "inherit",
  env: { ...process.env, CHROME_PATH: chromium.executablePath() },
});
