// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { describe, expect, it } from "vitest"

import type { DeploymentConfig } from "@/lib/api"

import { configChanges } from "./deployment-diff"

const base: DeploymentConfig = {
  engine: "vllm",
  image: "vllm/vllm-openai:v1",
  model: "Qwen/Qwen3-8B",
  served_model_name: "qwen",
  port: 8000,
  gpus: "all",
  args: ["--max-model-len", "8192", "--enable-prefix-caching"],
  env: { TZ: "UTC" },
  health_path: "",
}

describe("configChanges", () => {
  it("finds nothing in equal configurations", () => {
    expect(configChanges(base, { ...base, env: { TZ: "UTC" } })).toEqual([])
  })

  it("compares arguments by flag and variables by name and value", () => {
    const after = {
      ...base,
      port: 8001,
      args: ["--max-model-len", "16384", "--enable-prefix-caching"],
      env: { TZ: "UTC", HF_TOKEN: "******" },
    }
    expect(configChanges(base, after)).toEqual([
      { field: "port", removed: ["8000"], added: ["8001"] },
      { field: "args", removed: ["--max-model-len 8192"], added: ["--max-model-len 16384"] },
      { field: "env", removed: [], added: ["HF_TOKEN=******"] },
    ])
  })

  it("shows reordered arguments", () => {
    const after = { ...base, args: ["--enable-prefix-caching", "--max-model-len", "8192"] }
    expect(configChanges(base, after).map((c) => c.field)).toEqual(["args"])
  })

  it("lists what a new deployment sets", () => {
    expect(configChanges(null, base).map((c) => c.field)).toEqual(["engine", "image", "model", "served", "port", "gpus", "args", "env"])
  })
})
