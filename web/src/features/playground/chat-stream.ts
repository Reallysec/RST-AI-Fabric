// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { t } from "@/lib/strings"

export type Chunk = {
  choices?: { delta?: { content?: string; reasoning_content?: string; reasoning?: string } }[]
  usage?: { prompt_tokens?: number; completion_tokens?: number }
  /** Mid-stream failure: OpenAI `{error:{message}}`, Anthropic `{type:"error",error:{message}}`. */
  error?: { message?: string } | string
}

/** Message of an error chunk, or null for a normal chunk. */
function chunkError(c: Chunk): string | null {
  if (c.error === undefined || c.error === null) return null
  if (typeof c.error === "string") return c.error || t.playground.failed
  return c.error.message || t.playground.failed
}

/** Reads an OpenAI-style SSE stream, calling onChunk for each `data:` JSON line.
 * Throws when the stream carries an error chunk so the turn shows it. */
export async function readSse(res: Response, onChunk: (c: Chunk) => void) {
  const reader = res.body?.getReader()
  if (!reader) return
  const decoder = new TextDecoder()
  let buffer = ""
  for (;;) {
    const { value, done } = await reader.read()
    if (done) break
    buffer += decoder.decode(value, { stream: true })
    let nl: number
    while ((nl = buffer.indexOf("\n")) >= 0) {
      const line = buffer.slice(0, nl).trim()
      buffer = buffer.slice(nl + 1)
      if (!line.startsWith("data:")) continue
      const data = line.slice(5).trim()
      if (!data || data === "[DONE]") continue
      let chunk: Chunk
      try {
        chunk = JSON.parse(data) as Chunk
      } catch {
        continue // ignore keep-alives and partial garbage
      }
      const message = chunkError(chunk)
      if (message !== null) {
        reader.cancel().catch(() => {})
        throw new Error(message)
      }
      onChunk(chunk)
    }
  }
}
