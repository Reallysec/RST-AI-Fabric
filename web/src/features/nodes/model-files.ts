// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import type { ModelFileTask, ModelFileTaskState } from "@/lib/api"

export const taskFinished = (s: ModelFileTaskState) => s === "done" || s === "failed" || s === "canceled"

export const modelKey = (source: string, model: string) => `${source}:${model.toLowerCase()}`

export function formatGB(bytes: number) {
  const gb = bytes / 1e9
  return `${gb >= 100 ? Math.round(gb) : gb >= 10 ? gb.toFixed(1) : gb.toFixed(2)} GB`
}

/**
 * Tasks worth showing (tasks come newest first): unfinished ones, and a
 * failure (with its error) until a newer task for the same model.
 */
export function visibleTasks(tasks: ModelFileTask[]) {
  return tasks.filter(
    (x, i) =>
      !taskFinished(x.state) ||
      (x.state === "failed" && !tasks.slice(0, i).some((y) => modelKey(y.source, y.model) === modelKey(x.source, x.model)))
  )
}

/** Models with an unfinished task: they cannot be deleted meanwhile. */
export function busyModels(tasks: ModelFileTask[]) {
  return new Set(tasks.filter((x) => !taskFinished(x.state)).map((x) => modelKey(x.source, x.model)))
}
