// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Adapted from ReUI data-grid-base-9: requests over time split by outcome. A
// click or a drag narrows the table below to that span; arrow keys read a bar.
import { XIcon } from "lucide-react"
import {
  memo,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
  type RefObject,
} from "react"
import {
  Bar,
  BarChart,
  CartesianGrid,
  useActiveTooltipLabel,
  usePlotArea,
  XAxis,
  YAxis,
  type BarShapeProps,
} from "recharts"

import { Button } from "@/components/ui/button"
import { ChartContainer, ChartTooltip, type ChartConfig } from "@/components/ui/chart"
import { Skeleton } from "@/components/ui/skeleton"
import type { LogHistogram } from "@/lib/api"
import { formatCompact, formatDateTime, formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

import { barTotal, logBars, type LogBar, type TimeWindow } from "./log-buckets"

const v = t.logs.volume
const DAY = 86_400_000

/** Drawn from the bottom up. */
const OUTCOMES = [
  { key: "success", label: v.success, fill: "fill-primary/70", dot: "bg-primary/70" },
  { key: "client_error", label: v.clientError, fill: "fill-warning", dot: "bg-warning" },
  { key: "server_error", label: v.serverError, fill: "fill-destructive", dot: "bg-destructive" },
] as const

const CONFIG = { total: { label: t.logs.summary.requests } } satisfies ChartConfig
// Fixed here, so Recharts never sees a new object between renders.
const MARGIN = { top: 4, right: 0, bottom: 0, left: 0 }
const NO_CARD = () => null

type Span = { first: number; last: number }
type Plot = { x: number; width: number }

const spanOf = (a: number, b: number): Span => ({ first: Math.min(a, b), last: Math.max(a, b) })

function isBar(value: unknown): value is LogBar {
  return typeof value === "object" && value !== null && "start" in value
}

function clock(ms: number) {
  return new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false })
}

function day(ms: number) {
  const date = new Date(ms)
  return `${date.getMonth() + 1}/${date.getDate()}`
}

/** "12/10 08:00 – 08:30", or the day alone for a bar of one day. */
function spanText(from: number, to: number) {
  const whole = (ms: number) => new Date(ms).getHours() === 0 && new Date(ms).getMinutes() === 0
  if (whole(from) && whole(to)) {
    const last = day(to - 1)
    return day(from) === last ? last : `${day(from)} – ${last}`
  }
  const end = day(from) === day(to) ? clock(to) : `${day(to)} ${clock(to)}`
  return `${day(from)} ${clock(from)} – ${end}`
}

/** One bar. It reads the pointed-at bar itself, so a hover never redraws the chart. */
function BarGlyph({ x, y, width, height, index, payload, focus }: BarShapeProps & { focus: Span | null }) {
  const active = useActiveTooltipLabel()
  if (!isBar(payload) || width <= 0 || height <= 0) return null
  const dim =
    active !== undefined && active !== null
      ? String(active) !== String(payload.start)
      : focus !== null && (index < focus.first || index > focus.last)
  const scale = height / barTotal(payload)
  let top = y + height
  return (
    <g className={cn("transition-opacity duration-150", dim && "opacity-30")}>
      {OUTCOMES.map((outcome) => {
        if (payload[outcome.key] === 0) return null
        // A lone failure among thousands of requests still has to be seen.
        const size = outcome.key === "success" ? payload[outcome.key] * scale : Math.max(2, payload[outcome.key] * scale)
        top -= size
        return <rect key={outcome.key} x={x} y={top} width={width} height={size} className={outcome.fill} />
      })}
    </g>
  )
}

/** Hands the pointed-at bar to the readout above. */
function ActiveReporter({ onChange }: { onChange: (label: string | null) => void }) {
  const label = useActiveTooltipLabel()
  useEffect(() => {
    onChange(label === undefined || label === null ? null : String(label))
  }, [label, onChange])
  return null
}

