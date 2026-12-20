// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { Frame, FrameHeader, FramePanel, FrameTitle } from "@/components/reui/frame"
import { Progress } from "@/components/ui/progress"
import { Skeleton } from "@/components/ui/skeleton"
import { formatCompact, formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

type Row = { id: string; label: string; requests: number; tokens: number }

export function RankingPanel({
  title,
  rows,
  isLoading,
}: {
  title: string
  rows: Row[] | undefined
  isLoading: boolean
}) {
  const max = Math.max(1, ...(rows ?? []).map((r) => r.tokens))

  return (
    <Frame dense className="h-full min-w-0">
      <FrameHeader>
        <FrameTitle className="text-base font-semibold">{title}</FrameTitle>
      </FrameHeader>
      <FramePanel className="flex flex-1 flex-col gap-4">
        {isLoading || !rows ? (
          Array.from({ length: 5 }, (_, i) => (
            <div key={i} className="flex flex-col gap-2">
              <div className="flex justify-between gap-3">
                <Skeleton className="h-4 w-32" />
                <Skeleton className="h-4 w-16" />
              </div>
              <Skeleton className="h-1.5 w-full" />
            </div>
          ))
        ) : rows.length === 0 ? (
          <p className="text-muted-foreground py-6 text-center text-sm">
            {t.overview.emptyList}
          </p>
        ) : (
          rows.map((row) => (
            <div key={row.id} className="flex min-w-0 flex-col gap-2">
              <div className="flex items-baseline justify-between gap-3">
                <span className="truncate text-sm font-medium">{row.label}</span>
                <span className="text-muted-foreground shrink-0 text-xs tabular-nums">
                  <span className="text-foreground font-medium">
                    {t.overview.tokensValue(formatCompact(row.tokens))}
                  </span>{" "}
                  · {t.overview.requestsShort(formatNumber(row.requests))}
                </span>
              </div>
              <Progress
                value={(row.tokens / max) * 100}
                aria-label={row.label}
              />
            </div>
          ))
        )}
      </FramePanel>
    </Frame>
  )
}
