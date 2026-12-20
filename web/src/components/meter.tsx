// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { cn } from "@/lib/utils"

/**
 * Compact horizontal usage bar with warn/danger thresholds.
 * `value` and thresholds are fractions (0..1). `neutral` is for figures where
 * full is normal: vLLM reserves most of a GPU's memory, and a busy GPU is fine.
 */
export function Meter({
  value,
  label,
  warnAt = 0.8,
  dangerAt = 0.95,
  neutral = false,
  className,
}: {
  value: number
  label: string
  warnAt?: number
  dangerAt?: number
  neutral?: boolean
  className?: string
}) {
  const v = Math.max(0, Math.min(1, Number.isFinite(value) ? value : 0))
  const tone = neutral ? "bg-primary" : v >= dangerAt ? "bg-destructive" : v >= warnAt ? "bg-warning" : "bg-primary"
  return (
    <div
      role="meter"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(v * 100)}
      className={cn("bg-muted relative h-1.5 w-full overflow-hidden rounded-full", className)}
    >
      <div
        className={cn("h-full rounded-full transition-[width] duration-200", tone)}
        style={{ width: `${v * 100}%` }}
      />
    </div>
  )
}
