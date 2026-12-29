// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { expect, test, type Page } from "@playwright/test"

// Read-only walk through the console: every page renders, key dialogs open and
// close, and nothing is created, changed or deleted on the instance under test.

test.skip(!process.env.E2E_PASSWORD, "Set E2E_PASSWORD to the admin password to run the smoke tests")

test.beforeEach(async ({ page }) => {
  await page.addInitScript({ content: "localStorage.setItem('rst-locale', 'zh')" })
})

/** The page rendered its header and no region failed to load. */
async function expectPageOk(page: Page) {
  await expect(page.getByTestId("page-title")).toBeVisible()
  await expect(page.getByTestId("region-error")).toHaveCount(0)
  await expect(page.getByTestId("page-error")).toHaveCount(0)
}

const NAV = [
  "overview",
  "projects",
  "keys",
  "models",
  "logs",
  "usage",
  "nodes",
  "users",
  "audit",
  "alerts",
  "tokens",
  "playground",
  "integration",
  "settings",
]

/** The community edition has no license page. */
async function isCommunity(page: Page) {
  const res = await page.request.get("/api/license")
  return ((await res.json()) as { state: string }).state === "community"
}

test("every page in the sidebar renders", async ({ page }) => {
  await page.goto("/")
  const community = await isCommunity(page)
  await expect(page.getByTestId("nav-license")).toHaveCount(community ? 0 : 1)
  for (const scope of community ? NAV : [...NAV, "license"]) {
    await test.step(scope, async () => {
      await page.getByTestId(`nav-${scope}`).click()
      await expectPageOk(page)
      // Top-level pages show no breadcrumb: the title already names the page.
      await expect(page.getByRole("navigation", { name: "面包屑" })).toHaveCount(0)
    })
  }
})

test("every settings tab renders", async ({ page }) => {
  await page.goto("/settings")
  const tabs = page.locator("[data-testid^=settings-tab-]")
  await expect(tabs.first()).toBeVisible()
  const ids: string[] = []
  for (let i = 0; i < (await tabs.count()); i++) ids.push((await tabs.nth(i).getAttribute("data-testid"))!)
  expect(ids).toContain("settings-tab-system")
  for (const id of ids) {
    await test.step(id, async () => {
      await page.getByTestId(id).click()
      await expect(page.getByTestId(id)).toHaveAttribute("aria-selected", "true")
      await expect(page.getByTestId("region-error")).toHaveCount(0)
    })
  }
})

test("the key form opens with optional fields collapsed and closes without saving", async ({ page }) => {
  await page.goto("/keys")
  await expectPageOk(page)
  const create = page.getByRole("button", { name: /^创建 Key/ }).first()
  test.skip(await create.isDisabled(), "Creating keys needs a license")
  await create.click()
  const sheet = page.getByRole("dialog")
  await expect(sheet).toBeVisible()
  await expect(sheet.getByTestId("advanced-toggle")).toHaveAttribute("aria-expanded", "false")
  await page.keyboard.press("Escape")
  await expect(sheet).toBeHidden()
})

test("the license page shows activation only when it is needed", async ({ page }) => {
  test.skip(await isCommunity(page), "The community edition has no license page")
  await page.goto("/license")
  await expectPageOk(page)
  const replace = page.getByTestId("license-replace")
  if (await replace.count()) {
    // Licensed: the form opens on request and closes again.
    await expect(page.getByTestId("license-activate")).toHaveCount(0)
    await replace.click()
    await expect(replace).toHaveAttribute("aria-expanded", "true")
    await expect(page.getByTestId("license-activate")).toBeVisible()
    await replace.click()
    await expect(page.getByTestId("license-activate")).toHaveCount(0)
  } else {
    await expect(page.getByTestId("license-activate")).toBeVisible()
  }
})

