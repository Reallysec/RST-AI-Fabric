// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { describe, expect, it } from "vitest"

import { parseRates } from "./benchmark-rates"

describe("benchmark rates", () => {
  it("reads rates separated by commas or spaces, sorted without repeats", () => {
    expect(parseRates("0.5, 1 2，4")).toEqual([0.5, 1, 2, 4])
    expect(parseRates(" 4,2,2, 0.25 ")).toEqual([0.25, 2, 4])
  })

  it("rejects empty, non-numeric and out-of-range input", () => {
    expect(parseRates("")).toBeNull()
    expect(parseRates("1, x")).toBeNull()
    expect(parseRates("0.05")).toBeNull()
    expect(parseRates("1001")).toBeNull()
    expect(parseRates(Array.from({ length: 17 }, (_, i) => i + 1).join(","))).toBeNull()
  })
})
