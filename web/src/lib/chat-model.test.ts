// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { describe, expect, it } from "vitest"

import { isChatModel } from "./chat-model"

describe("isChatModel", () => {
  it("rules out embedding, rerank, speech and image models by name", () => {
    for (const name of ["bge-m3", "BAAI/bge-reranker-v2-m3", "text-embedding-3-small", "Qwen3-Embedding-8B", "e5-large", "whisper-1", "cosyvoice2", "flux.1-dev"]) {
      expect(isChatModel(name), name).toBe(false)
    }
  })

  it("keeps chat models", () => {
    for (const name of ["qwen3-32b", "deepseek-v3", "glm-4.6v", "gpt-oss-120b", "kimi-k2", "google/gemma-3-27b-it", "Qwen2.5-VL-7B"]) {
      expect(isChatModel(name), name).toBe(true)
    }
  })
})
