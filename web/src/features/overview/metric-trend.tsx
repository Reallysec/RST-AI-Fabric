// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Adapted from ReUI chart-6: metric tiles that switch one trend chart, each
// figure read against the period before it.
import { ArrowDownRightIcon, ArrowUpRightIcon } from "lucide-react"
import { useMemo, useState, useSyncExternalStore, type CSSProperties, type ReactNode } from "react"
import {
  Area,
  CartesianGrid,
  ComposedChart,
  usePlotArea,
  XAxis,
  YAxis,
  type DotItemDotProps,
} from "recharts"

import { Badge, type BadgeProps } from "@/components/reui/badge"
import { Frame, FramePanel } from "@/components/reui/frame"
import { ChartContainer, ChartTooltip, type ChartConfig } from "@/components/ui/chart"
import { Skeleton } from "@/components/ui/skeleton"
import {
  formatCompact,
  formatCost,
  formatMs,
  formatNumber,
  formatPercent,
  formatSeriesTick,
} from "@/lib/format"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

import { changeOf, trendRows, type Change, type TrendPoint, type TrendRow } from "./trend-rows"

export type TrendMetric = {
  key: string
  label: string
  /** The headline figure; null when nothing was measured. */
  value: number | null
  previous?: number | null
  /** Whether more is worse; left out, a change is only reported, not judged. */
  lowerIsBetter?: boolean
  /** Compared in percentage points instead of relative to the earlier figure. */
  ratio?: boolean
  headline: (value: number) => string
  /** Exact figure for the tooltip; the headline format when left out. */
  exact?: (value: number) => string
  axis?: (value: number) => string
  /** What the figure is made of; shown above the chart while selected. */
  detail?: string
  color?: string
  points: TrendPoint[] | undefined
  previousPoints?: TrendPoint[]
}

type Totals = {
  requests: number
  errors: number
  rejected: number
  prompt_tokens: number
  completion_tokens: number
  cost: number
  avg_latency_ms: number
}

type SeriesPoint = {
  requests: number
  errors: number
  tokens: number
  cost: number
  avg_latency_ms: number | null
}

type Period<P> = { totals: Totals; series: P[] }

const errorRate = (v: { requests: number; errors: number }) =>
  v.requests > 0 ? v.errors / v.requests : null

/** The metrics the overview and the key and model pages share. */
export function trafficMetrics<P extends SeriesPoint>(
  current: Period<P>,
  previous: Period<P> | undefined,
  timeOf: (point: P) => string
): TrendMetric[] {
  const { totals } = current
  const points = (series: P[] | undefined, value: (point: P) => number | null) =>
    series?.map((point) => ({ t: timeOf(point), value: value(point) }))
  const metric = (
    spec: Omit<TrendMetric, "value" | "previous" | "points" | "previousPoints">,
    total: (totals: Totals) => number | null,
    value: (point: P) => number | null
  ): TrendMetric => ({
    ...spec,
    value: total(totals),
    previous: previous && total(previous.totals),
    points: points(current.series, value),
    previousPoints: points(previous?.series, value),
  })
  return [
    metric(
      { key: "requests", label: t.overview.requests, headline: formatNumber },
      (v) => v.requests,
      (p) => p.requests
    ),
    metric(
      {
        key: "errors",
        label: t.overview.errorRateLabel,
        headline: formatPercent,
        axis: (v) => `${Number((v * 100).toFixed(2))}%`,
        lowerIsBetter: true,
        ratio: true,
        color: "var(--destructive)",
        detail: `${t.overview.errors} ${formatNumber(totals.errors)} · ${t.overview.rejected(formatNumber(totals.rejected))}`,
      },
      errorRate,
      errorRate
    ),
    metric(
      {
        key: "tokens",
        label: t.overview.tokens,
        headline: formatCompact,
        exact: formatNumber,
        detail: t.overview.tokensSplit(
          formatCompact(totals.prompt_tokens),
          formatCompact(totals.completion_tokens)
        ),
      },
      (v) => v.prompt_tokens + v.completion_tokens,
      (p) => p.tokens
    ),
    metric(
      {
        key: "cost",
        label: t.overview.cost,
        headline: formatCost,
        axis: (v) => (v < 10 ? `¥${Number(v.toPrecision(2))}` : `¥${formatCompact(Math.round(v))}`),
        detail: t.overview.costHint,
      },
      (v) => v.cost,
      (p) => p.cost
    ),
    metric(
      { key: "latency", label: t.overview.avgLatency, headline: formatMs, lowerIsBetter: true },
      (v) => v.avg_latency_ms || null,
      (p) => p.avg_latency_ms
    ),
  ]
}

