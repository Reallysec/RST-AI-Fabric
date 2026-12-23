// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { describe, expect, it } from "vitest"

import {
  kvOffloadGiB,
  labelsToText,
  modelSource,
  parseLabels,
  perfPreset,
  sglangToolArgs,
  speculative,
  toolParser,
  withKvOffload,
  withModelSource,
  withPerfPreset,
  withSpeculative,
  withToolParser,
} from "./deployment-args"

describe("KV cache in host memory", () => {
  it("adds, changes and removes the vLLM flag, keeping other args", () => {
    const on = withKvOffload("vllm", "--max-model-len 8192", 64)
    expect(on).toBe("--max-model-len 8192\n--kv-offloading-size 64")
    expect(kvOffloadGiB("vllm", on)).toBe(64)
    expect(withKvOffload("vllm", on, 32)).toBe("--max-model-len 8192\n--kv-offloading-size 32")
    expect(withKvOffload("vllm", on, 0)).toBe("--max-model-len 8192")
  })

  it("reads the inline form and replaces it", () => {
    expect(kvOffloadGiB("vllm", "--kv-offloading-size=16 --enforce-eager")).toBe(16)
    expect(withKvOffload("vllm", "--kv-offloading-size=16 --enforce-eager", 8)).toBe("--enforce-eager\n--kv-offloading-size 8")
  })

  it("turns SGLang's hierarchical cache on with its size", () => {
    const on = withKvOffload("sglang", "--context-length 8192", 48)
    expect(on).toBe("--context-length 8192\n--enable-hierarchical-cache\n--hicache-size 48")
    expect(kvOffloadGiB("sglang", on)).toBe(48)
    expect(withKvOffload("sglang", "--enable-hicache --hicache-size 4", 0)).toBe("")
  })

  it("leaves other engines alone", () => {
    expect(withKvOffload("trtllm", "--max_seq_len 8192", 64)).toBe("--max_seq_len 8192")
    expect(kvOffloadGiB("vllm", "--max-model-len 8192")).toBe(0)
  })
})

describe("model source", () => {
  it("switches vLLM to ModelScope and back, keeping other variables", () => {
    const ms = withModelSource("vllm", "HF_TOKEN=x", "modelscope")
    expect(ms).toBe("HF_TOKEN=x\nVLLM_USE_MODELSCOPE=true\nMODELSCOPE_CACHE=/root/.cache/huggingface/modelscope")
    expect(modelSource("vllm", ms)).toBe("modelscope")
    expect(withModelSource("vllm", ms, "huggingface")).toBe("HF_TOKEN=x")
  })

  it("uses the engine's own variable", () => {
    expect(withModelSource("sglang", "", "modelscope")).toContain("SGLANG_USE_MODELSCOPE=true")
    expect(modelSource("sglang", "VLLM_USE_MODELSCOPE=true")).toBe("huggingface")
    expect(modelSource("vllm", "VLLM_USE_MODELSCOPE=False")).toBe("huggingface")
    expect(withModelSource("trtllm", "A=1", "modelscope")).toBe("A=1")
  })
})

describe("labels", () => {
  it("parses and prints key=value lists", () => {
    expect(parseLabels("zone=a, rack = 3\n")).toEqual({ labels: { zone: "a", rack: "3" }, invalid: null })
    expect(parseLabels("zone=a, gpu").invalid).toBe("gpu")
    expect(parseLabels("=a").invalid).toBe("=a")
    expect(labelsToText({ zone: "a", rack: "3" })).toBe("zone=a, rack=3")
  })
})

