// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import type { DeploymentConfig } from "@/lib/api"

import { argsToText, gpuText } from "./deployment-args"

export type FieldChange = {
  field: "engine" | "image" | "model" | "served" | "port" | "gpus" | "healthPath" | "loras" | "args" | "env"
  removed: string[]
  added: string[]
}

const lines = (s: string) => s.split("\n").filter(Boolean)
const envLines = (c: DeploymentConfig) =>
  Object.entries(c.env)
    .map(([k, v]) => `${k}=${v}`)
    .sort()

/** Each field as the lines it is compared by. */
const fields = (c: DeploymentConfig): Record<FieldChange["field"], string[]> => ({
  engine: lines(c.engine),
  image: lines(c.image),
  model: lines(c.model),
  served: lines(c.served_model_name),
  port: [String(c.port)],
  gpus: lines(gpuText(c)),
  healthPath: lines(c.health_path),
  loras: (c.loras ?? []).map((l) => `${l.name}=${l.path}`),
  args: lines(argsToText(c.args)),
  env: envLines(c),
})

/** What changes from `before` to `after`; without `before`, everything `after` sets. */
export function configChanges(before: DeploymentConfig | null, after: DeploymentConfig): FieldChange[] {
  const a = before ? fields(before) : null
  const b = fields(after)
  const out: FieldChange[] = []
  for (const field of Object.keys(b) as FieldChange["field"][]) {
    const old = a?.[field] ?? []
    const removed = old.filter((l) => !b[field].includes(l))
    const added = b[field].filter((l) => !old.includes(l))
    if (removed.length > 0 || added.length > 0) out.push({ field, removed, added })
    // Same lines in another order (arguments): show the whole field.
    else if (old.length > 0 && old.join("\n") !== b[field].join("\n")) out.push({ field, removed: old, added: b[field] })
  }
  return out
}
