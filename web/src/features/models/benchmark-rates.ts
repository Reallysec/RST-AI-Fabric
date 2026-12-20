// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

/** "0.5, 1 2，4" → [0.5, 1, 2, 4]; null unless 1–16 rates within 0.1–1000 (the server's limits). */
export function parseRates(text: string): number[] | null {
  const rates = text.split(/[\s,，、]+/).filter(Boolean).map(Number)
  if (rates.length < 1 || rates.length > 16 || rates.some((r) => !Number.isFinite(r) || r < 0.1 || r > 1000)) return null
  return [...new Set(rates)].sort((a, b) => a - b)
}