describe("speculative decoding", () => {
  it("writes vLLM's --speculative-config and reads it back", () => {
    const ngram = withSpeculative("vllm", "--max-model-len 8192", "ngram")
    expect(speculative("vllm", ngram)).toEqual({ mode: "ngram", draft: "" })
    expect(ngram).toContain("--max-model-len 8192")
    const eagle = withSpeculative("vllm", ngram, "eagle3", "org/draft")
    expect(speculative("vllm", eagle)).toEqual({ mode: "eagle3", draft: "org/draft" })
    expect(eagle.match(/--speculative-config/g)).toHaveLength(1)
    expect(speculative("vllm", withSpeculative("vllm", eagle, "mtp")).mode).toBe("mtp")
    expect(withSpeculative("vllm", eagle, "off")).toBe("--max-model-len 8192")
  })

  it("keeps the catalog's model-specific MTP method when MTP is chosen again", () => {
    const catalog = `--speculative-config '{"method": "qwen3_next_mtp", "num_speculative_tokens": 2}'`
    expect(speculative("vllm", catalog).mode).toBe("mtp")
    expect(withSpeculative("vllm", catalog, "mtp")).toBe(catalog)
    expect(speculative("vllm", "--speculative-config not-json").mode).toBe("other")
  })

  it("changes only the draft model of EAGLE3 in use, keeping tuned values", () => {
    const tuned = `--speculative-config '{"method":"eagle3","model":"a","num_speculative_tokens":5}'`
    const next = withSpeculative("vllm", tuned, "eagle3", "org/b c")
    expect(speculative("vllm", next)).toEqual({ mode: "eagle3", draft: "org/b c" })
    expect(next).toContain('"num_speculative_tokens":5')
    const sg = "--speculative-algorithm EAGLE3\n--speculative-draft-model-path a\n--speculative-num-steps 5"
    expect(withSpeculative("sglang", sg, "eagle3", "b")).toBe("--speculative-algorithm EAGLE3 --speculative-draft-model-path b\n--speculative-num-steps 5".replace(" --", "\n--"))
  })

  it("uses SGLang's algorithm flags", () => {
    const eagle = withSpeculative("sglang", "--context-length 8192\n--speculative-num-steps 5", "eagle3", "org/draft")
    expect(eagle).toBe("--context-length 8192\n--speculative-algorithm EAGLE3\n--speculative-draft-model-path org/draft")
    expect(speculative("sglang", eagle)).toEqual({ mode: "eagle3", draft: "org/draft" })
    expect(speculative("sglang", withSpeculative("sglang", eagle, "mtp"))).toEqual({ mode: "mtp", draft: "" })
    expect(speculative("sglang", "--speculative-algorithm EAGLE --speculative-draft-model-path x").mode).toBe("other")
    expect(withSpeculative("sglang", eagle, "off")).toBe("--context-length 8192")
    expect(withSpeculative("trtllm", "--max_seq_len 8192", "ngram")).toBe("--max_seq_len 8192")
  })
})

describe("tool calling", () => {
  it("needs both of vLLM's flags", () => {
    const on = withToolParser("vllm", "--max-model-len 8192", "hermes")
    expect(on).toBe("--max-model-len 8192\n--enable-auto-tool-choice\n--tool-call-parser hermes")
    expect(toolParser("vllm", on)).toBe("hermes")
    expect(toolParser("vllm", "--tool-call-parser hermes")).toBe("")
    expect(withToolParser("vllm", on, "")).toBe("--max-model-len 8192")
    expect(withToolParser("vllm", "--tool-call-parser=x --enforce-eager", "openai")).toBe(
      "--enforce-eager\n--enable-auto-tool-choice\n--tool-call-parser openai"
    )
  })

  it("uses SGLang's names and leaves other engines alone", () => {
    expect(sglangToolArgs(["--enable-auto-tool-choice", "--tool-call-parser", "qwen3_xml"])).toEqual(["--tool-call-parser", "qwen3_coder"])
    expect(sglangToolArgs(["--runner", "pooling"])).toEqual([])
    expect(sglangToolArgs(["--tool-call-parser", "llama3_json"])).toEqual(["--tool-call-parser", "llama3"])
    expect(toolParser("sglang", withToolParser("sglang", "", "qwen"))).toBe("qwen")
    expect(withToolParser("trtllm", "--max_seq_len 8192", "hermes")).toBe("--max_seq_len 8192")
  })
})

describe("performance preset", () => {
  it("sets vLLM's batched tokens", () => {
    const low = withPerfPreset("vllm", "--max-model-len 8192", "latency")
    expect(low).toBe("--max-model-len 8192\n--max-num-batched-tokens 2048")
    expect(perfPreset("vllm", low)).toBe("latency")
    expect(perfPreset("vllm", withPerfPreset("vllm", low, "throughput"))).toBe("throughput")
    expect(withPerfPreset("vllm", low, "default")).toBe("--max-model-len 8192")
    expect(perfPreset("vllm", "--max-num-batched-tokens=4096")).toBe("custom")
    expect(withPerfPreset("vllm", "--max-num-batched-tokens=4096", "custom")).toBe("--max-num-batched-tokens=4096")
  })
})
