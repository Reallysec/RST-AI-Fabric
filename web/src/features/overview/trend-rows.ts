// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { formatPercent } from "@/lib/format"

export type TrendPoint = { t: string; value: number | null }

export type TrendRow = {
  t: string
  value: number | null
  previousT?: string
  previous: number | null
  /** The bucket is still filling, so its figure is not final. */
  unfinished: boolean
  /** The line of finished buckets. */
  current: number | null
  /** The faint line from the last finished bucket to the unfinished one. */
  pending: number | null
}

/** Pairs each bucket with the matching one of the period before. */
export function trendRows(
  points: TrendPoint[],
  previous: TrendPoint[] | undefined,
  hourly: boolean,
  now = Date.now()
): TrendRow[] {
  const length = (hourly ? 1 : 24) * 3_600_000
  const open = points.length > 1 && new Date(points[points.length - 1].t).getTime() + length > now
  return points.map((point, index) => {
    const fromEnd = points.length - 1 - index
    return {
      t: point.t,
      value: point.value,
      previousT: previous?.[index]?.t,
      previous: previous?.[index]?.value ?? null,
      unfinished: open && fromEnd === 0,
      current: open && fromEnd === 0 ? null : point.value,
      pending: open && fromEnd <= 1 ? point.value : null,
    }
  })
}

export type Change = {
  amount: number
  label: string
  tone: "neutral" | "good" | "watch" | "bad"
}

/**
 * The change against the period before, or null when there is none or nothing
 * to compare with. Only metrics where less is better are judged: more traffic
 * or spend is neither good nor bad news.
 */
export function changeOf({
  value,
  previous,
  ratio,
  lowerIsBetter,
}: {
  value: number | null
  previous?: number | null
  ratio?: boolean
  lowerIsBetter?: boolean
}): Change | null {
  if (value == null || previous == null || (!ratio && previous === 0)) return null
  const raw = ratio ? value - previous : value / previous - 1
  // What rounds to zero in the label is no change.
  const amount = Math.abs(raw) < (ratio ? 0.00005 : 0.0005) ? 0 : raw
  const sign = amount > 0 ? "+" : amount < 0 ? "-" : ""
  const size = Math.abs(amount)
  const label = ratio
    ? `${sign}${(size * 100).toFixed(2)}pp`
    : size >= 10
      ? `${sign}${(size + 1).toFixed(0)}x`
      : `${sign}${formatPercent(size).replace(/(\.\d)\d%$/, "$1%")}`
  // Small swings are noise; past the second limit it is a setback.
  const [noise, limit] = ratio ? [0.001, 0.01] : [0.05, 0.2]
  const tone = !lowerIsBetter || size < noise ? "neutral" : amount < 0 ? "good" : size < limit ? "watch" : "bad"
  return amount === 0 ? null : { amount, label, tone }
}
