// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { describe, expect, it } from "vitest"

import {
  cosine,
  defaultTaskModel,
  lines,
  readEmbeddings,
  readImages,
  readRerank,
  readTranscript,
  similarityMatrix,
  speechBody,
} from "./tasks"

describe("cosine", () => {
  it("is 1 for the same direction and 0 for orthogonal vectors", () => {
    expect(cosine([1, 2, 3], [2, 4, 6])).toBeCloseTo(1)
    expect(cosine([1, 0], [0, 1])).toBe(0)
    expect(cosine([1, 0], [-1, 0])).toBeCloseTo(-1)
  })

  it("is unknown for zero or mismatched vectors", () => {
    expect(cosine([0, 0], [1, 1])).toBeNull()
    expect(cosine([1, 2], [1, 2, 3])).toBeNull()
    expect(cosine([], [])).toBeNull()
  })

  it("builds a symmetric matrix", () => {
    const m = similarityMatrix([
      [1, 0],
      [1, 1],
    ])
    expect(m[0][0]).toBeCloseTo(1)
    expect(m[0][1]).toBeCloseTo(Math.SQRT1_2)
    expect(m[1][0]).toBe(m[0][1])
  })
})

describe("readers", () => {
  it("orders embeddings by index", () => {
    const got = readEmbeddings({
      data: [
        { index: 1, embedding: [3, 4] },
        { index: 0, embedding: [1, 2] },
      ],
      usage: { prompt_tokens: 7 },
    })
    expect(got).toEqual({ vectors: [[1, 2], [3, 4]], tokens: 7 })
  })

  it("ranks rerank results best first and falls back to the sent documents", () => {
    const got = readRerank(
      { results: [{ index: 0, relevance_score: 0.1 }, { index: 1, relevance_score: 0.9, document: { text: "b!" } }] },
      ["a", "b"]
    )
    expect(got).toEqual([
      { index: 1, score: 0.9, text: "b!" },
      { index: 0, score: 0.1, text: "a" },
    ])
  })

  it("shows URLs and base64 images", () => {
    expect(readImages({ data: [{ url: "http://x/1.png" }, { b64_json: "AAA" }, {}] })).toEqual([
      "http://x/1.png",
      "data:image/png;base64,AAA",
    ])
  })

  it("reads JSON or plain transcripts", () => {
    expect(readTranscript('{"text":"你好"}')).toBe("你好")
    expect(readTranscript("plain")).toBe("plain")
  })
})

describe("requests", () => {
  it("splits lines and drops blanks", () => {
    expect(lines(" a \r\n\n b\n")).toEqual(["a", "b"])
  })

  it("leaves out a blank voice", () => {
    expect(speechBody("tts", "hi", " ", "mp3")).toEqual({ model: "tts", input: "hi", response_format: "mp3" })
    expect(speechBody("tts", "hi", "alloy", "wav").voice).toBe("alloy")
  })

  it("guesses a model per mode", () => {
    const names = ["qwen3", "bge-reranker-v2-m3", "bge-m3", "whisper-large-v3", "cosyvoice2", "flux.1-dev"]
    expect(defaultTaskModel("embeddings", names)).toBe("bge-m3")
    expect(defaultTaskModel("rerank", names)).toBe("bge-reranker-v2-m3")
    expect(defaultTaskModel("transcription", names)).toBe("whisper-large-v3")
    expect(defaultTaskModel("speech", names)).toBe("cosyvoice2")
    expect(defaultTaskModel("image", names)).toBe("flux.1-dev")
    expect(defaultTaskModel("image", ["qwen3"])).toBe("qwen3")
  })
})
