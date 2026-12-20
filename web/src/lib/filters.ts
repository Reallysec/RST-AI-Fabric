// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Helpers around the ReUI filters query, lifted from the solution-ai-ops-1 grid.
import type { FilterCondition } from "@/components/reui/filters/filters-query"

/** Conditions that actually constrain something (placeholder rows are dropped). */
export function getActiveFilters(filters: FilterCondition[]) {
  return filters.filter((filter) => {
    const { operator, values } = filter
    if (operator === "empty" || operator === "not_empty") return true
    if (!operator) return false
    if (!values || values.length === 0) return false
    if (values.every((v) => typeof v === "string" && v.trim() === "")) return false
    if (values.every((v) => v === null || v === undefined)) return false
    return true
  })
}

/** Stable key for "did the applied filters change". */
export function activeFiltersKey(active: FilterCondition[]) {
  return JSON.stringify(
    active.map((f) => ({
      field: f.field,
      operator: f.operator,
      values: f.values,
      negated: f.negated,
    }))
  )
}

/** `null` for an operator we do not implement, which keeps the row. */
function matchesCondition(
  fieldValue: unknown,
  operator: string,
  values: unknown[]
): boolean | null {
  const text = String(fieldValue ?? "").toLowerCase()
  switch (operator) {
    case "is":
    case "is_any_of":
      return values.includes(fieldValue)
    case "is_not":
    case "is_none_of":
      return !values.includes(fieldValue)
    case "contains": {
      const tokens = values.map((v) => String(v).trim()).filter(Boolean)
      if (tokens.length === 0) return true
      return tokens.some((token) => text.includes(token.toLowerCase()))
    }
    case "not_contains":
      return !values.some((v) => text.includes(String(v).toLowerCase()))
    case "starts_with":
      return values.some((v) => text.startsWith(String(v).toLowerCase()))
    case "ends_with":
      return values.some((v) => text.endsWith(String(v).toLowerCase()))
    case "empty":
      return fieldValue === "" || fieldValue == null
    case "not_empty":
      return fieldValue !== "" && fieldValue != null
    default:
      return null
  }
}

export function applyFilters<T>(
  rows: T[],
  filters: FilterCondition[],
  getValue: (row: T, field: string) => unknown
): T[] {
  const active = getActiveFilters(filters)
  if (active.length === 0) return rows
  return rows.filter((row) =>
    active.every(({ field, operator, values, negated }) => {
      const matches = matchesCondition(getValue(row, field), operator, values)
      if (matches === null) return true
      return negated ? !matches : matches
    })
  )
}
