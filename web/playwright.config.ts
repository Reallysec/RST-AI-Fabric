// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { defineConfig, devices } from "@playwright/test"

// Smoke tests against a running console. Start the backend and `pnpm dev`, then:
//   E2E_PASSWORD=<admin password> pnpm e2e
// E2E_BASE_URL defaults to the Vite dev server; E2E_USERNAME defaults to admin.
// The password is read from the environment only, never stored in the repo.
const baseURL = process.env.E2E_BASE_URL ?? "http://127.0.0.1:5173"

export default defineConfig({
  testDir: "./e2e",
  outputDir: "./e2e/.results",
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [["list"]],
  use: {
    baseURL,
    locale: "zh-CN",
    trace: "retain-on-failure",
  },
  projects: [
    { name: "setup", testMatch: /auth\.setup\.ts/ },
    {
      name: "chromium",
      use: { ...devices["Desktop Chrome"], storageState: "e2e/.auth/admin.json" },
      dependencies: ["setup"],
    },
  ],
})
