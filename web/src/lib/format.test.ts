// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { describe, expect, it } from "vitest"

import { formatCost, formatMiB, formatMs, formatPercent, fromDateParam, toDateParam } from "@/lib/format"

describe("formatCost", () => {
  it("shows yuan with two decimals and a leading minus", () => {
    expect(formatCost(1234.5)).toBe("¥1,234.50")
    expect(formatCost(-20)).toBe("-¥20.00")
    expect(formatCost(0)).toBe("¥0.00")
  })

  it("keeps tiny non-zero amounts from reading as zero", () => {
    expect(formatCost(0.0042)).toBe("¥0.0042")
    expect(formatCost(0.00001)).toBe("<¥0.0001")
    expect(formatCost(-0.00001)).toBe(">-¥0.0001")
  })
})

describe("formatMs", () => {
  it("switches to seconds at one second", () => {
    expect(formatMs(999.4)).toBe("999 ms")
    expect(formatMs(1500)).toBe("1.50 s")
    expect(formatMs(null)).toBe("-")
  })
})

describe("formatMiB", () => {
  it("uses GB from 1024 MiB, without decimals from 10 GB", () => {
    expect(formatMiB(512)).toBe("512 MB")
    expect(formatMiB(1536)).toBe("1.5 GB")
    expect(formatMiB(81920)).toBe("80 GB")
  })
})

describe("formatPercent", () => {
  it("keeps two decimals below 10%", () => {
    expect(formatPercent(0.0123)).toBe("1.23%")
    expect(formatPercent(0.5)).toBe("50.0%")
  })
})

describe("date params", () => {
  it("round-trips a local calendar date", () => {
    const d = fromDateParam("2026-03-09")
    expect(d.getFullYear()).toBe(2026)
    expect(d.getMonth()).toBe(2)
    expect(d.getDate()).toBe(9)
    expect(toDateParam(d)).toBe("2026-03-09")
  })
})
