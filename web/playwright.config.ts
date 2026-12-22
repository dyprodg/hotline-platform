import { defineConfig, devices } from "@playwright/test";

// The tests run against the real wallboard-api handler with the built front
// end (scripts/webtest): same files, same headers, same event stream.
const port = 4173;
// The same server with the login on (scripts/webtest -auth).
const authPort = 4174;

export default defineConfig({
  testDir: "e2e",
  globalSetup: "./e2e/setup.ts",
  // The live tests share one server whose clock they control.
  workers: 1,
  forbidOnly: !!process.env["CI"],
  retries: 0,
  timeout: 60_000,
  expect: { timeout: 20_000 },
  reporter: process.env["CI"] ? [["list"], ["html", { open: "never" }]] : "list",
  use: { baseURL: `http://127.0.0.1:${port}`, trace: "retain-on-failure" },
  projects: [
    { name: "desktop", use: { ...devices["Desktop Chrome"] }, testIgnore: ["login.spec.ts", "demo.spec.ts"] },
    // The narrowest common phone, 375 CSS pixels wide.
    { name: "mobile", use: { ...devices["Pixel 7"], viewport: { width: 375, height: 812 } }, testMatch: "pages.spec.ts" },
    // Plays the demo storyline and keeps the video (web-reports artifact).
    {
      name: "demo",
      use: { ...devices["Desktop Chrome"], viewport: { width: 1280, height: 800 }, video: { mode: "on", size: { width: 1280, height: 800 } } },
      testMatch: "demo.spec.ts",
    },
    {
      name: "login",
      use: { ...devices["Desktop Chrome"], baseURL: `http://127.0.0.1:${authPort}` },
      testMatch: "login.spec.ts",
    },
  ],
  webServer: [
    {
      command: `go run ./scripts/webtest -port ${port}`,
      cwd: "..",
      url: `http://127.0.0.1:${port}/api/v1/snapshot`,
      timeout: 180_000,
      reuseExistingServer: false,
      gracefulShutdown: { signal: "SIGTERM", timeout: 5000 },
    },
    {
      command: `go run ./scripts/webtest -port ${authPort} -auth`,
      cwd: "..",
      url: `http://127.0.0.1:${authPort}/login`,
      timeout: 180_000,
      reuseExistingServer: false,
      gracefulShutdown: { signal: "SIGTERM", timeout: 5000 },
    },
  ],
});
