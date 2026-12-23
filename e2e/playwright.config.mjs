import { defineConfig } from "playwright/test";

const port = process.env.E2E_PORT || "8898";
export default defineConfig({
  testMatch: "*.spec.mjs",
  workers: 1, // one server with shared state
  timeout: 30_000,
  forbidOnly: !!process.env.CI,
  reporter: process.env.CI ? [["list"], ["github"]] : "list",
  use: { baseURL: `http://127.0.0.1:${port}`, extraHTTPHeaders: { "X-Procyon": "1" }, screenshot: "only-on-failure" },
  webServer: { command: "node server.mjs", url: `http://127.0.0.1:${port}/api/apps`, ignoreHTTPSErrors: false,
    env: { E2E_PORT: port }, stdout: "ignore", stderr: "pipe", timeout: 120_000, reuseExistingServer: false,
    gracefulShutdown: { signal: "SIGTERM", timeout: 5000 } },
});
