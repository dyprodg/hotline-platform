import { defineConfig } from "vitest/config";

// Every asset keeps its own file: the content security policy of
// wallboard-api allows neither inline scripts nor data: workers.
export default defineConfig({
  build: {
    target: "es2022",
    assetsInlineLimit: 0,
    chunkSizeWarningLimit: 1000,
    modulePreload: { polyfill: false },
    rollupOptions: {
      output: {
        // API clients shared by several pages are chunks of their own; the
        // prefix keeps them apart from the page chunks of the same name
        // (api/crm.ts is "api-crm", the Customer 360 page "crm").
        chunkFileNames: (chunk) =>
          chunk.moduleIds.length > 0 && chunk.moduleIds.every((id) => id.includes("/src/api/"))
            ? "assets/api-[name]-[hash].js"
            : "assets/[name]-[hash].js",
      },
    },
  },
  // `npm run dev` needs a wallboard API, e.g. `go run ./scripts/webtest`.
  server: { proxy: { "/api": process.env["API"] ?? "http://127.0.0.1:4173" } },
  test: {
    environment: "jsdom",
    include: ["test/**/*.test.{ts,tsx}", "src/**/*.test.{ts,tsx}"],
    restoreMocks: true,
  },
});
