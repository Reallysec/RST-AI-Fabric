// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import type { ReactNode } from "react"

import { Badge } from "@/components/reui/badge"
import { Frame, FramePanel } from "@/components/reui/frame"
import { Skeleton } from "@/components/ui/skeleton"
import type { LogSummary } from "@/lib/api"
import { formatCompact, formatCost, formatMs, formatNumber, formatPercent } from "@/lib/format"
import { t } from "@/lib/strings"

function Stat({ label, value, hint }: { label: string; value: ReactNode; hint?: string }) {
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <span className="text-muted-foreground text-xs">{label}</span>
      <div className="flex min-w-0 flex-wrap items-center gap-2 text-lg font-semibold tracking-tight tabular-nums">
        {value}
      </div>
      {hint ? <span className="text-muted-foreground truncate text-xs tabular-nums">{hint}</span> : null}
    </div>
  )
}

const GRID = "grid grid-cols-2 gap-x-6 gap-y-4 md:grid-cols-3 xl:grid-cols-6"

/** Totals for the current log filter, adapted from the ReUI stats-18 metric strip. */
export function LogSummaryStrip({ summary }: { summary: LogSummary | undefined }) {
  return (
    <Frame dense className="w-full min-w-0">
      <FramePanel>
        {!summary ? (
          <div className={GRID}>
            {Array.from({ length: 6 }, (_, i) => (
              <div key={i} className="flex flex-col gap-1.5">
                <Skeleton className="h-3 w-16" />
                <Skeleton className="h-6 w-20" />
              </div>
            ))}
          </div>
        ) : (
          <SummaryStats summary={summary} />
        )}
      </FramePanel>
    </Frame>
  )
}

function SummaryStats({ summary: s }: { summary: LogSummary }) {
  const rate = s.requests > 0 ? s.errors / s.requests : 0
  const succeeded = s.requests - s.errors
  return (
    <div className={GRID}>
      <Stat
        label={t.logs.summary.requests}
        value={formatNumber(s.requests)}
        hint={
          s.cache_hits > 0
            ? t.logs.summary.cacheHint(formatNumber(s.cache_hits), formatCompact(s.cache_tokens))
            : undefined
        }
      />
      <Stat
        label={t.logs.summary.errorRate}
        value={
          <Badge
            size="lg"
            variant={rate >= 0.05 ? "destructive-light" : rate >= 0.01 ? "warning-light" : "success-light"}
            className="tabular-nums"
          >
            {formatPercent(rate)}
          </Badge>
        }
        hint={t.logs.summary.errorsSplit(formatNumber(s.errors), formatNumber(s.rejected))}
      />
      <Stat
        label={t.logs.summary.latency}
        value={succeeded > 0 ? `${formatMs(s.p50_latency_ms)} / ${formatMs(s.p95_latency_ms)}` : "-"}
        hint={succeeded > 0 ? t.logs.summary.latencyHint(formatMs(s.avg_latency_ms)) : undefined}
      />
      <Stat
        label={t.logs.summary.ttft}
        value={s.avg_ttft_ms > 0 ? formatMs(s.avg_ttft_ms) : "-"}
        hint={t.logs.summary.ttftHint}
      />
      <Stat
        label={t.logs.summary.tokens}
        value={formatCompact(s.prompt_tokens + s.completion_tokens)}
        hint={t.overview.tokensSplit(formatCompact(s.prompt_tokens), formatCompact(s.completion_tokens))}
      />
      <Stat label={t.logs.summary.cost} value={formatCost(s.cost)} />
    </div>
  )
}
