// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import type { CatalogModel, Engine } from "@/lib/api"

import { sglangToolArgs } from "./deployment-args"

/**
 * "Fits this node" sizing for deployments: a rough estimate of tensor-parallel size and --max-model-len for the selected GPUs.
 *
 * This is a guide, not a guarantee. The approximations:
 * - Usable memory per GPU = memory_total × GPU_MEMORY_UTILIZATION (0.9). Mixed GPU
 *   sizes count as the smallest selected GPU × count, since tensor parallelism splits
 *   evenly.
 * - Weights take the checkpoint's on-disk size + WEIGHT_OVERHEAD (10%) for
 *   activations, CUDA graphs and replicated layers.
 * - What is left goes to the KV cache. KV bytes per token (BF16/FP16 cache) =
 *   2 (K and V) × attention layers × KV heads × head dim × 2 bytes; KV heads are
 *   replicated when TP exceeds their count. Hybrid models (Qwen3-Next) only count
 *   their full-attention layers; their fixed per-request linear-attention state is
 *   not modelled.
 * - The cache should hold KV_HEADROOM (2) full-length sequences, so a request at
 *   --max-model-len never runs alone; the result is clamped to the native context
 *   and rounded down to a CONTEXT_STEPS value. Below MIN_CONTEXT it does not fit.
 * - Tensor parallel sizes per entry are limited to divisors of the attention heads
 *   and, for FP8 block-quantized (128) checkpoints, of the (MoE) intermediate size
 *   / 128, which is what vLLM checks at load time.
 */

export const GPU_MEMORY_UTILIZATION = 0.9
export const WEIGHT_OVERHEAD = 1.1
export const KV_HEADROOM = 2
export const MIN_CONTEXT = 4096
/** Context targeted before using more GPUs than strictly needed. */
export const COMFORT_CONTEXT = 32768
export const CONTEXT_STEPS = [
  4096, 8192, 12288, 16384, 24576, 32768, 40960, 49152, 65536, 98304, 131072, 196608, 262144,
]

export type Sizing =
  | { fits: true; tp: number; maxModelLen: number; args: string[] }
  /** needGpus: GPUs of the same size that would fit; null = more than 8. */
  | { fits: false; needGpus: number | null }

/** Flags for GPU count and context length; the memory flag exists only where it means the same as vLLM's. */
const SIZING_FLAGS: Record<Exclude<Engine, "custom">, { tp: string; context: string; memory?: string }> = {
  vllm: { tp: "--tensor-parallel-size", context: "--max-model-len", memory: "--gpu-memory-utilization" },
  sglang: { tp: "--tp-size", context: "--context-length" },
  trtllm: { tp: "--tensor_parallel_size", context: "--max_seq_len" },
}

/** Every flag a sizing can set, on any engine. */
export const ALL_SIZING_FLAGS = [
  ...Object.values(SIZING_FLAGS).flatMap((f) => [f.tp, f.context, ...(f.memory ? [f.memory] : [])]),
  "--enable-auto-tool-choice",
  "--tool-call-parser",
]

/** Catalog entries that `engine` serves without settings of its own (the extra args are vLLM's). */
export function catalogFor(models: CatalogModel[], engine: Engine): CatalogModel[] {
  if (engine === "vllm") return models
  return engine === "custom" ? [] : models.filter((m) => m.kind === "chat")
}

const MIB = 1024 * 1024

export function kvBytesPerToken(m: CatalogModel, tp: number) {
  if (m.kv_layers === 0) return 0
  return 2 * m.kv_layers * m.kv_heads * m.head_dim * 2 * Math.max(1, tp / m.kv_heads)
}

/** Largest context step ≤ tokens, clamped to the native context; 0 below MIN_CONTEXT. */
function snapContext(tokens: number, native: number) {
  const cap = Math.min(tokens, native)
  if (cap >= native) return native
  let best = 0
  for (const s of CONTEXT_STEPS) if (s <= cap) best = s
  return best
}

/** Max context for `tp` GPUs of `gpuMiB` each, or 0 if it does not fit. */
function contextAt(m: CatalogModel, gpuMiB: number, tp: number) {
  const usable = tp * gpuMiB * MIB * GPU_MEMORY_UTILIZATION
  const kvBudget = usable - m.weight_gb * 1e9 * WEIGHT_OVERHEAD
  if (kvBudget <= 0) return 0
  const perToken = kvBytesPerToken(m, tp)
  const tokens = perToken === 0 ? m.native_context : kvBudget / perToken / KV_HEADROOM
  const len = snapContext(tokens, m.native_context)
  return len >= MIN_CONTEXT ? len : 0
}

/**
 * Recommend settings for `m` on the selected GPUs (memory_total_mib each).
 * Uses the fewest GPUs that reach COMFORT_CONTEXT (or the native context if
 * shorter); otherwise the TP that gives the longest context.
 */
export function sizeModel(gpuMiB: number[], m: CatalogModel, engine: Exclude<Engine, "custom"> = "vllm"): Sizing {
  const count = gpuMiB.length
  const smallest = count ? Math.min(...gpuMiB) : 0
  const target = Math.min(m.native_context, COMFORT_CONTEXT)
  let best: { tp: number; len: number } | null = null
  for (const tp of m.tp) {
    if (tp > count) break
    const len = contextAt(m, smallest, tp)
    if (len === 0) continue
    if (!best || len > best.len) best = { tp, len }
    if (len >= target) break
  }
  if (!best) {
    const ref = smallest || 0
    const need = ref ? m.tp.find((tp) => contextAt(m, ref, tp) > 0) : undefined
    return { fits: false, needGpus: need ?? null }
  }
  const flags = SIZING_FLAGS[engine]
  const args = [
    flags.tp,
    String(best.tp),
    flags.context,
    String(best.len),
    ...(flags.memory ? [flags.memory, String(GPU_MEMORY_UTILIZATION)] : []),
    ...(engine === "vllm" ? (m.extra_args ?? []) : engine === "sglang" ? sglangToolArgs(m.extra_args) : []),
  ]
  return { fits: true, tp: best.tp, maxModelLen: best.len, args }
}
