// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Smoke check against a running instance: console loads, admin can sign in, core list APIs answer.
// No dependencies (Node 18+).
//
//   SMOKE_URL=http://127.0.0.1:8080 SMOKE_PASSWORD=... node scripts/smoke.mjs
//   SMOKE_USER defaults to admin. The account must not have 2FA enabled.
const base = (process.env.SMOKE_URL || "").replace(/\/$/, "")
const user = process.env.SMOKE_USER || "admin"
const password = process.env.SMOKE_PASSWORD
if (!base || !password) {
  console.error("set SMOKE_URL and SMOKE_PASSWORD")
  process.exit(2)
}

let failed = 0
let cookie = ""
const check = (name, ok, detail = "") => {
  console.log(`${ok ? "PASS" : "FAIL"} ${name}${!ok && detail ? " :: " + String(detail).slice(0, 200) : ""}`)
  if (!ok) failed++
}
const req = async (method, path, body) => {
  const r = await fetch(base + path, {
    method,
    headers: { "Content-Type": "application/json", ...(cookie && { Cookie: cookie }) },
    body: body && JSON.stringify(body),
    signal: AbortSignal.timeout(15000),
  })
  const set = r.headers.get("set-cookie")
  if (set) cookie = set.split(";")[0]
  return { status: r.status, text: await r.text() }
}

try {
  const home = await req("GET", "/")
  check("console HTML", home.status === 200 && /<div id="root"/.test(home.text), home.status)

  const login = await req("POST", "/api/auth/login", { username: user, password })
  check("sign in", login.status === 200 && cookie !== "", `${login.status} ${login.text}`)

  const me = await req("GET", "/api/auth/me")
  check("GET /api/auth/me", me.status === 200, me.status)

  for (const path of ["/api/models", "/api/projects", "/api/keys", "/api/nodes"]) {
    const r = await req("GET", path)
    let items
    try { items = JSON.parse(r.text).items } catch {}
    check(`GET ${path}`, r.status === 200 && Array.isArray(items ?? []), `${r.status} ${r.text}`)
  }
} catch (e) {
  check("reach " + base, false, e.message)
}

console.log(failed ? `\nsmoke: ${failed} failed` : "\nsmoke: ok")
process.exit(failed ? 1 : 0)
