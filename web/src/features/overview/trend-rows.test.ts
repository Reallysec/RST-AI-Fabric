// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { describe, expect, it } from "vitest"

import { changeOf, trendRows } from "./trend-rows"

const at = (hour: number) => new Date(2026, 11, 11, hour).toISOString()

describe("trendRows", () => {
  const points = [1, 2, 3].map((value) => ({ t: at(value), value }))

  it("draws the bucket that is still filling apart from the finished ones", () => {
    const rows = trendRows(points, undefined, true, new Date(2026, 11, 11, 3, 20).getTime())
    expect(rows.map((row) => row.current)).toEqual([1, 2, null])
    expect(rows.map((row) => row.pending)).toEqual([null, 2, 3])
    expect(rows.map((row) => row.unfinished)).toEqual([false, false, true])
  })

  it("draws one line once the last bucket is over", () => {
    const rows = trendRows(points, undefined, true, new Date(2026, 11, 11, 4).getTime())
    expect(rows.map((row) => row.current)).toEqual([1, 2, 3])
    expect(rows.every((row) => row.pending === null)).toBe(true)
  })

  it("pairs each bucket with the one of the period before", () => {
    const rows = trendRows(points, [{ t: at(0), value: 9 }], true, new Date(2026, 11, 12).getTime())
    expect(rows.map((row) => row.previous)).toEqual([9, null, null])
  })
})

describe("changeOf", () => {
  it("reports traffic without judging it", () => {
    expect(changeOf({ value: 50, previous: 100 })).toMatchObject({ label: "-50.0%", tone: "neutral" })
  })

  it("judges figures where less is better", () => {
    const latency = (value: number) => changeOf({ value, previous: 100, lowerIsBetter: true })?.tone
    expect([latency(80), latency(102), latency(110), latency(150)]).toEqual(["good", "neutral", "watch", "bad"])
  })

  it("compares rates in percentage points", () => {
    expect(changeOf({ value: 0.03, previous: 0, ratio: true, lowerIsBetter: true })).toMatchObject({
      label: "+3.00pp",
      tone: "bad",
    })
  })

  it("has nothing to say without a base or a change", () => {
    expect(changeOf({ value: 5, previous: 0 })).toBeNull()
    expect(changeOf({ value: 5, previous: null })).toBeNull()
    expect(changeOf({ value: 5, previous: 5 })).toBeNull()
  })
})
