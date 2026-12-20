#!/usr/bin/env node
// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

/**
 * Writes THIRD-PARTY-NOTICES.md: the licenses of the Go modules linked into the binaries and of the npm packages the
 * console is built from. Needs Go and installed web dependencies.
 *
 *   node scripts/notices.mjs          # write the file
 *   node scripts/notices.mjs --check  # exit 1 if a dependency is not in the file
 */
import { execFileSync } from "node:child_process"
import { existsSync, readdirSync, readFileSync, writeFileSync } from "node:fs"
import { dirname, join, resolve } from "node:path"
import { fileURLToPath } from "node:url"

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "..")
const OUT = join(ROOT, "THIRD-PARTY-NOTICES.md")
// Its style sheet is part of the console, though the CLI is a development dependency.
const EXTRA = ["shadcn"]
// Native builds of a package that is listed itself; which ones are installed depends on the machine.
const PLATFORM = /[-/](linux|win32|darwin|freebsd|openbsd|android|wasm32)(-|$)/

const run = (cmd, args, cwd = ROOT) =>
  // The released binaries are for Linux.
  execFileSync(cmd, args, { cwd, env: { ...process.env, GOOS: "linux" }, encoding: "utf8", maxBuffer: 1 << 28, shell: process.platform === "win32" && cmd === "pnpm" })
const read = (p) => readFileSync(p, "utf8").replaceAll("\r\n", "\n").trim()
const texts = (dir) =>
  readdirSync(dir).filter((f) => /^(licen[cs]e|copying|notice)/i.test(f) && !/\.(js|ts|json)$/.test(f)).sort().map((f) => read(join(dir, f)))

/** name -> { version, license, texts } */
const found = new Map()

const goList = run("go", ["list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}", "./cmd/agent", "./cmd/server", "./cmd/updater"])
for (const line of new Set(goList.split("\n").filter(Boolean))) {
  const [name, version, dir] = line.trim().split("\t")
  found.set(name, { version, license: "", texts: texts(dir) })
}

const npm = (args) => Object.values(JSON.parse(run("pnpm", ["licenses", "list", "--json", ...args], join(ROOT, "web")))).flat()
for (const p of [...npm(["--prod"]), ...npm(["--dev"]).filter((p) => EXTRA.includes(p.name))]) {
  if (PLATFORM.test(p.name)) continue
  const t = p.paths.flatMap((d) => (existsSync(d) ? texts(d) : []))
  found.set(p.name, { version: p.versions.join(", "), license: p.license, texts: [...new Set(t)], author: p.author, homepage: p.homepage })
}

if (process.argv.includes("--check")) {
  const now = new Set([...read(OUT).matchAll(/^- (\S+) (.+?)(?: \(.*\))?$/gm)].map((m) => `${m[1]} ${m[2]}`))
  const missing = [...found].map(([name, p]) => `${name} ${p.version}`).filter((x) => !now.has(x))
  if (missing.length) {
    console.error(`THIRD-PARTY-NOTICES.md is out of date (run: node scripts/notices.mjs); missing:\n  ${missing.join("\n  ")}`)
    process.exit(1)
  }
  console.log("notices: ok")
  process.exit(0)
}

// Packages with the same text share one entry.
const groups = new Map()
for (const [name, p] of [...found].sort(([a], [b]) => (a < b ? -1 : 1))) {
  const text = p.texts.length ? p.texts.join("\n\n") : `(${p.license}; the package contains no license text. Author: ${p.author || "see its home page"}. ${p.homepage || ""})`
  if (!groups.has(text)) groups.set(text, [])
  groups.get(text).push(`- ${name} ${p.version}${p.license ? ` (${p.license})` : ""}`)
}
const fence = (text) => "```\n" + text.replaceAll("```", "'''") + "\n```\n"
const body = [...groups].map(([text, names]) => `${names.join("\n")}\n\n${fence(text)}`).join("\n")
writeFileSync(OUT, `${read(join(ROOT, "scripts/notices-header.md"))}

### Go standard library and runtime

${fence(read(join(run("go", ["env", "GOROOT"]).trim(), "LICENSE")))}
### Go modules and npm packages

${body}`)
console.log(`notices: ${found.size} packages`)
