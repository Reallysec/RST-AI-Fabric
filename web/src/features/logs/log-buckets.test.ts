// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { describe, expect, it } from "vitest"

import { barTotal, logBars } from "./log-buckets"

const at = (minute: number) => new Date(Date.UTC(2026, 0, 1, 10, minute)).toISOString()

describe("logBars", () => {
  it("fills the gaps the server leaves out, on the server's own grid", () => {
    const bars = logBars({
      from: at(3),
      to: at(22),
      step_seconds: 300,
      items: [
        { t: at(10), success: 4, client_error: 1, server_error: 0 },
        { t: at(20), success: 0, client_error: 0, server_error: 2 },
      ],
    })
    expect(bars.map((bar) => new Date(bar.start).getUTCMinutes())).toEqual([0, 5, 10, 15, 20])
    expect(bars.map(barTotal)).toEqual([0, 0, 5, 0, 2])
  })

  it("keeps a first bar that starts before the range", () => {
    const bars = logBars({
      from: at(3),
      to: at(8),
      step_seconds: 300,
      items: [{ t: at(0), success: 1, client_error: 0, server_error: 0 }],
    })
    expect(bars.map((bar) => new Date(bar.start).getUTCMinutes())).toEqual([0, 5])
  })

  it("has no bars without requests", () => {
    expect(logBars({ from: at(0), to: at(9), step_seconds: 60, items: [] })).toEqual([])
  })
})
