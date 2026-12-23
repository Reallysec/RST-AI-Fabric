// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { describe, expect, it } from "vitest"

import catalog from "../../../../internal/modelcatalog/catalog.json"

import type { CatalogModel } from "@/lib/api"

import { catalogFor, kvBytesPerToken, sizeModel } from "./model-sizing"

const MODEL_CATALOG = catalog.models as CatalogModel[]

const GB24 = 24576
const GB48 = 49152
const GB80 = 81920

function model(id: string): CatalogModel {
  const m = MODEL_CATALOG.find((x) => x.id === id)
  if (!m) throw new Error(`missing ${id}`)
  return m
}

describe("model catalog", () => {
  it("has unique ids and ascending TP sizes from 1/2/4/8", () => {
    expect(new Set(MODEL_CATALOG.map((m) => m.id)).size).toBe(MODEL_CATALOG.length)
    for (const m of MODEL_CATALOG) {
      expect(m.tp.every((tp) => [1, 2, 4, 8].includes(tp))).toBe(true)
      expect([...m.tp].sort((a, b) => a - b)).toEqual(m.tp)
    }
  })
})

describe("kvBytesPerToken", () => {
  it("replicates KV heads when TP exceeds them", () => {
    const m = model("zai-org/glm-4-9b-chat-hf") // 2 KV heads
    expect(kvBytesPerToken(m, 4)).toBe(kvBytesPerToken(m, 1) * 2)
    expect(kvBytesPerToken(m, 2)).toBe(kvBytesPerToken(m, 1))
  })
})

describe("other engines", () => {
  it("names the same sizing with each engine's own flags", () => {
    const qwen = model("Qwen/Qwen2.5-7B-Instruct")
    const args = (engine: "sglang" | "trtllm") => {
      const r = sizeModel([GB24], qwen, engine)
      return r.fits ? r.args : null
    }
    expect(args("sglang")).toEqual(["--tp-size", "1", "--context-length", "32768", "--tool-call-parser", "qwen"])
    expect(args("trtllm")).toEqual(["--tensor_parallel_size", "1", "--max_seq_len", "32768"])
  })

  it("leaves out vLLM's extra arguments and the models that need them", () => {
    const next = sizeModel(Array(4).fill(GB80), model("Qwen/Qwen3-Next-80B-A3B-Instruct"), "sglang")
    expect(next.fits && next.args).not.toContain("--speculative-config")
    expect(catalogFor(MODEL_CATALOG, "sglang").some((m) => m.kind !== "chat")).toBe(false)
    expect(catalogFor(MODEL_CATALOG, "custom")).toEqual([])
  })
})

describe("sizeModel", () => {
  it("fits a 7B model on one 24 GB GPU", () => {
    const r = sizeModel([GB24], model("Qwen/Qwen2.5-7B-Instruct"))
    expect(r).toEqual({
      fits: true,
      tp: 1,
      maxModelLen: 32768,
      args: ["--tensor-parallel-size", "1", "--max-model-len", "32768", "--gpu-memory-utilization", "0.9", "--enable-auto-tool-choice", "--tool-call-parser", "hermes"],
    })
  })

  it("needs TP=2 for a 14B BF16 model on 24 GB GPUs", () => {
    const r = sizeModel([GB24, GB24, GB24, GB24], model("Qwen/Qwen2.5-14B-Instruct"))
    expect(r).toMatchObject({ fits: true, tp: 2, maxModelLen: 32768 })
  })

  it("needs TP=4 for a 32B BF16 model on 24 GB GPUs", () => {
    const r = sizeModel([GB24, GB24, GB24, GB24], model("Qwen/Qwen3-32B"))
    expect(r).toMatchObject({ fits: true, tp: 4, maxModelLen: 32768 })
  })

  it("reports how many GPUs are needed when too few are selected", () => {
    expect(sizeModel([GB24, GB24], model("Qwen/Qwen3-32B"))).toEqual({ fits: false, needGpus: 4 })
  })

  it("does not fit when even 8 GPUs are not enough", () => {
    expect(sizeModel([GB24, GB24], model("Qwen/Qwen3-235B-A22B-Instruct-2507-FP8"))).toEqual({
      fits: false,
      needGpus: null,
    })
  })

  it("does not recommend less than 4096 tokens", () => {
    // 19.3 GB AWQ weights leave under 4096 tokens of KV cache on one 24 GB GPU.
    expect(sizeModel([GB24], model("Qwen/Qwen3-32B-AWQ"))).toEqual({ fits: false, needGpus: 2 })
  })

  it("clamps to the native context", () => {
    const r = sizeModel([GB80], model("Qwen/Qwen2.5-7B-Instruct"))
    expect(r).toMatchObject({ fits: true, tp: 1, maxModelLen: 32768 })
  })

  it("rounds the context down to a step", () => {
    // ~10k tokens of KV cache left on one 80 GB GPU → 8192.
    const r = sizeModel([GB80], model("deepseek-ai/DeepSeek-R1-Distill-Qwen-32B"))
    expect(r).toMatchObject({ fits: true, tp: 1, maxModelLen: 8192 })
    const moe = sizeModel([GB48], model("Qwen/Qwen3-30B-A3B-Instruct-2507-FP8"))
    expect(moe).toMatchObject({ fits: true, tp: 1, maxModelLen: 49152 })
  })

  it("sizes mixed GPUs by the smallest one", () => {
    const r = sizeModel([GB80, GB24], model("Qwen/Qwen3-32B-AWQ"))
    expect(r).toMatchObject({ fits: true, tp: 2, maxModelLen: 40960 })
  })

  it("respects the per-model TP limits", () => {
    // Qwen2.5-7B has 28 attention heads: no TP 8 even when 8 GPUs are selected.
    expect(sizeModel(Array(8).fill(4096), model("Qwen/Qwen2.5-7B-Instruct"))).toEqual({ fits: false, needGpus: null })
    // FP8 block size rules out TP 8: stays at TP 4 with less than the comfortable context.
    expect(sizeModel(Array(8).fill(GB24), model("Qwen/Qwen3-Next-80B-A3B-Instruct-FP8"))).toMatchObject({
      fits: true,
      tp: 4,
      maxModelLen: 24576,
    })
  })

  it("adds the MTP speculative config and pooling runner from the catalog", () => {
    const next = sizeModel(Array(4).fill(GB80), model("Qwen/Qwen3-Next-80B-A3B-Instruct"))
    expect(next.fits && next.args).toContain("--speculative-config")
    const embed = sizeModel([GB24], model("BAAI/bge-m3"))
    expect(embed).toMatchObject({ fits: true, tp: 1, maxModelLen: 8192 })
    expect(embed.fits && embed.args.slice(-2)).toEqual(["--runner", "pooling"])
  })

  it("does not fit with no GPUs selected", () => {
    expect(sizeModel([], model("Qwen/Qwen3-8B"))).toEqual({ fits: false, needGpus: null })
  })
})
