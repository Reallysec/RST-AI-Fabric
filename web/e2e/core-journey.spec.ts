// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { expect, test, type Page } from "@playwright/test"

// The core first-run task is: add a model, then a key. No license is needed for
// either. These cases run against the local gateway and its PostgreSQL database.
// No external license or model server is called.
//
// The first-run cases need an install with nothing in it yet. On an instance
// that already has data they skip, like smoke.spec.ts.

test.skip(!process.env.E2E_PASSWORD, "Set E2E_PASSWORD to the admin password to run the smoke tests")

test.beforeEach(async ({ page }) => {
  await page.addInitScript({ content: "localStorage.setItem('rst-locale', 'zh')" })
})

/** GET a console API path with the signed-in session. */
async function apiGet<T>(page: Page, path: string): Promise<T> {
  const res = await page.request.get(`/api${path}`)
  expect(res.ok(), `GET /api${path}: ${res.status()}`).toBe(true)
  return (await res.json()) as T
}

async function itemCount(page: Page, path: "/keys" | "/models") {
  return (await apiGet<{ items: unknown[] }>(page, path)).items.length
}

test("a fresh install points the empty overview at adding a model", async ({ page }) => {
  const overview = await apiGet<{ totals: { requests: number } }>(page, "/stats/overview?range=24h")
  test.skip(overview.totals.requests > 0, "Needs an overview with no requests in the last 24 hours")
  test.skip((await itemCount(page, "/models")) > 0, "Needs an install with no models")
  await page.goto("/")
  const action = page.getByTestId("overview-empty-action")
  await expect(action).toHaveText("添加模型")
  await expect(page.getByTestId("license-banner")).toHaveCount(0)
  await action.click()
  await expect(page).toHaveURL(/\/models$/)
})

test("the empty keys page offers to create a key", async ({ page }) => {
  test.skip((await itemCount(page, "/keys")) > 0, "Needs an install with no keys")
  await page.goto("/keys")
  await expect(page.getByRole("button", { name: /创建 Key/ }).first()).toBeEnabled()
})

test("a 40-character Chinese project name is saved and still there after reload", async ({ page }) => {
  const name = `审计${"客".repeat(38)}` // 40 characters, 120 bytes
  await page.goto("/projects")
  await page.getByRole("button", { name: "创建项目", exact: true }).click()
  const dialog = page.getByRole("dialog")
  await dialog.getByLabel("名称").fill(name)
  await dialog.getByTestId("form-submit").click()
  await expect(dialog).toBeHidden()
  await expect(page.getByText(name, { exact: true })).toBeVisible()

  await page.reload()
  await expect(page.getByText(name, { exact: true })).toBeVisible()

  await page.getByRole("button", { name: `${name} 的操作` }).click()
  await page.getByRole("menuitem", { name: "删除" }).click()
  await page.getByTestId("confirm-action").click()
  await expect(page.getByText(name, { exact: true })).toHaveCount(0)
})
