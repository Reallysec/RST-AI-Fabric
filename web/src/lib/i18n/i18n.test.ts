// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { describe, expect, it } from "vitest"

import { en } from "@/lib/i18n/en"
import { zh } from "@/lib/i18n/zh"

type Leaf = { path: string; kind: string; arity?: number; empty: boolean }

function leaves(node: unknown, prefix = ""): Leaf[] {
  if (typeof node === "function") return [{ path: prefix, kind: "function", arity: node.length, empty: false }]
  if (node && typeof node === "object" && !Array.isArray(node)) {
    return Object.entries(node).flatMap(([k, v]) => leaves(v, prefix ? `${prefix}.${k}` : k))
  }
  return [{ path: prefix, kind: typeof node, empty: typeof node === "string" && node.trim() === "" }]
}

const zhLeaves = leaves(zh)
const enLeaves = leaves(en)
const byPath = (list: Leaf[]) => new Map(list.map((l) => [l.path, l]))

describe("i18n dictionaries", () => {
  it("have the same keys in Chinese and English", () => {
    const zhPaths = zhLeaves.map((l) => l.path).sort()
    const enPaths = enLeaves.map((l) => l.path).sort()
    expect(enPaths).toEqual(zhPaths)
  })

  it("agree on whether each entry is text or a function, and its argument count", () => {
    const enMap = byPath(enLeaves)
    const mismatched = zhLeaves
      .filter((z) => {
        const e = enMap.get(z.path)
        return !e || e.kind !== z.kind || e.arity !== z.arity
      })
      .map((z) => z.path)
    expect(mismatched).toEqual([])
  })

  it("have no empty text", () => {
    const empty = [...zhLeaves.filter((l) => l.empty).map((l) => `zh:${l.path}`), ...enLeaves.filter((l) => l.empty).map((l) => `en:${l.path}`)]
    expect(empty).toEqual([])
  })
})
