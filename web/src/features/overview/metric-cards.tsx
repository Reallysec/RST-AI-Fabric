// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import type { ReactNode } from "react"

import { Badge, type BadgeProps } from "@/components/reui/badge"
import {
  Frame,
  FrameHeader,
  FramePanel,
  FrameTitle,
} from "@/components/reui/frame"
import { Separator } from "@/components/ui/separator"
import { Skeleton } from "@/components/ui/skeleton"

export type Metric = {
  title: string
  value: string
  badge?: { label: string; variant: BadgeProps["variant"] }
  /** Optional secondary line; omitted rather than repeating the title. */
  description?: string
  icon: ReactNode
}

const GRID = "grid grid-cols-1 items-stretch gap-6 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-5"

// Adapted from ReUI solution-ai-ops-1 ProviderMetricCards.
export function MetricGrid({ metrics, className = GRID }: { metrics: Metric[]; className?: string }) {
  return (
    <div className={className}>
      {metrics.map((metric) => (
        <Frame key={metric.title} dense className="h-full min-w-0">
          <FrameHeader className="flex-row items-center justify-between gap-3">
            <FrameTitle className="text-muted-foreground text-sm font-medium">
              {metric.title}
            </FrameTitle>
            <div className="[&_svg]:text-muted-foreground [&_svg]:size-4">
              {metric.icon}
            </div>
          </FrameHeader>
          <FramePanel className="flex flex-1 flex-col gap-2.5">
            <div className="flex flex-wrap items-center gap-2.5">
              <span className="text-foreground text-2xl font-medium tracking-tight tabular-nums">
                {metric.value}
              </span>
              {metric.badge ? (
                <Badge variant={metric.badge.variant}>{metric.badge.label}</Badge>
              ) : null}
            </div>
            {metric.description ? (
              <>
                <Separator />
                <div className="text-muted-foreground text-xs tabular-nums">{metric.description}</div>
              </>
            ) : null}
          </FramePanel>
        </Frame>
      ))}
    </div>
  )
}

export function MetricCardsSkeleton({ count = 5, className = GRID }: { count?: number; className?: string }) {
  return (
    <div className={className}>
      {Array.from({ length: count }, (_, i) => (
        <Frame key={i} dense className="h-full min-w-0">
          <FrameHeader className="flex-row items-center justify-between gap-3">
            <Skeleton className="h-4 w-20" />
            <Skeleton className="size-4" />
          </FrameHeader>
          <FramePanel className="flex flex-1 flex-col gap-2.5">
            <Skeleton className="h-8 w-28" />
            <Separator />
            <Skeleton className="h-3 w-32" />
          </FramePanel>
        </Frame>
      ))}
    </div>
  )
}
