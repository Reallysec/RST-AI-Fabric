// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { Badge } from "@/components/reui/badge"
import type { Log } from "@/lib/api"
import { formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

/** Turned away by the gateway itself (limits, budgets, permissions, queue timeout). */
export function isRejected(log: Log) {
  return log.status_code === 403 || log.status_code === 429
}

/** Shown when the response cache answered instead of the model. */
export function LogCacheBadge({ log }: { log: Log }) {
  if (!log.cache) return null
  return (
    <Badge variant="info-light" title={t.logs.cacheSaved(formatNumber(log.cache_tokens))}>
      {log.cache === "reworded-hit" ? t.logs.cacheReworded : t.logs.cacheHit}
    </Badge>
  )
}

/** Status code badge: green for success, amber for gateway rejections, red for failures. */
export function LogStatusBadge({ log }: { log: Log }) {
  const ok = log.status_code < 400
  const rejected = isRejected(log)
  return (
    <Badge
      variant={ok ? "success-light" : rejected ? "warning-light" : "destructive-light"}
      className="tabular-nums"
    >
      {rejected ? `${log.status_code} · ${t.logs.rejected}` : log.status_code}
    </Badge>
  )
}