const toneVariants = {
  neutral: "secondary",
  good: "success-light",
  watch: "warning-light",
  bad: "destructive-light",
} as const satisfies Record<Change["tone"], BadgeProps["variant"]>

const toneText = {
  neutral: "text-foreground",
  good: "text-success",
  watch: "text-warning",
  bad: "text-destructive",
} as const satisfies Record<Change["tone"], string>

function ChangeArrow({ change }: { change: Change }) {
  const Icon = change.amount > 0 ? ArrowUpRightIcon : ArrowDownRightIcon
  return <Icon aria-hidden="true" className="size-3" />
}

/** Dividers between the tiles at 2, 3 and 6 columns. */
const DIVIDERS = [
  "",
  "border-s",
  "border-t @xl:border-s @xl:border-t-0",
  "border-s border-t @xl:border-s-0 @5xl:border-s @5xl:border-t-0",
  "border-t @xl:border-s @5xl:border-t-0",
  "border-s border-t @5xl:border-t-0",
]
const TILE_GRID = "grid auto-rows-fr grid-cols-2 @xl:grid-cols-3 @5xl:grid-cols-6"
const EDGE_TO_EDGE = "-mx-(--frame-panel-px) -my-(--frame-panel-py)"
const TILE = "flex min-w-0 flex-col items-start gap-2.5 px-(--frame-panel-px) py-(--frame-panel-py)"

function Tiles({
  metrics,
  active,
  onSelect,
}: {
  metrics: TrendMetric[]
  active: number
  onSelect: (key: string) => void
}) {
  // The indicator's slot at each column count, in its own widths and heights.
  const slot = {
    "--x2": `${(active % 2) * 100}%`,
    "--y2": `${Math.floor(active / 2) * 100}%`,
    "--x3": `${(active % 3) * 100}%`,
    "--y3": `${Math.floor(active / 3) * 100}%`,
    "--x6": `${active * 100}%`,
  } as CSSProperties
  return (
    <div role="group" aria-label={t.overview.metric} className={cn("relative", EDGE_TO_EDGE, TILE_GRID)}>
      {metrics.map((metric, index) => {
        const pressed = index === active
        const change = changeOf(metric)
        return (
          <button
            key={metric.key}
            type="button"
            aria-pressed={pressed}
            data-testid={`metric-${metric.key}`}
            onClick={() => onSelect(metric.key)}
            className={cn(
              TILE,
              "hover:bg-muted/40 focus-visible:ring-ring/50 text-start transition-colors outline-none focus-visible:z-10 focus-visible:ring-[3px] focus-visible:ring-inset",
              DIVIDERS[index]
            )}
          >
            <span
              className={cn(
                "w-full truncate text-sm transition-colors",
                pressed ? "text-foreground" : "text-muted-foreground"
              )}
            >
              {metric.label}
            </span>
            <span className="text-2xl leading-none font-semibold tracking-tight tabular-nums">
              {metric.value == null ? "-" : metric.headline(metric.value)}
            </span>
            {metric.previous == null ? null : (
              <span className="flex min-h-5 min-w-0 flex-wrap items-center gap-x-1.5 gap-y-1">
                {change ? (
                  <Badge variant={toneVariants[change.tone]} className="tabular-nums">
                    <ChangeArrow change={change} />
                    {change.label}
                  </Badge>
                ) : null}
                <span className="text-muted-foreground text-xs whitespace-nowrap tabular-nums">
                  {t.overview.previousValue(metric.headline(metric.previous))}
                </span>
              </span>
            )}
          </button>
        )
      })}
      <span
        aria-hidden="true"
        style={slot}
        className="pointer-events-none absolute start-0 top-0 h-1/3 w-1/2 translate-x-(--x2) translate-y-(--y2) transition-[translate] duration-200 ease-[cubic-bezier(0.22,1,0.36,1)] motion-reduce:transition-none @xl:h-1/2 @xl:w-1/3 @xl:translate-x-(--x3) @xl:translate-y-(--y3) @5xl:h-full @5xl:w-1/6 @5xl:translate-x-(--x6) @5xl:translate-y-0"
      >
        <span className="bg-primary absolute inset-x-(--frame-panel-px) bottom-0 h-0.5 rounded-full" />
      </span>
    </div>
  )
}

/** The previous period's key, dashed like its line. */
function PreviousKey() {
  return (
    <span aria-hidden="true" className="flex w-3 shrink-0 justify-between">
      <span className="bg-muted-foreground h-0.5 w-1 rounded-full" />
      <span className="bg-muted-foreground h-0.5 w-1 rounded-full" />
    </span>
  )
}

function CurrentKey({ color }: { color: string }) {
  return (
    <span aria-hidden="true" className="flex w-3 shrink-0 justify-center">
      <span className="size-2 rounded-full" style={{ backgroundColor: color }} />
    </span>
  )
}

