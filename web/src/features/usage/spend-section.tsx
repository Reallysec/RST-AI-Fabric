// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

/** Where the period's usage went: the map, and the picked item day by day. */
import { Link } from "@tanstack/react-router"
import { ChartColumnIcon, FilterIcon, ScrollTextIcon } from "lucide-react"
import { useMemo, useState } from "react"
import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from "recharts"

import { RegionError } from "@/components/region-error"
import { Frame, FrameHeader, FramePanel, FrameTitle } from "@/components/reui/frame"
import { Button } from "@/components/ui/button"
import { ChartContainer, ChartTooltip, type ChartConfig } from "@/components/ui/chart"
import { Empty, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import type { UsageTrendGroup, UsageTrendRow } from "@/lib/api"
import { formatCompact, formatDate, formatNumber, formatPercent, fromDateParam } from "@/lib/format"
import { t } from "@/lib/strings"

import { daysBetween, formatMetric, leafOf, metricValue, OTHERS, splitLeaves, type Leaf, type SpendMetric } from "./spend"
import { SpendMap } from "./spend-map"

const METRICS: SpendMetric[] = ["cost", "tokens", "requests"]
export const SPLITS: UsageTrendGroup[] = ["project", "model", "key"]
const CONFIG = { value: { label: t.usage.trendTitle, color: "var(--primary)" } } satisfies ChartConfig

function dayTick(day: string) {
  const d = fromDateParam(day)
  return `${d.getMonth() + 1}/${d.getDate()}`
}

/** The picked item's figures and its usage per day. */
function Inspector({
  leaf,
  group,
  metric,
  onProject,
}: {
  leaf: Leaf
  /** null while the total is read. */
  group: UsageTrendGroup | null
  metric: SpendMetric
  /** Narrows the page to this project; left out when it already is. */
  onProject?: (id: string) => void
}) {
  const points = leaf.daily.map((day) => ({ day: day.day, value: metricValue(day, metric) }))
  const tokens = leaf.prompt_tokens + leaf.completion_tokens
  const others = METRICS.filter((item) => item !== metric)
  const named = group !== null && leaf.id !== OTHERS && leaf.id !== ""
  return (
    <section aria-label={leaf.label} data-testid="spend-inspector" className="flex min-w-0 flex-col gap-4">
      <div className="flex items-start justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-0.5">
          <h3 className="truncate text-sm font-medium" title={leaf.label}>
            {leaf.label}
          </h3>
          <span className="text-2xl font-semibold tracking-tight tabular-nums">
            {formatMetric(metricValue(leaf, metric), metric)}
          </span>
        </div>
        {named && group === "project" && onProject ? (
          <Button type="button" variant="outline" size="sm" onClick={() => onProject(leaf.id)}>
            <FilterIcon data-icon="inline-start" aria-hidden="true" />
            {t.usage.onlyProject}
          </Button>
        ) : named && group !== "project" ? (
          <Button
            variant="outline"
            size="sm"
            nativeButton={false}
            render={
              <Link to="/logs" search={group === "key" ? { key_id: leaf.id, range: "30d" } : { model: leaf.id, range: "30d" }} />
            }
          >
            <ScrollTextIcon data-icon="inline-start" aria-hidden="true" />
            {t.logs.title}
          </Button>
        ) : null}
      </div>
      <ChartContainer config={CONFIG} className="aspect-auto h-48 w-full min-w-0">
        <BarChart data={points} margin={{ top: 4, right: 0, bottom: 0, left: 0 }} accessibilityLayer>
          <CartesianGrid vertical={false} strokeDasharray="3 3" />
          <XAxis dataKey="day" tickLine={false} axisLine={false} tickMargin={8} minTickGap={20} tickFormatter={dayTick} />
          <YAxis
            width={48}
            tickLine={false}
            axisLine={false}
            tickMargin={6}
            tickCount={4}
            allowDecimals={metric === "cost"}
            tickFormatter={(value: number) => (metric === "cost" ? `¥${formatCompact(value)}` : formatCompact(value))}
          />
          <ChartTooltip
            cursor={{ fill: "var(--muted)", opacity: 0.5 }}
            isAnimationActive={false}
            content={({ active, payload }) => {
              const point = payload?.[0]?.payload as { day: string; value: number } | undefined
              if (!active || !point) return null
              return (
                <div className="bg-popover text-popover-foreground flex flex-col gap-0.5 rounded-lg border px-3 py-2 text-xs shadow-lg">
                  <span className="text-muted-foreground">{formatDate(fromDateParam(point.day).toISOString())}</span>
                  <span className="font-medium tabular-nums">{formatMetric(point.value, metric)}</span>
                </div>
              )
            }}
          />
          <Bar dataKey="value" fill="var(--color-value)" radius={[3, 3, 0, 0]} maxBarSize={28} isAnimationActive={false} />
        </BarChart>
      </ChartContainer>
      <dl className="grid grid-cols-3 gap-3 border-t pt-4">
        {others.map((item) => (
          <div key={item} className="flex min-w-0 flex-col gap-0.5">
            <dt className="text-muted-foreground text-xs">{t.usage.metric[item]}</dt>
            <dd
              className="truncate text-sm font-medium tabular-nums"
              title={item === "tokens" ? formatNumber(tokens) : undefined}
            >
              {formatMetric(metricValue(leaf, item), item, true)}
            </dd>
          </div>
        ))}
        <div className="flex min-w-0 flex-col gap-0.5">
          <dt className="text-muted-foreground text-xs">{t.usage.kpi.errorRate}</dt>
          <dd className="text-sm font-medium tabular-nums">
            {formatPercent(leaf.requests > 0 ? leaf.errors / leaf.requests : 0)}
          </dd>
        </div>
      </dl>
    </section>
  )
}

export function SpendSection({
  rows,
  isLoading,
  error,
  onRetry,
  from,
  to,
  onProject,
}: {
  rows: Record<UsageTrendGroup, UsageTrendRow[] | undefined>
  isLoading: boolean
  error: Error | null
  onRetry: () => void
  from: string
  to: string
  onProject?: (id: string) => void
}) {
  const [metric, setMetric] = useState<SpendMetric>("cost")
  const [group, setGroup] = useState<UsageTrendGroup>("project")
  const [picked, setPicked] = useState<string | null>(null)

  const view = useMemo(() => {
    if (!rows.project || !rows.model || !rows.key) return undefined
    const days = daysBetween(from, to)
    return {
      total: leafOf("", t.usage.totalRow, rows.project, days),
      splits: SPLITS.map((split) => ({ group: split, ...splitLeaves(rows[split] ?? [], split, metric, days) })),
    }
  }, [rows.project, rows.model, rows.key, metric, from, to])

  const leaves = view?.splits.find((split) => split.group === group)?.leaves ?? []
  // Gone after a change of period, project or metric: back to the total.
  const leaf = leaves.find((item) => item.id === picked)

  return (
    <Frame dense className="w-full min-w-0">
      <FrameHeader className="flex-row flex-wrap items-center justify-between gap-3">
        <FrameTitle className="text-base font-semibold">{t.usage.mapTitle}</FrameTitle>
        <Tabs value={metric} onValueChange={(value) => setMetric(value as SpendMetric)}>
          <TabsList aria-label={t.usage.metricLabel}>
            {METRICS.map((item) => (
              <TabsTrigger key={item} value={item}>
                {t.usage.metric[item]}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
      </FrameHeader>
      <FramePanel>
        {error ? (
          <RegionError error={error} onRetry={onRetry} />
        ) : isLoading || !view ? (
          <Skeleton className="h-88 w-full" />
        ) : metricValue(view.total, metric) === 0 ? (
          <Empty>
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <ChartColumnIcon aria-hidden="true" />
              </EmptyMedia>
              <EmptyTitle>{view.total.requests > 0 ? t.usage.emptyMetric : t.usage.emptyTitle}</EmptyTitle>
            </EmptyHeader>
          </Empty>
        ) : (
          <div className="grid items-center gap-8 xl:grid-cols-[minmax(0,1fr)_22rem]">
            <div className="@container min-w-0">
              <SpendMap
                total={view.total}
                splits={view.splits}
                group={group}
                leafId={leaf?.id ?? null}
                metric={metric}
                onGroupChange={(next) => {
                  setGroup(next)
                  setPicked(null)
                }}
                onLeafChange={setPicked}
              />
            </div>
            <Inspector leaf={leaf ?? view.total} group={leaf ? group : null} metric={metric} onProject={onProject} />
          </div>
        )}
      </FramePanel>
    </Frame>
  )
}
