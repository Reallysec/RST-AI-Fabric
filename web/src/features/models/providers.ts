// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import type { UpstreamProvider } from "@/lib/api"
import { t } from "@/lib/strings"

/**
 * Upstream presets shown in the model form. DeepSeek, Qwen and GLM are not
 * separate providers: they store `openai` and prefill the vendor's official
 * OpenAI-compatible base URL.
 */
export type UpstreamPreset =
  | UpstreamProvider
  | "deepseek"
  | "qwen"
  | "glm"

type PresetDef = {
  provider: UpstreamProvider
  /** Prefilled when the URL is empty or still another preset's default. */
  url: string
  placeholder: string
  /** Hosts that identify this preset on an existing `openai` upstream. */
  host?: string
}

export const PRESETS: Record<UpstreamPreset, PresetDef> = {
  openai: { provider: "openai", url: "", placeholder: "http://10.0.0.5:8000/v1" },
  azure: {
    provider: "azure",
    url: "",
    placeholder: "https://{resource}.openai.azure.com/openai/deployments/{deployment}",
  },
  anthropic: {
    provider: "anthropic",
    url: "https://api.anthropic.com/v1",
    placeholder: "https://api.anthropic.com/v1",
  },
  gemini: {
    provider: "gemini",
    url: "https://generativelanguage.googleapis.com/v1beta",
    placeholder: "https://generativelanguage.googleapis.com/v1beta",
  },
  bedrock: {
    provider: "bedrock",
    url: "",
    placeholder: "https://bedrock-runtime.{region}.amazonaws.com",
  },
  deepseek: {
    provider: "openai",
    url: "https://api.deepseek.com/v1",
    placeholder: "https://api.deepseek.com/v1",
    host: "api.deepseek.com",
  },
  qwen: {
    provider: "openai",
    url: "https://dashscope.aliyuncs.com/compatible-mode/v1",
    placeholder: "https://dashscope.aliyuncs.com/compatible-mode/v1",
    host: "dashscope.aliyuncs.com",
  },
  glm: {
    provider: "openai",
    url: "https://open.bigmodel.cn/api/paas/v4",
    placeholder: "https://open.bigmodel.cn/api/paas/v4",
    host: "open.bigmodel.cn",
  },
}

export const PRESET_ORDER: UpstreamPreset[] = [
  "openai",
  "azure",
  "anthropic",
  "gemini",
  "bedrock",
  "deepseek",
  "qwen",
  "glm",
]

function hostOf(url: string) {
  try {
    return new URL(url).host
  } catch {
    return ""
  }
}

/** The preset that best describes a stored upstream. */
export function presetOf(provider: UpstreamProvider | undefined, url: string): UpstreamPreset {
  const p = provider ?? "openai"
  if (p !== "openai") return p
  const host = hostOf(url)
  for (const key of PRESET_ORDER) {
    const def = PRESETS[key]
    if (def.host && (host === def.host || host.endsWith(`.${def.host}`))) return key
  }
  return "openai"
}

/** URL after switching presets: keep what the admin typed, replace a preset default. */
export function urlForPreset(current: string, next: UpstreamPreset) {
  const trimmed = current.trim()
  const isDefault = trimmed === "" || PRESET_ORDER.some((k) => PRESETS[k].url === trimmed)
  return isDefault ? PRESETS[next].url : current
}

/** Display label for an upstream's provider (detail page, lists). */
export function providerLabel(provider: UpstreamProvider | undefined, url: string) {
  return t.models.form.providers[presetOf(provider, url)]
}
