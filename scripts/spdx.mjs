#!/usr/bin/env node
// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

/**
 * Adds the SPDX license and copyright header to source files.
 *
 *   node scripts/spdx.mjs          # add it where it is missing
 *   node scripts/spdx.mjs --check  # only check; exit 1 if a file has none
 *
 * Left out: database migrations (a published one never changes), and files copied from other projects, which keep
 * their own license (THIRD-PARTY-NOTICES.md).
 */
import { execFileSync } from "node:child_process"
import { existsSync, readFileSync, writeFileSync } from "node:fs"
import { dirname, join, resolve } from "node:path"
import { fileURLToPath } from "node:url"

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..")
const SCOPE = /\.(go|ts|tsx|js|mjs|css|sh)$/
const THIRD_PARTY = [/^web\/src\/components\/(ui|reui)\//, /^web\/src\/features\/nodes\/iso-kit\.ts$/]
const COMMERCIAL = /^(ee\/|web\/src\/ee\/|cmd\/server\/ee\.go$)/

function header(f) {
  const license = COMMERCIAL.test(f) ? "LicenseRef-RST-AI-Fabric-Commercial" : "AGPL-3.0-only"
  const lines = [`SPDX-License-Identifier: ${license}`, "SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd."]
  if (f.endsWith(".css")) return lines.map((l) => `/* ${l} */\n`).join("")
  return lines.map((l) => `${f.endsWith(".sh") ? "#" : "//"} ${l}\n`).join("")
}

const check = process.argv.includes("--check")
const files = execFileSync("git", ["ls-files", "-z", "--cached", "--others", "--exclude-standard"], { cwd: ROOT, encoding: "utf8", maxBuffer: 1 << 26 })
  .split("\0")
  .filter((f) => SCOPE.test(f) && !THIRD_PARTY.some((re) => re.test(f)) && existsSync(join(ROOT, f)))
const missing = []
for (const f of files) {
  const text = readFileSync(join(ROOT, f), "utf8")
  if (text.split("\n", 6).join("\n").includes("SPDX-License-Identifier:")) continue
  missing.push(f)
  if (check) continue
  const eol = text.includes("\r\n") ? "\r\n" : "\n"
  // The empty line keeps the header out of Go package documentation.
  const head = (header(f) + (f.endsWith(".sh") ? "" : "\n")).replaceAll("\n", eol)
  const start = text.startsWith("#!") ? text.indexOf("\n") + 1 : 0
  writeFileSync(join(ROOT, f), text.slice(0, start) + head + text.slice(start))
}
if (check && missing.length) {
  console.error(`spdx: ${missing.length} file(s) without an SPDX header (run: node scripts/spdx.mjs)`)
  for (const f of missing) console.error("  " + f)
  process.exit(1)
}
console.log(check ? "spdx: ok" : `spdx: added a header to ${missing.length} file(s)`)
