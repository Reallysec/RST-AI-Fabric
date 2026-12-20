// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { describe, expect, it } from "vitest"

import { csvRows, decodeText, previewTable, tableFields } from "./table-preview"

const bytes = (...b: number[]) => new Uint8Array(b).buffer

describe("table preview", () => {
  it("reads quoted cells, empty lines and a missing final line break", () => {
    const want = [
      { no: 1, cells: ["id", "q"] },
      { no: 3, cells: ["1", 'a "b",\nc'] },
      { no: 5, cells: ["2", "d"] },
    ]
    const text = 'id,q\n\n1,"a ""b"",\nc"\n,\n2,d'
    for (const end of ["\n", "\r\n", "\r"]) expect(csvRows(text.replaceAll("\n", end))).toEqual(want)
    expect(previewTable("a\r\rb\r", false).rows).toEqual([["a"], ["b"]])
  })

  it("names the rows with more cells than the first", () => {
    const text = "id,q\n1,ok\n\n3,你好,请问天气\n4,ok,, \n"
    expect(previewTable(text, true).wide).toEqual({ count: 1, rows: [4] })
    expect(previewTable("q\n" + "a,b\n".repeat(9), true).wide).toEqual({ count: 9, rows: [2, 3, 4, 5, 6] })
    expect(previewTable("a\nb,c\n", false).wide.count).toBe(0)
  })

  it("gives no fields to send before the file was read", () => {
    const table = previewTable("id,question\n1,a\n", true)
    expect(tableFields(false, null, "m", "")).toBeNull()
    expect(tableFields(false, table, "m", "s")).toEqual({ model: "m", system: "s", header: true, prompt_column: 1 })
    expect(tableFields(true, null, "", "")).toEqual({})
  })

  it("finds the question column", () => {
    expect(previewTable("工号,问题\n1,你好\n", true)).toMatchObject({
      rows: [["工号", "问题"], ["1", "你好"]],
      header: true,
      promptColumn: 1,
    })
    expect(previewTable("你好\n再见\n", true)).toMatchObject({ header: false, promptColumn: 0 })
    expect(previewTable("问题\n再见\n", true)).toMatchObject({ header: true })
    expect(previewTable("a,b\n\nc\n", false)).toMatchObject({ rows: [["a,b"], ["c"]], header: false, promptColumn: 0 })
  })

  it("decodes UTF-8 cut inside a character, with a byte order mark, and GBK", () => {
    expect(decodeText(bytes(0xe4, 0xbd, 0xa0, 0xe5, 0xa5))).toBe("你")
    expect(decodeText(bytes(0xef, 0xbb, 0xbf, 0x61))).toBe("a")
    expect(decodeText(bytes(0xc4, 0xe3, 0xba, 0xc3))).toBe("你好")
  })
})
