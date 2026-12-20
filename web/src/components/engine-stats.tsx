// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { Meter } from "@/components/meter"
import type { Upstream } from "@/lib/api"
import { formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

/** Live vLLM load for one upstream: running / waiting and a KV cache bar. */
export function EngineStats({ engine }: { engine: Upstream["engine"] }) {
  if (!engine) {
    return <span className="text-muted-foreground text-xs">{t.models.engineNone}</span>
  }
  const kv = engine.kv_cache_usage
  return (
    <div className="flex items-center gap-2 text-xs tabular-nums">
      <span>{t.models.engineRunning(formatNumber(engine.running))}</span>
      <span className={engine.waiting > 0 ? "text-foreground" : "text-muted-foreground"}>
        {t.models.engineWaiting(formatNumber(engine.waiting))}
      </span>
      <span className="text-muted-foreground" aria-hidden="true">{t.models.engineKv}</span>
      <Meter value={kv} label={t.models.engineKv} className="w-14" />
      <span className="text-muted-foreground w-9 text-right" aria-hidden="true">{Math.round(kv * 100)}%</span>
    </div>
  )
}
