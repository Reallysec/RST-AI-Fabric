// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { describe, expect, it } from "vitest"

import { emptyAnswer, messagesFor, tokenRate } from "./compare"

const turns = [
  { id: 1, prompt: "one" },
  { id: 2, prompt: "two" },
  { id: 3, prompt: "three" },
]

describe("messagesFor", () => {
  it("leaves out turns the pane did not answer, question included", () => {
    const answers = { 1: { ...emptyAnswer("a"), content: "1" }, 2: { ...emptyAnswer("a"), error: "failed" } }
    expect(messagesFor(turns, answers, " be brief ", 3)).toEqual([
      { role: "system", content: "be brief" },
      { role: "user", content: "one" },
      { role: "assistant", content: "1" },
      { role: "user", content: "three" },
    ])
  })

  it("stops at the turn being answered again", () => {
    const answers = { 1: { ...emptyAnswer("a"), content: "1" }, 2: { ...emptyAnswer("a"), content: "2" } }
    expect(messagesFor(turns, answers, "", 2).map((message) => message.content)).toEqual(["one", "1", "two"])
  })
})

describe("tokenRate", () => {
  it("counts from the first token", () => {
    expect(tokenRate({ ...emptyAnswer("a"), completion_tokens: 101, latency_ms: 2500, ttft_ms: 500 })).toBe(50)
  })

  it("is unknown without usage", () => {
    expect(tokenRate({ ...emptyAnswer("a"), latency_ms: 2500, ttft_ms: 500 })).toBeNull()
  })
})
