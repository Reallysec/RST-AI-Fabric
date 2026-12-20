// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import type { UsageRow, UsageTotals, UsageTrendGroup, UsageTrendRow } from "@/lib/api"
import { displayKeyName, formatCompact, formatCost, formatNumber, fromDateParam, toDateParam } from "@/lib/format"
import { t } from "@/lib/strings"

export type SpendMetric = "cost" | "tokens" | "requests"

/** The leaf that gathers everything past the first few. */
export const OTHERS = "__others__"
/** Leaves a split shows, "others" included. */
export const MAX_LEAVES = 6

export type Leaf = UsageTotals & {
  id: string
  label: string
  /** Figures per day of the period, quiet days included. */
  daily: (UsageTotals & { day: string })[]
}

export function metricValue(row: UsageTotals, metric: SpendMetric) {
  if (metric === "cost") return row.cost
  if (metric === "tokens") return row.prompt_tokens + row.completion_tokens
  return row.requests
}

export function formatMetric(value: number, metric: SpendMetric, compact = false) {
  if (metric === "cost") return formatCost(value)
  return compact ? formatCompact(value) : formatNumber(value)
}

export function rowLabel(row: Pick<UsageRow, "id" | "name">, group: UsageTrendGroup | "day") {
  if (group === "key") return displayKeyName(row.id, row.name)
  return row.name || row.id || t.usage.unnamed
}

/** Every calendar day in [from, to], so quiet days show as gaps, not as missing ticks. */
export function daysBetween(from: string, to: string) {
  const out: string[] = []
  const end = fromDateParam(to)
  for (let d = fromDateParam(from); d <= end && out.length <= 366; d.setDate(d.getDate() + 1)) {
    out.push(toDateParam(d))
  }
  return out
}

const zero = (): UsageTotals => ({ requests: 0, errors: 0, prompt_tokens: 0, completion_tokens: 0, cost: 0 })

function add(to: UsageTotals, row: UsageTotals) {
  to.requests += row.requests
  to.errors += row.errors
  to.prompt_tokens += row.prompt_tokens
  to.completion_tokens += row.completion_tokens
  to.cost += row.cost
}

/** Rows gathered into one leaf. */
export function leafOf(id: string, label: string, rows: UsageTrendRow[], days: string[]): Leaf {
  const total = zero()
  const byDay = new Map(days.map((day) => [day, zero()]))
  for (const row of rows) {
    add(total, row)
    const day = byDay.get(row.day)
    if (day) add(day, row)
  }
  return { id, label, ...total, daily: [...byDay].map(([day, figures]) => ({ day, ...figures })) }
}

/**
 * A split's leaves, largest first. Items with nothing in this metric (rejected
 * requests have no cost) are left out, and the tail is gathered into one leaf.
 */
export function splitLeaves(rows: UsageTrendRow[], group: UsageTrendGroup, metric: SpendMetric, days: string[]) {
  const byId = new Map<string, UsageTrendRow[]>()
  for (const row of rows) byId.set(row.id, [...(byId.get(row.id) ?? []), row])
  const leaves = [...byId.entries()]
    .map(([id, own]) => leafOf(id, rowLabel(own[0], group), own, days))
    .filter((leaf) => metricValue(leaf, metric) > 0)
    .sort((a, b) => metricValue(b, metric) - metricValue(a, metric))
  if (leaves.length <= MAX_LEAVES) return { leaves, count: leaves.length }
  const top = leaves.slice(0, MAX_LEAVES - 1)
  const rest = leaves.slice(MAX_LEAVES - 1)
  const restRows = rest.flatMap((leaf) => byId.get(leaf.id) ?? [])
  return { leaves: [...top, leafOf(OTHERS, t.usage.othersCount(rest.length), restRows, days)], count: leaves.length }
}
