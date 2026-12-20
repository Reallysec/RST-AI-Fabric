// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { expect, test as setup } from "@playwright/test"

const username = process.env.E2E_USERNAME ?? "admin"
const password = process.env.E2E_PASSWORD

setup("sign in as admin", async ({ page }) => {
  setup.skip(!password, "Set E2E_PASSWORD to the admin password to run the smoke tests")
  await page.addInitScript({ content: "localStorage.setItem('rst-locale', 'zh')" })
  await page.goto("/login")
  await page.locator("#login-username").fill(username)
  await page.locator("#login-password").fill(password!)
  await page.locator("button[type=submit]").click()
  await expect(page.getByTestId("page")).toBeVisible()
  await page.context().storageState({ path: "e2e/.auth/admin.json" })
})
