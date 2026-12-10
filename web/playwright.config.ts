import { defineConfig } from "@playwright/test";

// The hub is built and started by scripts/e2e.sh (or `make e2e`) with a fresh
// data directory; tests run against it.
const port = process.env.E2E_PORT ?? "18190";

export default defineConfig({
  testDir: "e2e",
  timeout: 30_000,
  fullyParallel: false,
  workers: 1,
  reporter: [["list"]],
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    viewport: { width: 1440, height: 900 },
    trace: "off",
  },
});