/** Where the bars are drawn, so a pointer maps to a bar, empty ones included. */
function PlotReporter({ target }: { target: RefObject<Plot | null> }) {
  const plot = usePlotArea()
  const x = plot?.x
  const width = plot?.width
  useEffect(() => {
    target.current = x === undefined || width === undefined ? null : { x, width }
  }, [x, width, target])
  return null
}

const VolumePlot = memo(function VolumePlot({
  bars,
  focus,
  plotRef,
  onActiveChange,
}: {
  bars: LogBar[]
  focus: Span | null
  plotRef: RefObject<Plot | null>
  onActiveChange: (label: string | null) => void
}) {
  const long = bars.length > 0 && bars[bars.length - 1].end - bars[0].start > 2 * DAY
  // Bars shorter than a day would repeat their date, so each day is labelled once.
  const midnights = long ? bars.map((bar) => bar.start).filter((ms) => new Date(ms).getHours() === 0) : undefined
  return (
    <ChartContainer config={CONFIG} className="aspect-auto h-28 w-full [&_.recharts-surface]:cursor-pointer">
      <BarChart accessibilityLayer data={bars} margin={MARGIN} aria-label={v.title} desc={v.keyboard} barCategoryGap="20%">
        <CartesianGrid vertical={false} strokeDasharray="3 3" />
        <XAxis
          dataKey="start"
          tickLine={false}
          axisLine={false}
          tickMargin={8}
          minTickGap={40}
          ticks={midnights}
          tickFormatter={(value: number) => (long ? day(value) : clock(value))}
        />
        <YAxis
          width={40}
          axisLine={false}
          tickLine={false}
          tickMargin={6}
          tickCount={3}
          allowDecimals={false}
          tickFormatter={formatCompact}
        />
        <ChartTooltip cursor={false} isAnimationActive={false} content={NO_CARD} />
        <ActiveReporter onChange={onActiveChange} />
        <PlotReporter target={plotRef} />
        <Bar
          dataKey={barTotal}
          maxBarSize={24}
          isAnimationActive={false}
          shape={(props: BarShapeProps) => <BarGlyph {...props} focus={focus} />}
        />
      </BarChart>
    </ChartContainer>
  )
})