test("the update history opens only the newest upgrade, and the notice ends when confirmed", async ({ page }) => {
  const notes = (version: string) => ({ version, notes: `改进\n- ${version} <b>纯文本</b>` })
  const item = (from: string, to: string, state: string) => ({
    id: to, from, to, state, source: "online", requested_by: "admin", started_at: "2026-12-24T01:00:00Z",
    finished_at: "2026-12-24T01:01:00Z", error: state === "succeeded" ? "" : "没有正常启动", running: state === "succeeded" ? to : from,
    versions: [notes(to)],
  })
  let notice: object | null = { from: "1.4.0", to: "1.6.0", versions: [notes("1.6.0"), { ...notes("1.5.0"), attention: "- 先备份" }] }
  await page.route("**/api/system/upgrade/history", (route) =>
    route.fulfill({ json: { items: [item("1.4.0", "1.6.0", "rolled_back"), item("1.3.0", "1.4.0", "succeeded"), item("1.2.0", "1.3.0", "succeeded")], recent: [], notice } })
  )
  await page.route("**/api/system/upgrade/history/ack", (route) => {
    notice = null
    return route.fulfill({ status: 204 })
  })
  await page.goto("/settings")
  const dialog = page.getByTestId("updated-dialog")
  await expect(dialog).toContainText("已从 1.4.0 更新到 1.6.0")
  await expect(dialog).toContainText("1.5.0")
  await expect(dialog).toContainText("先备份")
  await expect(dialog).toContainText("<b>纯文本</b>")
  await dialog.getByRole("button", { name: "知道了" }).click()
  await expect(dialog).toHaveCount(0)
  await page.reload()
  await page.getByTestId("settings-tab-system").click()
  const entries = page.getByTestId("upgrade-entry")
  await expect(entries).toHaveCount(3)
  await expect(entries.getByTestId("release-notes")).toHaveCount(1)
  await expect(entries.first()).toContainText("已回滚")
  await expect(entries.first()).toContainText("仍在运行 1.4.0")
  await expect(dialog).toHaveCount(0)
  await expect(page.getByRole("link", { name: "查看全部版本" })).toHaveAttribute("href", "https://github.com/Reallysec/RST-AI-Fabric/releases")
})

test("an unknown address shows the not-found page with a way home", async ({ page }) => {
  await page.goto("/no-such-page")
  await expect(page.getByTestId("page-not-found")).toBeVisible()
  await page.getByTestId("page-not-found").getByRole("link", { name: "返回总览" }).click()
  await expect(page).toHaveURL(/\/$/)
  await expect(page.getByTestId("page-title")).toBeVisible()
})

test("a span picked on the request chart narrows the log list and can be cleared", async ({ page }) => {
  await page.goto("/logs?range=30d")
  await expectPageOk(page)
  const chart = page.getByTestId("log-volume")
  const drawn = await chart.waitFor({ timeout: 5000 }).then(() => true, () => false)
  test.skip(!drawn, "No logs in the last 30 days")
  const box = (await chart.locator(".recharts-surface").first().boundingBox())!
  await page.mouse.move(box.x + box.width * 0.5, box.y + 30)
  await page.mouse.down()
  await page.mouse.move(box.x + box.width * 0.7, box.y + 30, { steps: 4 })
  const narrowed = page.waitForRequest((request) => /\/api\/logs\?.*\bto=/.test(request.url()))
  await page.mouse.up()
  await narrowed
  const clear = chart.getByRole("button", { name: "取消框选" })
  await clear.click()
  await expect(clear).toHaveCount(0)
})

test("the playground shows a second model on request", async ({ page }) => {
  await page.goto("/playground")
  await expectPageOk(page)
  await expect(page.getByTestId("model-pane")).toHaveCount(1)
  const compare = page.getByRole("button", { name: "对比" })
  test.skip(await compare.isDisabled(), "No enabled models")
  await compare.click()
  await expect(page.getByTestId("model-pane")).toHaveCount(2)
})

test("changed alert rules survive a change of tab and can be discarded", async ({ page }) => {
  await page.goto("/alerts")
  await expectPageOk(page)
  await page.getByRole("tab", { name: "规则" }).click()
  const rule = page.getByRole("switch", { name: "预算用尽" })
  const before = await rule.getAttribute("aria-checked")
  await expect(page.getByTestId("rules-save-bar")).toHaveCount(0)
  await rule.click()
  await page.getByRole("tab", { name: "渠道" }).click()
  await page.getByRole("tab", { name: "规则" }).click()
  await page.getByTestId("rules-save-bar").getByRole("button", { name: "放弃修改" }).click()
  await expect(rule).toHaveAttribute("aria-checked", before!)
  await expect(page.getByTestId("rules-save-bar")).toHaveCount(0)
})