const REDUCED = "(prefers-reduced-motion: reduce)"
function useReducedMotion() {
  return useSyncExternalStore(
    (notify) => {
      const query = window.matchMedia(REDUCED)
      query.addEventListener("change", notify)
      return () => query.removeEventListener("change", notify)
    },
    () => window.matchMedia(REDUCED).matches
  )
}

/** Round ticks from zero that cover max in at most five steps. */
export function valueTicks(max: number, whole: boolean) {
  if (max <= 0) return [0, 1]
  const top = max * 1.08
  const power = 10 ** Math.floor(Math.log10(top / 4))
  let step = [1, 2, 2.5, 5, 10].map((unit) => unit * power).find((size) => Math.ceil(top / size) <= 5) ?? 10 * power
  if (whole) step = Math.ceil(step)
  return Array.from({ length: Math.ceil(top / step) + 1 }, (_, i) => i * step)
}

const MARGIN = { top: 24, right: 12, bottom: 0, left: 0 }
const DOT = { r: 4, fill: "var(--color-current)", stroke: "var(--card)", strokeWidth: 2 }
const PREVIOUS_DOT = { r: 3, fill: "var(--color-previous)", stroke: "var(--card)", strokeWidth: 1.5 }
const SERIES_MOTION = { animationDuration: 200, animationEasing: "ease-out" } as const

/** The last whole bucket: a haloed dot and its figure. */
function EndMark({ cx, cy, index, last, label }: DotItemDotProps & { last: number; label: string }) {
  const plot = usePlotArea()
  if (index !== last || !plot || cx == null || cy == null) return null
  const above = cy - 22 >= plot.y
  const start = cx - plot.x < 60
  return (
    <g aria-hidden="true" className="pointer-events-none">
      <circle cx={cx} cy={cy} r={7} fill="var(--color-current)" fillOpacity={0.16} />
      <circle cx={cx} cy={cy} r={3.5} fill="var(--color-current)" stroke="var(--card)" strokeWidth={1.5} />
      <text
        x={start ? cx + 10 : cx - 10}
        y={above ? cy - 10 : cy + 18}
        textAnchor={start ? "start" : "end"}
        stroke="var(--card)"
        strokeWidth={3}
        strokeLinejoin="round"
        paintOrder="stroke"
        className="fill-foreground text-xs font-medium tabular-nums"
      >
        {label}
      </text>
    </g>
  )
}

function timeLabel(value: string, hourly: boolean) {
  return hourly ? `${formatSeriesTick(value, false)} ${formatSeriesTick(value, true)}` : formatSeriesTick(value, false)
}

function ReadoutRow({ glyph, label, value, className }: { glyph?: ReactNode; label: string; value: string; className?: string }) {
  return (
    <div className={cn("flex items-center justify-between gap-6", className)}>
      <span className="text-muted-foreground inline-flex items-center gap-1.5">
        {glyph}
        {label}
      </span>
      <span className="font-medium tabular-nums">{value}</span>
    </div>
  )
}

function Readout({
  active,
  payload,
  metric,
  hourly,
  color,
}: {
  active?: boolean
  payload?: { payload?: TrendRow }[]
  metric: TrendMetric
  hourly: boolean
  color: string
}) {
  const row = payload?.[0]?.payload
  if (!active || !row) return null
  const format = metric.exact ?? metric.headline
  const show = (value: number | null) => (value == null ? "-" : format(value))
  const change = changeOf({ ...metric, value: row.value, previous: row.previous })
  return (
    <div className="bg-popover text-popover-foreground flex min-w-48 flex-col gap-1.5 rounded-lg border p-3 text-xs shadow-lg">
      <ReadoutRow
        glyph={<CurrentKey color={color} />}
        label={row.unfinished ? t.overview.unfinished(timeLabel(row.t, hourly)) : timeLabel(row.t, hourly)}
        value={show(row.value)}
      />
      {row.previousT ? (
        <ReadoutRow glyph={<PreviousKey />} label={timeLabel(row.previousT, hourly)} value={show(row.previous)} />
      ) : null}
      {change ? (
        <ReadoutRow label={t.overview.change} value={change.label} className={cn("border-t pt-1.5", toneText[change.tone])} />
      ) : null}
    </div>
  )
}

