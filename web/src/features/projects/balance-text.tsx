// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { formatCost } from "@/lib/format"

/** Balance in yuan: danger at ≤ 0, warning below 100. */
export function BalanceText({ value, className }: { value: number; className?: string }) {
  const tone = value <= 0 ? "text-destructive" : value < 100 ? "text-warning-foreground" : ""
  return <span className={`tabular-nums ${tone} ${className ?? ""}`}>{formatCost(value)}</span>
}
