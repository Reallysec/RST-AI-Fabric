// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import type { LogHistogram } from "@/lib/api"

export type LogBar = {
  start: number
  end: number
  success: number
  client_error: number
  server_error: number
}

export type TimeWindow = { from: number; to: number }

/** The histogram as evenly spaced bars: the server leaves out empty ones. */
export function logBars(histogram: LogHistogram): LogBar[] {
  const step = histogram.step_seconds * 1000
  const first = histogram.items[0]
  if (!first || step <= 0) return []
  const byStart = new Map(histogram.items.map((item) => [Date.parse(item.t), item]))
  const anchor = Date.parse(first.t)
  const from = Date.parse(histogram.from)
  const to = Date.parse(histogram.to)
  const bars: LogBar[] = []
  for (let start = anchor - Math.ceil((anchor - from) / step) * step; start < to; start += step) {
    const item = byStart.get(start)
    bars.push({
      start,
      end: start + step,
      success: item?.success ?? 0,
      client_error: item?.client_error ?? 0,
      server_error: item?.server_error ?? 0,
    })
  }
  return bars
}

export function barTotal(bar: LogBar) {
  return bar.success + bar.client_error + bar.server_error
}
