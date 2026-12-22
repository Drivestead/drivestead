// @ts-check
// File: e2e/playwright.config.js
const { defineConfig, devices } = require("@playwright/test");

// One screen size per run: run.sh starts a fresh, empty Drivestead for each.
const phone = process.env.E2E_VIEWPORT === "phone";

module.exports = defineConfig({
  testDir: "./tests",
  outputDir: process.env.E2E_RESULTS || "./results",
  // One browser, one test at a time: small servers have a single CPU.
  workers: 1,
  fullyParallel: false,
  retries: 0,
  // Generous for a slow, capped machine; run.sh adds its own hard limit.
  timeout: 90_000,
  expect: { timeout: 20_000 },
  globalTimeout: 10 * 60_000,
  reporter: [["list"]],
  use: {
    baseURL: process.env.E2E_BASE_URL || "http://localhost:8080",
    ...(phone ? devices["Pixel 7"] : { viewport: { width: 1280, height: 800 } }),
    actionTimeout: 20_000,
    // Video and traces cost too much memory and CPU here.
    trace: "off",
    video: "off",
    launchOptions: process.env.E2E_CHROMIUM ? { executablePath: process.env.E2E_CHROMIUM } : {},
  },
});
