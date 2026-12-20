// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Load test of a model: how many requests it serves at once within a latency target.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import type { ColumnDef } from "@tanstack/react-table"
import { CopyIcon, GaugeIcon, SquareIcon } from "lucide-react"
import { useState } from "react"
import { CartesianGrid, Line, LineChart, ReferenceLine, XAxis, YAxis } from "recharts"
import { toast } from "sonner"

import { RegionError } from "@/components/region-error"
import { Badge, type BadgeProps } from "@/components/reui/badge"
import type { DataGridFeatures } from "@/components/reui/data-grid/data-grid"
import { Button } from "@/components/ui/button"
import { ChartContainer, ChartTooltip, ChartTooltipContent } from "@/components/ui/chart"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, queryKeys, type Benchmark, type BenchmarkConfig, type BenchmarkLevel, type Model } from "@/lib/api"
import { formatDateTime, formatMs, formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

import { DetailTable, Fact, header, numberCell, Section } from "../detail/detail-parts"
import { valueTicks } from "../overview/metric-trend"
import { BenchmarkDialog } from "./benchmark-dialog"

const s = t.models.benchmark

const STATUS_VARIANT: Record<Benchmark["status"], BadgeProps["variant"]> = {
  running: "info-light",
  done: "success-light",
  stopped: "secondary",
  failed: "destructive-light",
  interrupted: "secondary",
}

const text = (value: string) => <span className="text-sm tabular-nums">{value}</span>
const cell = <Skeleton className="h-4 w-12" />

const isRate = (run: Benchmark) => run.config.mode === "rate"
const formatRate = (v: number) => `${formatNumber(v)} req/s`

const concurrencyColumn: ColumnDef<DataGridFeatures, BenchmarkLevel> = {
  id: "concurrency",
  header: header(s.concurrency),
  cell: ({ row }) => numberCell(row.original.concurrency),
  size: 90,
  meta: { skeleton: cell },
}

/** Rate mode: the rate first, then the peak concurrency it caused. */
const rateColumns: ColumnDef<DataGridFeatures, BenchmarkLevel>[] = [
  {
    id: "rate",
    header: header(s.rate),
    cell: ({ row }) => text(formatRate(row.original.rate ?? 0)),
    size: 120,
    meta: { skeleton: cell },
  },
  { ...concurrencyColumn, header: header(s.peak), size: 100 },
]

const skippedColumn: ColumnDef<DataGridFeatures, BenchmarkLevel> = {
  id: "skipped",
  header: header(s.skipped),
  cell: ({ row }) => numberCell(row.original.skipped ?? 0),
  size: 80,
  meta: { skeleton: cell },
}

const columns: ColumnDef<DataGridFeatures, BenchmarkLevel>[] = [
  {
    id: "target",
    header: header(s.target),
    cell: ({ row }) => (
      <Badge variant={row.original.passed ? "success-light" : "warning-light"}>{row.original.passed ? s.met : s.missed}</Badge>
    ),
    size: 90,
    meta: { skeleton: cell },
  },
  {
    id: "tps",
    header: header(s.throughput),
    cell: ({ row }) => text(formatNumber(Math.round(row.original.output_tps))),
    size: 150,
    meta: { skeleton: cell },
  },
  {
    id: "ttft",
    header: header(s.ttft),
    cell: ({ row }) => text(`${formatMs(row.original.ttft_p50_ms)} / ${formatMs(row.original.ttft_p95_ms)}`),
    size: 170,
    meta: { skeleton: cell },
  },
  {
    id: "speed",
    header: header(s.speed),
    cell: ({ row }) => text(`${row.original.speed_p50} / ${row.original.speed_p5}`),
    size: 170,
    meta: { skeleton: cell },
  },
  {
    id: "requests",
    header: header(t.detail.columns.requests),
    cell: ({ row }) => numberCell(row.original.requests),
    size: 90,
    meta: { skeleton: cell },
  },
  {
    id: "errors",
    header: header(t.detail.columns.errors),
    cell: ({ row }) => (
      <span className={`text-sm tabular-nums ${row.original.errors > 0 ? "text-destructive" : ""}`} title={row.original.error}>
        {formatNumber(row.original.errors)}
      </span>
    ),
    size: 80,
    meta: { skeleton: cell },
  },
]
const concurrencyColumns = [concurrencyColumn, ...columns]
const rateModeColumns = [...rateColumns, ...columns, skippedColumn]

/** One measure by concurrency or rate (log scale, as the steps usually double), with the target as a dashed line. */
function LevelChart({
  title,
  levels,
  field,
  format,
  target,
  rate = false,
}: {
  title: string
  levels: BenchmarkLevel[]
  field: "output_tps" | "ttft_p95_ms"
  format: (v: number) => string
  target?: number
  rate?: boolean
}) {
  const x = rate ? "rate" : "concurrency"
  const xLabel = rate ? s.rate : s.concurrency
  const steps = levels.map((l) => (rate ? (l.rate ?? 0) : l.concurrency))
  const ticks = valueTicks(Math.max(target ?? 0, ...levels.map((l) => l[field])), true)
  return (
    <figure className="flex min-w-0 flex-col gap-3">
      <figcaption className="text-sm font-medium">{title}</figcaption>
      <ChartContainer config={{ [field]: { label: title, color: "var(--primary)" } }} className="aspect-auto h-52 w-full min-w-0">
        <LineChart accessibilityLayer data={levels} margin={{ top: 16, right: 16, bottom: 0, left: 0 }}>
          <CartesianGrid vertical={false} />
          <XAxis
            dataKey={x}
            type="number"
            scale="log"
            domain={[steps[0], steps[steps.length - 1]]}
            ticks={rate ? steps : steps.filter((n) => Number.isInteger(Math.log2(n)) || n === steps[steps.length - 1])}
            tickLine={false}
            axisLine={false}
            tickMargin={8}
            height={44}
            label={{ value: rate ? `${xLabel} (req/s)` : xLabel, position: "insideBottom", fontSize: 12, fill: "var(--muted-foreground)" }}
          />
          <YAxis
            width={60}
            tickFormatter={format}
            tickLine={false}
            axisLine={false}
            ticks={ticks}
            domain={[0, ticks[ticks.length - 1]]}
          />
          {target ? (
            <ReferenceLine
              y={target}
              stroke="var(--muted-foreground)"
              strokeDasharray="4 4"
              label={{ value: `${s.target} ${format(target)}`, position: "insideBottomLeft", fontSize: 12, fill: "var(--muted-foreground)" }}
            />
          ) : null}
          <ChartTooltip
            isAnimationActive={false}
            content={
              <ChartTooltipContent
                labelFormatter={(_, payload) => {
                  const level = payload?.[0]?.payload as BenchmarkLevel | undefined
                  if (!level) return xLabel
                  return rate ? `${xLabel} ${formatRate(level.rate ?? 0)}` : `${xLabel} ${level.concurrency}`
                }}
                formatter={(value) => <span className="font-medium tabular-nums">{format(Number(value))}</span>}
              />
            }
          />
          <Line
            dataKey={field}
            type="linear"
            stroke={`var(--color-${field})`}
            strokeWidth={2}
            dot={{ r: 4, fill: `var(--color-${field})`, stroke: "var(--card)", strokeWidth: 2 }}
            isAnimationActive={false}
          />
        </LineChart>
      </ChartContainer>
    </figure>
  )
}

function Result({ run, model }: { run: Benchmark; model: Model }) {
  const queryClient = useQueryClient()
  const apply = useMutation({
    mutationFn: () => api.models.update(model.id, { max_concurrency: run.best }),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.models })
      toast.success(s.applied(run.best))
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })
  const c = run.config
  const rate = isRate(run)
  // A step in which no request succeeded has nothing to plot.
  const plotted = run.levels.filter((l) => l.requests > l.errors)
  return (
    <div className="flex flex-col gap-6 p-(--frame-panel-px)" data-testid="benchmark-result" data-status={run.status}>
      <dl className="grid grid-cols-2 gap-4 @2xl:grid-cols-4">
        <Fact label={rate ? s.bestRate : s.best}>
          {run.status === "running" ? (
            <span className="flex items-center gap-2">
              <Spinner className="size-4" />
              {s.progress(run.levels.length)}
            </span>
          ) : rate ? (
            <span className="text-2xl leading-none font-semibold tabular-nums" data-testid="benchmark-best-rate">
              {run.best_rate ? formatRate(run.best_rate) : "-"}
            </span>
          ) : (
            <span className="flex flex-wrap items-center gap-2">
              <span className="text-2xl leading-none font-semibold tabular-nums">{run.best || "-"}</span>
              {run.best > 0 && model.max_concurrency !== run.best ? (
                <Button type="button" size="sm" variant="outline" disabled={apply.isPending} onClick={() => apply.mutate()} data-testid="benchmark-apply">
                  {s.apply}
                </Button>
              ) : null}
            </span>
          )}
        </Fact>
        <Fact label={s.target}>
          <span className="tabular-nums">{s.targetValue(formatMs(c.max_ttft_ms), c.min_speed)}</span>
        </Fact>
        <Fact label={s.load}>
          <span className="tabular-nums">
            {c.dataset_id
              ? s.loadDataset(c.dataset_name ?? "", formatNumber(c.output_tokens))
              : s.loadValue(formatNumber(c.input_tokens), formatNumber(c.output_tokens))}
          </span>
        </Fact>
        <Fact label={t.detail.upstreams}>{numberCell(run.upstreams)}</Fact>
      </dl>
      {run.error ? <p className="text-destructive text-sm break-words">{run.error}</p> : null}
      {plotted.length > 1 ? (
        <div className="grid gap-6 @3xl:grid-cols-2">
          <LevelChart title={s.throughput} levels={plotted} field="output_tps" format={(v) => formatNumber(Math.round(v))} rate={rate} />
          <LevelChart title={s.ttftP95} levels={plotted} field="ttft_p95_ms" format={formatMs} target={c.max_ttft_ms} rate={rate} />
        </div>
      ) : null}
    </div>
  )
}

