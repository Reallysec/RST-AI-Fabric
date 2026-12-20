// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { describe, expect, it } from "vitest"

import type { ModelFileTask } from "@/lib/api"

import { busyModels, formatGB, visibleTasks } from "./model-files"

const task = (id: string, model: string, state: ModelFileTask["state"]): ModelFileTask => ({
  id,
  node_id: "n",
  action: "download",
  source: "huggingface",
  model,
  revision: "",
  image: "",
  hf_endpoint: "",
  state,
  bytes: 0,
  message: "",
  created_by: "",
  created_at: "",
  updated_at: "",
  finished_at: null,
})

describe("model files", () => {
  it("shows unfinished tasks and the latest failure per model", () => {
    // Newest first.
    const tasks = [
      task("t5", "Qwen/A", "downloading"),
      task("t4", "qwen/a", "failed"), // older than t5: hidden
      task("t3", "Qwen/B", "failed"),
      task("t2", "Qwen/C", "done"),
      task("t1", "Qwen/B", "failed"), // older failure: hidden
    ]
    expect(visibleTasks(tasks).map((x) => x.id)).toEqual(["t5", "t3"])
    expect([...busyModels(tasks)]).toEqual(["huggingface:qwen/a"])
  })

  it("formats sizes in GB", () => {
    expect(formatGB(1_234_567_890)).toBe("1.23 GB")
    expect(formatGB(15_200_000_000)).toBe("15.2 GB")
    expect(formatGB(141_000_000_000)).toBe("141 GB")
  })
})
