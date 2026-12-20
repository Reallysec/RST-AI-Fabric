// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { Progress } from "@/components/ui/progress"
import { formatCompact } from "@/lib/format"
import { t } from "@/lib/strings"

/** "used / budget" with a bar; budget 0 means unlimited (no bar). */
export function UsageBudget({
  used,
  budget,
  label,
}: {
  used: number
  budget: number
  label: string
}) {
  if (budget <= 0) {
    return (
      <span className="text-xs tabular-nums">
        {formatCompact(used)}
        <span className="text-muted-foreground"> / {t.common.unlimited}</span>
      </span>
    )
  }
  const pct = Math.min(100, (used / budget) * 100)
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <span className="text-xs tabular-nums">
        {formatCompact(used)}
        <span className="text-muted-foreground"> / {formatCompact(budget)}</span>
      </span>
      <Progress value={pct} aria-label={label} />
    </div>
  )
}
