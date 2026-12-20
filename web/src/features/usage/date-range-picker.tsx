// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Date range filter for the usage page: shortcuts on the left, the ReUI date
// selector (by day / month / quarter / year) on the right, applied on confirm.
import { CalendarIcon } from "lucide-react"
import { useMemo, useState } from "react"

import { DateSelector, type DateSelectorPeriodType, type DateSelectorValue } from "@/components/reui/date-selector"
import { Button } from "@/components/ui/button"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Separator } from "@/components/ui/separator"
import { fromDateParam, toDateParam } from "@/lib/format"
import { t } from "@/lib/strings"

export type DateRange = { from: string; to: string }

const PRESETS = ["month", "lastMonth", "7d", "30d"] as const
type Preset = (typeof PRESETS)[number]
const PERIODS: DateSelectorPeriodType[] = ["day", "month", "quarter", "year"]

export function shiftDays(date: Date, days: number) {
  const d = new Date(date)
  d.setDate(d.getDate() + days)
  return d
}

export function presetRange(preset: Preset): DateRange {
  const today = new Date()
  switch (preset) {
    case "month":
      return { from: toDateParam(new Date(today.getFullYear(), today.getMonth(), 1)), to: toDateParam(today) }
    case "lastMonth":
      return {
        from: toDateParam(new Date(today.getFullYear(), today.getMonth() - 1, 1)),
        to: toDateParam(new Date(today.getFullYear(), today.getMonth(), 0)),
      }
    case "7d":
      return { from: toDateParam(shiftDays(today, -6)), to: toDateParam(today) }
    case "30d":
      return { from: toDateParam(shiftDays(today, -29)), to: toDateParam(today) }
  }
}

/** The server rejects ranges where to - from exceeds 366 days. */
export const MAX_RANGE_DAYS = 366

/** Days between two YYYY-MM-DD dates (to - from). */
export function rangeDays({ from, to }: DateRange) {
  const ms = (s: string) => {
    const [y, m, d] = s.split("-").map(Number)
    return Date.UTC(y, m - 1, d)
  }
  return Math.round((ms(to) - ms(from)) / 86_400_000)
}

function matchPreset({ from, to }: DateRange): Preset | undefined {
  return PRESETS.find((p) => {
    const r = presetRange(p)
    return r.from === from && r.to === to
  })
}

/** Selector value -> inclusive [from, to], clamped to today. */
function toRange(v: DateSelectorValue | undefined): DateRange | null {
  if (!v) return null
  const day = (y: number, m: number, d: number) => toDateParam(new Date(y, m, d))
  const pair = (single: { year: number; value: number } | undefined) => {
    const start = v.rangeStart ?? single
    return start ? { start, end: v.rangeEnd ?? start } : null
  }
  let from: string
  let to: string
  switch (v.period) {
    case "day": {
      if (!v.startDate) return null
      from = toDateParam(v.startDate)
      to = toDateParam(v.endDate ?? v.startDate)
      break
    }
    case "month": {
      const p = pair(v.year !== undefined && v.month !== undefined ? { year: v.year, value: v.month } : undefined)
      if (!p) return null
      from = day(p.start.year, p.start.value, 1)
      to = day(p.end.year, p.end.value + 1, 0)
      break
    }
    case "quarter": {
      const p = pair(v.year !== undefined && v.quarter !== undefined ? { year: v.year, value: v.quarter } : undefined)
      if (!p) return null
      from = day(p.start.year, p.start.value * 3, 1)
      to = day(p.end.year, p.end.value * 3 + 3, 0)
      break
    }
    case "year": {
      const p = pair(v.year !== undefined ? { year: v.year, value: 0 } : undefined)
      if (!p) return null
      from = day(p.start.year, 0, 1)
      to = day(p.end.year, 11, 31)
      break
    }
    default:
      return null
  }
  if (from > to) [from, to] = [to, from]
  const today = toDateParam(new Date())
  if (to > today) to = today
  if (from > today) from = today
  return { from, to }
}

export function DateRangePicker({ value, onChange }: { value: DateRange; onChange: (range: DateRange) => void }) {
  const [open, setOpen] = useState(false)
  const [draft, setDraft] = useState<DateSelectorValue>()
  const [maxYear] = useState(() => new Date().getFullYear())
  const active = matchPreset(value)
  const draftRange = toRange(draft)
  const tooLong = draftRange !== null && rangeDays(draftRange) > MAX_RANGE_DAYS
  // The selector re-syncs whenever `value` changes identity, so keep it stable.
  const initial = useMemo<DateSelectorValue>(
    () => ({ period: "day", operator: "between", startDate: fromDateParam(value.from), endDate: fromDateParam(value.to) }),
    [value.from, value.to]
  )

  const apply = (range: DateRange) => {
    onChange(range)
    setOpen(false)
  }

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        if (next) setDraft(undefined)
        setOpen(next)
      }}
    >
      <PopoverTrigger
        render={<Button type="button" variant="outline" size="sm" className="font-normal" aria-label={t.usage.range} />}
      >
        <CalendarIcon data-icon="inline-start" aria-hidden="true" />
        {active ? <span className="font-medium">{t.usage.preset[active]}</span> : null}
        <span className={active ? "text-muted-foreground tabular-nums" : "tabular-nums"}>
          {value.from} ~ {value.to}
        </span>
      </PopoverTrigger>
      <PopoverContent className="w-auto max-w-[calc(100vw-2rem)] p-0" align="end">
        <div className="flex flex-col sm:flex-row">
          <div className="flex flex-row flex-wrap gap-1 p-3 sm:w-32 sm:flex-col">
            {PRESETS.map((p) => (
              <Button
                key={p}
                type="button"
                size="sm"
                variant={active === p ? "secondary" : "ghost"}
                className="justify-start font-normal"
                onClick={() => apply(presetRange(p))}
              >
                {t.usage.preset[p]}
              </Button>
            ))}
          </div>
          <Separator orientation="vertical" className="hidden sm:block" />
          <div className="p-3">
            {/* Range-only: the operator row (is / before / after) does not apply here. */}
            <DateSelector
              key={open ? "open" : "closed"}
              className="[&>div:first-child]:hidden"
              value={draft ?? initial}
              onChange={setDraft}
              presetMode="between"
              periodTypes={PERIODS}
              showInput={false}
              maxYear={maxYear}
              minYear={maxYear - 2}
              i18n={t.usage.picker}
            />
          </div>
        </div>
        <Separator />
        <div className="flex items-center justify-between gap-3 p-3">
          <span
            className={tooLong ? "text-destructive text-xs" : "text-muted-foreground text-xs tabular-nums"}
            aria-live="polite"
          >
            {tooLong
              ? t.usage.rangeTooLong
              : draftRange
                ? `${draftRange.from} ~ ${draftRange.to}`
                : `${value.from} ~ ${value.to}`}
          </span>
          <div className="flex gap-2">
            <Button type="button" variant="outline" size="sm" onClick={() => setOpen(false)}>
              {t.usage.picker.cancel}
            </Button>
            <Button type="button" size="sm" disabled={!draftRange || tooLong}
              onClick={() => draftRange && !tooLong && apply(draftRange)}
            >
              {t.usage.picker.apply}
            </Button>
          </div>
        </div>
      </PopoverContent>
    </Popover>
  )
}
