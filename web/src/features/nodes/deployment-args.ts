// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

/**
 * Split the args textarea like a POSIX shell (without expansion), so a JSON
 * value such as --override-generation-config '{"temperature": 0.7}' stays one
 * argument: whitespace separates, '...' is literal, "..." honours \" and \\,
 * and a backslash outside quotes escapes the next character. An unterminated
 * quote runs to the end of the text. Inverse of quoteArg.
 */
export function parseArgs(text: string) {
  const args: string[] = []
  let cur = ""
  let inArg = false
  for (let i = 0; i < text.length; i++) {
    const c = text[i]
    if (c === "'") {
      inArg = true
      const end = text.indexOf("'", i + 1)
      const stop = end < 0 ? text.length : end
      cur += text.slice(i + 1, stop)
      i = stop
    } else if (c === '"') {
      inArg = true
      for (i++; i < text.length && text[i] !== '"'; i++) {
        if (text[i] === "\\" && (text[i + 1] === '"' || text[i + 1] === "\\")) i++
        cur += text[i]
      }
    } else if (c === "\\" && i + 1 < text.length) {
      inArg = true
      cur += text[++i]
    } else if (/\s/.test(c)) {
      if (inArg) args.push(cur)
      cur = ""
      inArg = false
    } else {
      inArg = true
      cur += c
    }
  }
  if (inArg) args.push(cur)
  return args
}