export function BenchmarkSection({ model }: { model: Model }) {
  const queryClient = useQueryClient()
  const [open, setOpen] = useState(false)
  const [initial, setInitial] = useState<BenchmarkConfig | undefined>()
  const [picked, setPicked] = useState<string | null>(null)
  const key = queryKeys.benchmarks(model.id)
  const runs = useQuery({
    queryKey: key,
    queryFn: () => api.models.benchmarks(model.id),
    refetchInterval: (q) => (q.state.data?.items[0]?.status === "running" ? 3_000 : false),
  })
  const items = runs.data?.items ?? []
  const running = items[0]?.status === "running" ? items[0] : null
  const shown = items.find((r) => r.id === picked) ?? items[0]
  const stop = useMutation({
    mutationFn: (id: string) => api.models.stopBenchmark(id),
    onSuccess: () => toast.success(s.stopping),
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: key }),
  })
  const options = items.map((r) => ({ value: r.id, label: formatDateTime(r.created_at) }))

  return (
    <Section
      title={s.title}
      flush
      className="w-full min-w-0"
      actions={
        <div className="flex shrink-0 items-center gap-2">
          {shown ? <Badge variant={STATUS_VARIANT[shown.status]}>{s.status[shown.status]}</Badge> : null}
          {items.length > 1 ? (
            <Select value={shown?.id} onValueChange={(v) => setPicked(v as string)} items={options}>
              <SelectTrigger size="sm" className="hidden w-fit sm:flex" aria-label={s.history}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false} align="end">
                {options.map((o) => (
                  <SelectItem key={o.value} value={o.value}>
                    {o.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          ) : null}
          {running ? (
            <Button type="button" size="sm" variant="outline" disabled={stop.isPending} onClick={() => stop.mutate(running.id)} data-testid="benchmark-stop">
              <SquareIcon data-icon="inline-start" aria-hidden="true" />
              {t.deployments.stop}
            </Button>
          ) : (
            <>
              {shown ? (
                <Button
                  type="button"
                  size="icon-sm"
                  variant="outline"
                  aria-label={s.clone}
                  title={s.clone}
                  onClick={() => {
                    setInitial(shown.config)
                    setOpen(true)
                  }}
                  data-testid="benchmark-clone"
                >
                  <CopyIcon aria-hidden="true" />
                </Button>
              ) : null}
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={() => {
                  setInitial(undefined)
                  setOpen(true)
                }}
                data-testid="benchmark-open"
              >
                <GaugeIcon data-icon="inline-start" aria-hidden="true" />
                {s.start}
              </Button>
            </>
          )}
        </div>
      }
    >
      {runs.isError ? (
        <RegionError error={runs.error} onRetry={() => runs.refetch()} />
      ) : runs.isPending ? (
        <Skeleton className="m-4 h-24" />
      ) : shown ? (
        <div className="@container">
          <Result run={shown} model={model} />
          {shown.levels.length > 0 ? (
            <div className="border-t">
              <DetailTable
                columns={isRate(shown) ? rateModeColumns : concurrencyColumns}
                rows={shown.levels}
                getRowId={(l) => String(isRate(shown) ? l.rate : l.concurrency)}
              />
            </div>
          ) : null}
        </div>
      ) : (
        <p className="text-muted-foreground p-4 text-sm">{s.empty}</p>
      )}
      <BenchmarkDialog
        open={open}
        onOpenChange={setOpen}
        model={model}
        initial={initial}
        onStarted={() => {
          setPicked(null)
          void queryClient.invalidateQueries({ queryKey: key })
        }}
      />
    </Section>
  )
}
