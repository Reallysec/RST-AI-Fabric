// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Reads the start of a .csv or .txt file, so that the form can offer its
// columns and show the first question. The gateway reads the file itself
// (internal/gateway/batch_convert.go) and detects the encoding the same way.

const HEAD_BYTES = 256 * 1024

const PROMPT_NAME = /^(prompt|question|query|input|text|content|问题|提问|题目|提示词|内容|输入|文本)$/i

/** How many rows wider than the first one are named, as in the gateway. */
const MAX_WIDE_ROWS = 5

export type TablePreview = {
  /** The first two rows that are not blank. */
  rows: string[][]
  /** Guesses the person can change. */
  header: boolean
  promptColumn: number
  /** Rows with more cells than the first one, whose question may be cut. */
  wide: { count: number; rows: number[] }
  /** Only the start of the file was read. */
  partial: boolean
}

/** UTF-8, or else GB18030, which Chinese Excel saves by default. */
export function decodeText(bytes: ArrayBuffer): string {
  try {
    // stream: the head may end inside a character.
    return new TextDecoder("utf-8", { fatal: true }).decode(bytes, { stream: true })
  } catch {
    return new TextDecoder("gb18030").decode(bytes)
  }
}

type Row = { /** As a spreadsheet counts. */ no: number; cells: string[] }

/** The rows of a CSV text, blank ones left out. */
export function csvRows(source: string): Row[] {
  const text = source.replace(/\r\n?/g, "\n")
  const rows: Row[] = []
  let no = 0
  let row: string[] = []
  let cell = ""
  let quoted = false
  const endRow = () => {
    row.push(cell)
    cell = ""
    no++
    if (row.some((c) => c.trim() !== "")) rows.push({ no, cells: row })
    row = []
  }
  for (let i = 0; i < text.length; i++) {
    const c = text[i]
    if (quoted) {
      if (c !== '"') cell += c
      else if (text[i + 1] === '"') cell += text[i++]
      else quoted = false
    } else if (c === '"' && cell === "") quoted = true
    else if (c === ",") {
      row.push(cell)
      cell = ""
    } else if (c === "\n") endRow()
    else cell += c
  }
  endRow()
  return rows
}

export function previewTable(text: string, csv: boolean, partial = false): TablePreview {
  const all = csv
    ? csvRows(text)
    : text
        .split(/\r\n?|\n/)
        .filter((l) => l.trim() !== "")
        .map((l, i) => ({ no: i + 1, cells: [l] }))
  const first = all[0]?.cells ?? []
  const named = first.findIndex((c) => PROMPT_NAME.test(c.trim()))
  const wide = all.filter((r) => r.cells.slice(first.length).some((c) => c.trim() !== ""))
  return {
    rows: all.slice(0, 2).map((r) => r.cells),
    header: csv && (first.length > 1 || named >= 0),
    promptColumn: Math.max(named, 0),
    wide: { count: wide.length, rows: wide.slice(0, MAX_WIDE_ROWS).map((r) => r.no) },
    partial,
  }
}

export async function readPreview(file: File): Promise<TablePreview> {
  const head = await file.slice(0, HEAD_BYTES).arrayBuffer()
  return previewTable(decodeText(head), file.name.toLowerCase().endsWith(".csv"), file.size > HEAD_BYTES)
}

/**
 * The fields that tell the gateway how to read the file, null while that is not
 * known: without them it would take column 1 and a header as a question.
 */
export function tableFields(isJsonl: boolean, table: TablePreview | null, model: string, system: string) {
  if (isJsonl) return {}
  return table && { model, system, header: table.header, prompt_column: table.promptColumn }
}