/** Quote an argument for the args textarea so parseArgs reads it back unchanged. */
function quoteArg(a: string) {
  if (/^[\w+=:,./@%^-]+$/.test(a)) return a
  return `'${a.replaceAll("'", `'\\''`)}'`
}

/** Show args as one flag per line, keeping each value next to its flag. */
export function argsToText(args: string[]) {
  const lines: string[] = []
  for (const a of args) {
    if (a.startsWith("-") || lines.length === 0) lines.push(quoteArg(a))
    else lines[lines.length - 1] += ` ${quoteArg(a)}`
  }
  return lines.join("\n")
}

/**
 * The flags that let an engine keep KV cache that does not fit on the GPU in
 * host memory: the size flag (GiB) and the switches it needs.
 */
const KV_OFFLOAD: Partial<Record<string, { size: string; switches: string[] }>> = {
  vllm: { size: "--kv-offloading-size", switches: [] },
  sglang: { size: "--hicache-size", switches: ["--enable-hierarchical-cache", "--enable-hicache"] },
}

export const kvOffloadSupported = (engine: string) => engine in KV_OFFLOAD

/** Host memory in GiB the args give the KV cache, 0 when off. */
export function kvOffloadGiB(engine: string, text: string) {
  const flag = KV_OFFLOAD[engine]?.size
  if (!flag) return 0
  const args = parseArgs(text)
  for (let i = 0; i < args.length; i++) {
    const [name, inline] = args[i].split("=", 2)
    if (name !== flag) continue
    const n = Number(inline ?? args[i + 1])
    return Number.isFinite(n) && n > 0 ? n : 0
  }
  return 0
}

/** Set the host memory for the KV cache in the args (0 removes the flags), keeping every other arg. */
export function withKvOffload(engine: string, text: string, gib: number) {
  const spec = KV_OFFLOAD[engine]
  if (!spec) return text
  const args = parseArgs(text)
  const kept: string[] = []
  for (let i = 0; i < args.length; i++) {
    const name = args[i].split("=", 1)[0]
    if (spec.switches.includes(name)) continue
    if (name === spec.size) {
      if (!args[i].includes("=") && i + 1 < args.length && !args[i + 1].startsWith("-")) i++
      continue
    }
    kept.push(args[i])
  }
  if (gib > 0) kept.push(...spec.switches.slice(0, 1), spec.size, String(gib))
  return argsToText(kept)
}

/** The value of flag in args (--flag value or --flag=value), undefined when absent. */
function flagValue(args: string[], flag: string) {
  for (let i = 0; i < args.length; i++) {
    const eq = args[i].indexOf("=")
    const name = eq < 0 ? args[i] : args[i].slice(0, eq)
    if (name !== flag) continue
    if (eq >= 0) return args[i].slice(eq + 1)
    return i + 1 < args.length && !args[i + 1].startsWith("-") ? args[i + 1] : ""
  }
  return undefined
}

/** args without flags (and their values). */
function dropFlags(args: string[], flags: string[]) {
  const kept: string[] = []
  for (let i = 0; i < args.length; i++) {
    const eq = args[i].indexOf("=")
    const name = eq < 0 ? args[i] : args[i].slice(0, eq)
    if (!flags.includes(name)) {
      kept.push(args[i])
      continue
    }
    if (eq < 0 && i + 1 < args.length && !args[i + 1].startsWith("-")) i++
  }
  return kept
}

/**
 * Tool calling. Without a parser for the model's format vLLM answers a request
 * that has tools with 400, so catalog models bring theirs in the args.
 */
const TOOL_PARSER = "--tool-call-parser"
const VLLM_AUTO_TOOLS = "--enable-auto-tool-choice"

/** The same formats under each engine's own names: vLLM 0.32–0.35, SGLang 0.5.20–1.0. */
const SGLANG_TOOL_PARSER: Record<string, string> = {
  hermes: "qwen",
  qwen3_xml: "qwen3_coder",
  openai: "gpt-oss",
  glm45: "glm",
  minimax_m2: "minimax-m2",
  glm47: "glm47",
  deepseek_v31: "deepseekv31",
  deepseek_v32: "deepseekv32",
  kimi_k2: "kimi_k2",
  llama3_json: "llama3",
  mistral: "mistral",
}

export const TOOL_PARSERS: Partial<Record<string, string[]>> = {
  vllm: ["hermes", "qwen3_xml", "openai", "glm45", "glm47", "deepseek_v31", "deepseek_v32", "kimi_k2", "minimax_m2", "llama3_json", "mistral"],
  sglang: ["qwen", "qwen3_coder", "gpt-oss", "glm", "glm47", "deepseekv31", "deepseekv32", "kimi_k2", "minimax-m2", "llama3", "mistral"],
}

/** The parser the args turn on, "" when requests with tools will not work. */
export function toolParser(engine: string, text: string) {
  if (!(engine in TOOL_PARSERS)) return ""
  const args = parseArgs(text)
  if (engine === "vllm" && !args.includes(VLLM_AUTO_TOOLS)) return ""
  return flagValue(args, TOOL_PARSER) ?? ""
}

/** Set the tool-call parser in the args ("" turns tool calling off), keeping every other arg. */
export function withToolParser(engine: string, text: string, parser: string) {
  if (!(engine in TOOL_PARSERS)) return text
  const kept = dropFlags(parseArgs(text), [TOOL_PARSER, VLLM_AUTO_TOOLS])
  if (parser) kept.push(...(engine === "vllm" ? [VLLM_AUTO_TOOLS] : []), TOOL_PARSER, parser)
  return argsToText(kept)
}

/** SGLang's args for a catalog model's vLLM tool-call parser. */
export function sglangToolArgs(vllmArgs: string[] = []) {
  const parser = SGLANG_TOOL_PARSER[flagValue(vllmArgs, TOOL_PARSER) ?? ""]
  return parser ? [TOOL_PARSER, parser] : []
}

/** An embedding or rerank model: it has no tools to call. */
export const isPooling = (text: string) => flagValue(parseArgs(text), "--runner") === "pooling"

/** Speculative decoding: off, n-gram lookup, an EAGLE3 draft model, the model's own MTP layers, or flags set by hand. */
export type SpecMode = "off" | "ngram" | "eagle3" | "mtp" | "other"

const SGLANG_SPEC = [
  "--speculative-algorithm",
  "--speculative-draft-model-path",
  "--speculative-num-steps",
  "--speculative-eagle-topk",
  "--speculative-num-draft-tokens",
]

export const speculativeSupported = (engine: string) => engine === "vllm" || engine === "sglang"

/** The speculative decoding the args turn on, and the EAGLE3 draft model. */
export function speculative(engine: string, text: string): { mode: SpecMode; draft: string } {
  const args = parseArgs(text)
  if (engine === "vllm") {
    const v = flagValue(args, "--speculative-config")
    if (v === undefined) return { mode: "off", draft: "" }
    try {
      const c = JSON.parse(v) as { method?: string; model?: string }
      const method = (c.method ?? "").toLowerCase()
      if (method === "ngram") return { mode: "ngram", draft: "" }
      if (method === "eagle3") return { mode: "eagle3", draft: c.model ?? "" }
      if (method.includes("mtp")) return { mode: "mtp", draft: "" } // also model-specific methods such as qwen3_next_mtp
    } catch {
      // not JSON: set by hand
    }
    return { mode: "other", draft: "" }
  }
  if (engine === "sglang") {
    const algo = flagValue(args, "--speculative-algorithm")?.toUpperCase()
    const draft = flagValue(args, "--speculative-draft-model-path") ?? ""
    if (algo === undefined) return { mode: "off", draft: "" }
    if (algo === "NGRAM") return { mode: "ngram", draft: "" }
    if (algo === "EAGLE3") return { mode: "eagle3", draft }
    if ((algo === "EAGLE" || algo === "NEXTN") && !draft) return { mode: "mtp", draft: "" }
    return { mode: "other", draft }
  }
  return { mode: "off", draft: "" }
}

/** Set speculative decoding in the args, keeping every other arg; "other" leaves them as they are. */
export function withSpeculative(engine: string, text: string, mode: SpecMode, draft = "") {
  if (mode === "other" || !speculativeSupported(engine)) return text
  const cur = speculative(engine, text)
  // Re-selecting the mode in use keeps hand-tuned values (e.g. the catalog's MTP method).
  if (cur.mode === mode && (mode !== "eagle3" || cur.draft === draft)) return text
  const args = parseArgs(text)
  const d = draft
  // A new draft model for EAGLE3 already in use: change only the model, keeping tuned values.
  if (cur.mode === "eagle3" && mode === "eagle3") {
    if (engine === "vllm") {
      const i = args.findIndex((a) => a.split("=", 1)[0] === "--speculative-config")
      const inline = args[i].includes("=")
      const config = JSON.parse(inline ? args[i].slice(args[i].indexOf("=") + 1) : args[i + 1]) as Record<string, unknown>
      const value = JSON.stringify({ ...config, model: d })
      if (inline) args[i] = `--speculative-config=${value}`
      else args[i + 1] = value
      return argsToText(args)
    }
    const kept = dropFlags(args, ["--speculative-draft-model-path"])
    const at = kept.findIndex((a) => a.split("=", 1)[0] === "--speculative-algorithm")
    kept.splice(at + (kept[at].includes("=") ? 1 : 2), 0, "--speculative-draft-model-path", d)
    return argsToText(kept)
  }
  if (engine === "vllm") {
    const kept = dropFlags(args, ["--speculative-config"])
    const config = {
      off: null,
      ngram: { method: "ngram", num_speculative_tokens: 4, prompt_lookup_min: 2, prompt_lookup_max: 5 },
      eagle3: { method: "eagle3", model: d, num_speculative_tokens: 3 },
      mtp: { method: "mtp", num_speculative_tokens: 1 },
    }[mode]
    if (config) kept.push("--speculative-config", JSON.stringify(config))
    return argsToText(kept)
  }
  const kept = dropFlags(args, SGLANG_SPEC)
  if (mode === "ngram") kept.push("--speculative-algorithm", "NGRAM")
  if (mode === "eagle3") kept.push("--speculative-algorithm", "EAGLE3", "--speculative-draft-model-path", d)
  if (mode === "mtp") kept.push("--speculative-algorithm", "EAGLE")
  return argsToText(kept)
}

/**
 * How vLLM splits prefills into batches: small chunks keep the time between
 * tokens low, large ones raise throughput and shorten time to first token
 * (vLLM optimization guide: 2048 for latency, above 8192 for throughput).
 */
export type PerfPreset = "default" | "latency" | "throughput" | "custom"
const BATCHED_TOKENS = { latency: "2048", throughput: "16384" }

export const perfPresetSupported = (engine: string) => engine === "vllm"

export function perfPreset(engine: string, text: string): PerfPreset {
  if (!perfPresetSupported(engine)) return "default"
  const v = flagValue(parseArgs(text), "--max-num-batched-tokens")
  if (v === undefined) return "default"
  if (v === BATCHED_TOKENS.latency) return "latency"
  if (v === BATCHED_TOKENS.throughput) return "throughput"
  return "custom"
}

/** Set the preset in the args, keeping every other arg; "custom" leaves them as they are. */
export function withPerfPreset(engine: string, text: string, preset: PerfPreset) {
  if (preset === "custom" || !perfPresetSupported(engine)) return text
  const kept = dropFlags(parseArgs(text), ["--max-num-batched-tokens"])
  if (preset !== "default") kept.push("--max-num-batched-tokens", BATCHED_TOKENS[preset])
  return argsToText(kept)
}

export type ModelSource = "huggingface" | "modelscope"

/** The variable that makes an engine download from ModelScope instead of HuggingFace. */
const MODELSCOPE_ENV: Partial<Record<string, string>> = { vllm: "VLLM_USE_MODELSCOPE", sglang: "SGLANG_USE_MODELSCOPE" }
// Keeps ModelScope downloads in the cache directory the agent mounts.
const MODELSCOPE_CACHE = "MODELSCOPE_CACHE=/root/.cache/huggingface/modelscope"

export const modelSourceSupported = (engine: string) => engine in MODELSCOPE_ENV

/** Where the env textarea makes the engine download the model from. */
export function modelSource(engine: string, envText: string): ModelSource {
  const key = MODELSCOPE_ENV[engine]
  if (!key) return "huggingface"
  const on = envText.split("\n").some((l) => {
    const [k, v = ""] = l.split("=", 2)
    return k.trim() === key && ["1", "true", "yes", "on"].includes(v.trim().toLowerCase())
  })
  return on ? "modelscope" : "huggingface"
}

/** Set the model source in the env textarea, keeping every other line. */
export function withModelSource(engine: string, envText: string, source: ModelSource) {
  const keys = new Set([...Object.values(MODELSCOPE_ENV), "MODELSCOPE_CACHE"])
  const kept = envText.split("\n").filter((l) => l.trim() !== "" && !keys.has(l.split("=", 1)[0].trim()))
  const key = MODELSCOPE_ENV[engine]
  if (source === "modelscope" && key) kept.push(`${key}=true`, MODELSCOPE_CACHE)
  return kept.join("\n")
}

/** "zone=a, rack=3" → { zone: "a", rack: "3" }; invalid is the first entry without "=". */
export function parseLabels(text: string): { labels: Record<string, string>; invalid: string | null } {
  const labels: Record<string, string> = {}
  for (const part of text.split(/[,\n]/)) {
    const entry = part.trim()
    if (!entry) continue
    const eq = entry.indexOf("=")
    if (eq <= 0 || eq === entry.length - 1) return { labels, invalid: entry }
    labels[entry.slice(0, eq).trim()] = entry.slice(eq + 1).trim()
  }
  return { labels, invalid: null }
}

export const labelsToText = (labels: Record<string, string> | undefined) =>
  Object.entries(labels ?? {})
    .map(([k, v]) => `${k}=${v}`)
    .join(", ")

/** The GPUs of a deployment: "0,1" or "all" on a server, "2 × A100" on a cluster. */
export function gpuText(d: { gpus: string; gpu_count?: number; gpu_type?: string }) {
  if (!d.gpu_count) return d.gpus || "all"
  return d.gpu_type ? `${d.gpu_count} × ${d.gpu_type}` : String(d.gpu_count)
}