export function LogVolume({
  histogram,
  zoom,
  onZoomChange,
}: {
  histogram: LogHistogram | undefined
  zoom: TimeWindow | null
  onZoomChange: (zoom: TimeWindow | null) => void
}) {
  const bars = useMemo(() => (histogram ? logBars(histogram) : []), [histogram])
  const [draft, setDraft] = useState<Span | null>(null)
  const [activeLabel, setActiveLabel] = useState<string | null>(null)
  const anchor = useRef<number | null>(null)
  const plotRef = useRef<Plot | null>(null)
  const dragging = draft !== null

  const cancelDrag = useCallback(() => {
    anchor.current = null
    setDraft(null)
  }, [])

  // A drag leaves the focus where it was, so Escape is heard page-wide.
  useEffect(() => {
    if (!dragging) return
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.key === "Escape") cancelDrag()
    }
    document.addEventListener("keydown", onKey)
    return () => document.removeEventListener("keydown", onKey)
  }, [dragging, cancelDrag])

  const selected = useMemo(() => {
    if (!zoom) return null
    const inside = bars.flatMap((bar, index) => (bar.start < zoom.to && bar.end > zoom.from ? [index] : []))
    return inside.length > 0 ? spanOf(inside[0], inside[inside.length - 1]) : null
  }, [bars, zoom])

  const activeIndex = activeLabel === null ? -1 : bars.findIndex((bar) => String(bar.start) === activeLabel)
  // While dragging, the readout adds up the span being drawn.
  const read = draft ?? (activeIndex >= 0 ? spanOf(activeIndex, activeIndex) : selected)
  const shown = read ? bars.slice(read.first, read.last + 1) : bars

  /** Picking the one picked bar again clears it; a drag never does. */
  function select(span: Span, toggle: boolean) {
    const from = bars[span.first]
    const to = bars[span.last]
    if (!from || !to) return
    const same = zoom?.from === from.start && zoom.to === to.end
    onZoomChange(same && toggle ? null : { from: from.start, to: to.end })
  }

  function indexAt(event: PointerEvent<HTMLDivElement>) {
    const plot = plotRef.current
    if (!plot || plot.width <= 0 || bars.length === 0) return -1
    const offset = event.clientX - event.currentTarget.getBoundingClientRect().left - plot.x
    return Math.min(bars.length - 1, Math.max(0, Math.floor((offset / plot.width) * bars.length)))
  }

  function onPointerDown(event: PointerEvent<HTMLDivElement>) {
    if (event.button !== 0) return
    const index = indexAt(event)
    if (index < 0) return
    // Captured, so a drag that leaves the chart still ends here.
    event.currentTarget.setPointerCapture(event.pointerId)
    anchor.current = index
    setDraft(spanOf(index, index))
  }

  function onPointerMove(event: PointerEvent<HTMLDivElement>) {
    const start = anchor.current
    if (start === null) return
    const next = spanOf(start, indexAt(event))
    setDraft((now) => (now?.first === next.first && now.last === next.last ? now : next))
  }

  function onPointerUp(event: PointerEvent<HTMLDivElement>) {
    const start = anchor.current
    if (start === null) return
    const index = indexAt(event)
    cancelDrag()
    select(spanOf(start, index), index === start)
  }

  // Capture phase: Recharts drops its keyboard focus on Enter.
  function onKeyDownCapture(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key === "Escape" && zoom && !dragging) {
      event.preventDefault()
      onZoomChange(null)
    } else if ((event.key === "Enter" || event.key === " ") && activeIndex >= 0) {
      event.preventDefault()
      event.stopPropagation()
      select(spanOf(activeIndex, activeIndex), true)
    }
  }

  if (!histogram) return <Skeleton className="m-3 h-36" />
  if (bars.length === 0) return null

  return (
    <section
      aria-label={v.title}
      data-testid="log-volume"
      className="flex min-w-0 flex-col gap-2 px-(--frame-panel-header-px) py-3"
    >
      {/* A fixed height, so the bars never move under the pointer. */}
      <div className="flex min-h-7 flex-wrap items-center gap-x-4 gap-y-1 text-xs tabular-nums">
        <span
          className={cn(read ? "text-foreground" : "text-muted-foreground")}
          title={read ? `${formatDateTime(new Date(shown[0].start).toISOString())}` : undefined}
        >
          {spanText(shown[0].start, shown[shown.length - 1].end)}
        </span>
        {OUTCOMES.map((outcome) => (
          <span key={outcome.key} className="flex items-center gap-1.5">
            <span aria-hidden="true" className={cn("size-2 rounded-xs", outcome.dot)} />
            <span className="text-muted-foreground">{outcome.label}</span>
            {formatNumber(shown.reduce((sum, bar) => sum + bar[outcome.key], 0))}
          </span>
        ))}
        {zoom ? (
          <Button type="button" variant="outline" size="sm" className="ms-auto" onClick={() => onZoomChange(null)}>
            <XIcon data-icon="inline-start" aria-hidden="true" />
            {v.reset}
          </Button>
        ) : null}
      </div>
      <div
        onKeyDownCapture={onKeyDownCapture}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={cancelDrag}
        onLostPointerCapture={cancelDrag}
        className="has-[.recharts-surface:focus-visible]:ring-ring/50 relative min-w-0 touch-pan-y rounded-sm select-none has-[.recharts-surface:focus-visible]:ring-3 [&_.recharts-surface]:outline-hidden"
      >
        <VolumePlot bars={bars} focus={draft ?? selected} plotRef={plotRef} onActiveChange={setActiveLabel} />
      </div>
    </section>
  )
}
