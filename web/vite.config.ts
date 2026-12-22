import { defineConfig } from "vitest/config";

// Every asset keeps its own file: the content security policy of
// wallboard-api allows neither inline scripts nor data: workers.
export default defineConfig({
  build: {
    target: "es2022",
    assetsInlineLimit: 0,
    chunkSizeWarningLimit: 1000,
  },
  // `npm run dev` needs a wallboard API, e.g. `go run ./scripts/webtest`.
  server: { proxy: { "/api": process.env["API"] ?? "http://127.0.0.1:4173" } },
  test: {
    environment: "jsdom",
    include: ["test/**/*.test.{ts,tsx}", "src/**/*.test.{ts,tsx}"],
    restoreMocks: true,
  },
});
