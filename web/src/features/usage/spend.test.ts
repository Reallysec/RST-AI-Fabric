// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { describe, expect, it } from "vitest"

import type { UsageTrendRow } from "@/lib/api"

import { daysBetween, MAX_LEAVES, OTHERS, splitLeaves } from "./spend"

const row = (id: string, day: string, cost: number): UsageTrendRow => ({
  id,
  name: id,
  day,
  cost,
  requests: 1,
  errors: 0,
  prompt_tokens: 10,
  completion_tokens: 5,
})

const days = daysBetween("2026-01-01", "2026-01-03")

describe("splitLeaves", () => {
  it("ranks by the metric and fills quiet days", () => {
    const { leaves } = splitLeaves(
      [row("a", "2026-01-01", 1), row("b", "2026-01-02", 5), row("a", "2026-01-03", 2), row("free", "2026-01-01", 0)],
      "model",
      "cost",
      days
    )
    expect(leaves.map((leaf) => [leaf.id, leaf.cost])).toEqual([["b", 5], ["a", 3]])
    expect(leaves[1].daily.map((point) => point.cost)).toEqual([1, 0, 2])
  })

  it("gathers the tail so the parts still add up to the total", () => {
    const rows = Array.from({ length: MAX_LEAVES + 3 }, (_, i) => row(`m${i}`, "2026-01-01", i + 1))
    const { leaves, count } = splitLeaves(rows, "model", "cost", days)
    expect(count).toBe(MAX_LEAVES + 3)
    expect(leaves).toHaveLength(MAX_LEAVES)
    expect(leaves[MAX_LEAVES - 1].id).toBe(OTHERS)
    expect(leaves.reduce((sum, leaf) => sum + leaf.cost, 0)).toBe(rows.reduce((sum, r) => sum + r.cost, 0))
  })
})
