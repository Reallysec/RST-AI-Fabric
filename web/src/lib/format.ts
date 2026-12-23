// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { t } from "@/lib/strings"
import { intlLocale } from "@/lib/i18n/locale"

const numberFormat = new Intl.NumberFormat(intlLocale)

// zh-CN compacts to 10^4 / 10^8 units (wan / yi), en-US to K / M / B: one
// decimal below 100 units ("1.2K"), none above ("988M").
const compactFormat = new Intl.NumberFormat(intlLocale, {
  notation: "compact",
  maximumFractionDigits: 1,
  maximumSignificantDigits: 3,
  roundingPriority: "lessPrecision",
})

export function formatNumber(value: number) {
  return numberFormat.format(value)
}

export function formatCompact(value: number) {
  if (value >= 10_000) return compactFormat.format(value)
  return numberFormat.format(value)
}

export function formatPercent(value: number) {
  return `${(value * 100).toFixed(value < 0.1 ? 2 : 1)}%`
}

export function formatMs(value: number | null | undefined) {
  if (value == null) return "-"
  if (value >= 1000) return `${(value / 1000).toFixed(2)} s`
  return `${Math.round(value)} ms`
}

const dateTimeFormat = new Intl.DateTimeFormat(intlLocale, {
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
})

const dateFormat = new Intl.DateTimeFormat(intlLocale, {
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
})

export function formatDateTime(value: string | null | undefined) {
  if (!value) return "-"
  const d = new Date(value)
  return Number.isNaN(d.getTime()) ? "-" : dateTimeFormat.format(d)
}

export function formatDate(value: string | null | undefined) {
  if (!value) return "-"
  const d = new Date(value)
  return Number.isNaN(d.getTime()) ? "-" : dateFormat.format(d)
}

export function formatSeriesTick(value: string, hourly: boolean) {
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return value
  if (hourly) return `${String(d.getHours()).padStart(2, "0")}:00`
  return `${d.getMonth() + 1}/${d.getDate()}`
}

const costFormat = new Intl.NumberFormat(intlLocale, {
  minimumFractionDigits: 2,
  maximumFractionDigits: 2,
})

/** Money in yuan (always shown as ¥), two decimals; tiny non-zero amounts keep 4 so they don't read as 0. */
export function formatCost(value: number) {
  const sign = value < 0 ? "-" : ""
  const abs = Math.abs(value)
  if (abs > 0 && abs < 0.0001) return `${sign === "-" ? ">-" : "<"}¥0.0001`
  if (abs > 0 && abs < 0.01) return `${sign}¥${abs.toFixed(4)}`
  return `${sign}¥${costFormat.format(abs)}`
}

const relativeFormat = new Intl.RelativeTimeFormat(intlLocale, { numeric: "auto" })

/** "3 minutes ago" style in the console locale; "-" when missing. */
export function formatRelative(value: string | null | undefined) {
  if (!value) return "-"
  const then = new Date(value).getTime()
  if (Number.isNaN(then)) return "-"
  const sec = Math.round((then - Date.now()) / 1000)
  const abs = Math.abs(sec)
  if (abs < 60) return relativeFormat.format(sec, "second")
  if (abs < 3600) return relativeFormat.format(Math.round(sec / 60), "minute")
  if (abs < 86400) return relativeFormat.format(Math.round(sec / 3600), "hour")
  return relativeFormat.format(Math.round(sec / 86400), "day")
}

/** MiB as "12.3 GB" / "512 MB". */
export function formatFileSize(bytes: number) {
  return bytes < 1024 * 1024 ? `${Math.max(1, Math.round(bytes / 1024))} KB` : formatMiB(bytes / 1024 / 1024)
}

export function formatMiB(mib: number) {
  if (mib >= 1024) return `${(mib / 1024).toFixed(mib >= 10240 ? 0 : 1)} GB`
  return `${Math.round(mib)} MB`
}

/** Local calendar date as YYYY-MM-DD (the format /api/usage expects). */
export function toDateParam(date: Date) {
  const y = date.getFullYear()
  const m = String(date.getMonth() + 1).padStart(2, "0")
  const d = String(date.getDate()).padStart(2, "0")
  return `${y}-${m}-${d}`
}

/** Parse YYYY-MM-DD as a local date (not UTC midnight). */
export function fromDateParam(value: string) {
  const [y, m, d] = value.split("-").map(Number)
  return new Date(y, (m ?? 1) - 1, d ?? 1)
}

/**
 * Key names come from the server in Chinese for two synthetic cases: the
 * console playground (key id "playground") and keys deleted since the usage
 * was recorded ("(已删除) <id>"). Show them in the console language.
 */
export function displayKeyName(id: string, name: string) {
  if (id === "playground") return t.common.playgroundKey
  if (name.startsWith("(已删除) ")) return t.common.deletedKey(name.slice("(已删除) ".length))
  if (!name && id) return t.common.deletedKey(id)
  return name
}