function Plot({ metric, hourly }: { metric: TrendMetric; hourly: boolean }) {
  const still = useReducedMotion()
  const color = metric.color ?? "var(--primary)"
  const { points, previousPoints } = metric
  const rows = useMemo(() => trendRows(points ?? [], previousPoints, hourly), [points, previousPoints, hourly])
  const whole = metric.key === "requests" || metric.key === "tokens" || metric.key === "keys"
  const ticks = useMemo(
    () => valueTicks(Math.max(0, ...rows.flatMap((row) => [row.value ?? 0, row.previous ?? 0])), whole),
    [rows, whole]
  )
  const xTicks = useMemo(() => {
    const every = Math.ceil(rows.length / 8)
    return rows.filter((_, index) => (rows.length - 1 - index) % every === 0).map((row) => row.t)
  }, [rows])
  const last = rows.findLastIndex((row) => row.current != null)
  const compare = previousPoints !== undefined
  const config = {
    current: { label: metric.label, color },
    previous: { label: t.overview.previousPeriod, color: "var(--muted-foreground)" },
  } satisfies ChartConfig
  const series = { type: "monotone", connectNulls: true, isAnimationActive: !still, ...SERIES_MOTION } as const

  return (
    <div className="flex flex-col gap-4">
      <div className="text-muted-foreground flex flex-wrap items-center justify-between gap-x-4 gap-y-2 text-xs tabular-nums">
        <span>{metric.detail}</span>
        {compare ? (
          <ul className="flex flex-wrap items-center gap-x-4 gap-y-2">
            <li className="text-foreground flex items-center gap-1.5">
              <CurrentKey color={color} />
              {t.overview.currentPeriod}
            </li>
            <li className="flex items-center gap-1.5">
              <PreviousKey />
              {t.overview.previousPeriod}
            </li>
          </ul>
        ) : null}
      </div>
      <ChartContainer
        config={config}
        role="group"
        aria-label={t.overview.trendOf(metric.label)}
        className="has-[:focus-visible]:ring-ring/50 aspect-auto h-72 w-full min-w-0 has-[:focus-visible]:ring-[3px] [&_[class*=recharts-zIndex-layer]]:outline-hidden"
      >
        <ComposedChart accessibilityLayer data={rows} margin={MARGIN}>
          <CartesianGrid vertical={false} />
          <XAxis
            dataKey="t"
            ticks={xTicks}
            interval="preserveEnd"
            tickFormatter={(value: string) => formatSeriesTick(value, hourly)}
            tickLine={false}
            axisLine={false}
            tickMargin={10}
            padding={{ left: 8, right: 8 }}
          />
          <YAxis
            ticks={ticks}
            domain={[0, ticks[ticks.length - 1]]}
            tickFormatter={metric.axis ?? metric.headline}
            tickLine={false}
            axisLine={false}
            tickMargin={6}
            width={56}
          />
          <ChartTooltip
            isAnimationActive={false}
            content={<Readout metric={metric} hourly={hourly} color={color} />}
          />
          <Area
            {...series}
            dataKey="previous"
            stroke="var(--color-previous)"
            strokeOpacity={0.7}
            strokeWidth={1.25}
            strokeDasharray="4 4"
            fill="none"
            dot={false}
            activeDot={compare ? PREVIOUS_DOT : false}
          />
          <Area
            {...series}
            dataKey="pending"
            stroke="var(--color-current)"
            strokeOpacity={0.3}
            strokeWidth={2}
            fill="var(--color-current)"
            fillOpacity={0.03}
            dot={false}
            activeDot={DOT}
          />
          <Area
            {...series}
            dataKey="current"
            stroke="var(--color-current)"
            strokeWidth={2}
            fill="var(--color-current)"
            fillOpacity={0.08}
            dot={(props: DotItemDotProps) => (
              <EndMark
                {...props}
                key={props.index}
                last={last}
                label={metric.headline(rows[props.index]?.current ?? 0)}
              />
            )}
            activeDot={DOT}
          />
        </ComposedChart>
      </ChartContainer>
    </div>
  )
}

export function MetricTrend({
  metrics,
  hourly,
}: {
  /** Undefined while loading. */
  metrics: TrendMetric[] | undefined
  hourly: boolean
}) {
  const [selected, setSelected] = useState("requests")
  const active = Math.max(0, metrics?.findIndex((metric) => metric.key === selected) ?? 0)
  return (
    <Frame dense className="w-full min-w-0" data-testid="metric-trend">
      <FramePanel className="@container">
        {metrics ? (
          <Tiles metrics={metrics} active={active} onSelect={setSelected} />
        ) : (
          <div className={cn(EDGE_TO_EDGE, TILE_GRID)}>
            {DIVIDERS.map((divider, index) => (
              <div key={index} className={cn(TILE, divider)}>
                <Skeleton className="h-5 w-16" />
                <Skeleton className="h-6 w-24" />
                <Skeleton className="h-5 w-20" />
              </div>
            ))}
          </div>
        )}
      </FramePanel>
      <FramePanel>
        {metrics ? <Plot metric={metrics[active]} hourly={hourly} /> : <Skeleton className="h-80 w-full" />}
      </FramePanel>
    </Frame>
  )
}
