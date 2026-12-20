// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Adapted from ReUI ai-chat-7: the newest answers measured against each other,
// the bars meeting in the middle.
import { formatMs, formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

import { tokenRate, type Answer } from "./compare"

const v = t.playground.verdict

type Row = {
  label: string
  values: [number | null, number | null]
  format: (value: number) => string
  lowerLeads: boolean
}

function Side({ row, side }: { row: Row; side: 0 | 1 }) {
  const value = row.values[side]
  const other = row.values[side === 0 ? 1 : 0]
  const leads = value !== null && other !== null && value !== other && value < other === row.lowerLeads
  const share = value === null ? 0 : value / Math.max(value, other ?? 0, 1e-9)
  return (
    <div className={cn("flex min-w-0 items-center gap-2", side === 0 ? "flex-row" : "flex-row-reverse")}>
      <span
        className={cn(
          "min-w-16 flex-1 text-xs tabular-nums",
          side === 0 ? "text-end" : "text-start",
          leads ? "text-foreground font-medium" : "text-muted-foreground"
        )}
      >
        {value === null ? "-" : row.format(value)}
      </span>
      <span aria-hidden="true" className="bg-muted h-1 w-full max-w-40 overflow-hidden rounded-full">
        <span
          style={{ width: `${share * 100}%` }}
          className={cn("block h-full", side === 0 && "ms-auto", leads ? "bg-primary" : "bg-muted-foreground/40")}
        />
      </span>
    </div>
  )
}

export function VerdictStrip({ a, b }: { a: Answer; b: Answer }) {
  const rows: Row[] = [
    { label: v.ttft, values: [a.ttft_ms, b.ttft_ms], format: formatMs, lowerLeads: true },
    { label: v.latency, values: [a.latency_ms, b.latency_ms], format: formatMs, lowerLeads: true },
    {
      label: v.rate,
      values: [tokenRate(a), tokenRate(b)],
      format: (value) => formatNumber(Math.round(value)),
      lowerLeads: false,
    },
  ]
  return (
    <div role="status" data-testid="verdict" className="flex shrink-0 flex-col gap-1.5 border-t px-4 py-3">
      {rows.map((row) => (
        <div key={row.label} className="grid grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] items-center gap-3">
          <Side row={row} side={0} />
          <span className="text-muted-foreground w-16 text-center text-xs">{row.label}</span>
          <Side row={row} side={1} />
        </div>
      ))}
    </div>
  )
}
