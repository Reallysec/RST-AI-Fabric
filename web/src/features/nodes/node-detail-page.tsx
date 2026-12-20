// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link, useParams } from "@tanstack/react-router"
import type { ColumnDef } from "@tanstack/react-table"
import {
  ActivityIcon,
  GaugeIcon,
  MemoryStickIcon,
  PencilIcon,
  RefreshCwIcon,
  TriangleAlertIcon,
  ZapIcon,
} from "lucide-react"
import { useMemo, useState } from "react"
import { CartesianGrid, Line, LineChart, XAxis, YAxis } from "recharts"
import { toast } from "sonner"

import { Meter } from "@/components/meter"
import { PageHeader } from "@/components/page-header"
import { RegionError } from "@/components/region-error"
import { SegmentedControl } from "@/components/segmented-control"
import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/reui/alert"
import { Badge, type BadgeProps } from "@/components/reui/badge"
import type { DataGridFeatures } from "@/components/reui/data-grid/data-grid"
import { Button } from "@/components/ui/button"
import { ChartContainer, ChartTooltip, type ChartConfig } from "@/components/ui/chart"
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { FieldError } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import {
  ApiError,
  api,
  queryKeys,
  type Deployment,
  type DeploymentStatus,
  type FabricNode,
  type NodeDetail,
  type NodeRange,
} from "@/lib/api"
import { formatMiB, formatMs, formatNumber, formatRelative } from "@/lib/format"
import { t } from "@/lib/strings"

import { DetailTable, Fact, header, numberCell, Section } from "../detail/detail-parts"
import { UpstreamStatus } from "../models/models-page"
import { MetricCardsSkeleton, MetricGrid, type Metric } from "../overview/metric-cards"
import { AgentVersion } from "./agent-version"
import { ClusterSections, clusterMetrics } from "./cluster-panel"
import { gpuText, labelsToText, parseLabels } from "./deployment-args"
import { formatWatts, gpuNames, GpuPanel } from "./gpu-panel"
import { ModelFilesSection } from "./model-files-panel"

const d = t.nodeDetail
const GRID = "grid grid-cols-1 items-stretch gap-6 sm:grid-cols-2 xl:grid-cols-4"

const RANGES: { value: NodeRange; label: string }[] = [
  { value: "1h", label: d.range["1h"] },
  { value: "24h", label: d.range["24h"] },
  { value: "7d", label: d.range["7d"] },
]

// One color per GPU, cycling after eight.
const GPU_COLORS = [
  "var(--color-blue-600)",
  "var(--color-emerald-500)",
  "var(--color-orange-500)",
  "var(--color-violet-500)",
  "var(--color-pink-500)",
  "var(--color-cyan-500)",
  "var(--color-amber-500)",
  "var(--color-red-500)",
]
const gpuColor = (i: number) => GPU_COLORS[i % GPU_COLORS.length]

function formatBytes(bytes: number) {
  const gb = bytes / 1e9
  if (gb >= 1000) return `${(gb / 1000).toFixed(1)} TB`
  return `${gb >= 100 ? Math.round(gb) : gb.toFixed(1)} GB`
}

function pct(used: number, total: number) {
  return total > 0 ? `${Math.round((used / total) * 100)}%` : "-"
}

function tickFormatter(range: NodeRange) {
  return (value: string) => {
    const dt = new Date(value)
    if (Number.isNaN(dt.getTime())) return value
    const hm = `${String(dt.getHours()).padStart(2, "0")}:${String(dt.getMinutes()).padStart(2, "0")}`
    return range === "7d" ? `${dt.getMonth() + 1}/${dt.getDate()}` : hm
  }
}

function tooltipTime(value: string) {
  const dt = new Date(value)
  if (Number.isNaN(dt.getTime())) return value
  return `${dt.getMonth() + 1}/${dt.getDate()} ${String(dt.getHours()).padStart(2, "0")}:${String(dt.getMinutes()).padStart(2, "0")}`
}

// ---------- summary cards ----------

function summaryMetrics(n: FabricNode, traffic: NodeDetail["traffic"]): Metric[] {
  // What an offline node last sent is not its current state.
  const gpus = n.online ? (n.info.gpus ?? []) : []
  const memUsed = gpus.reduce((s, g) => s + g.memory_used_mib, 0)
  const memTotal = gpus.reduce((s, g) => s + g.memory_total_mib, 0)
  const power = gpus.reduce((s, g) => s + g.power_w, 0)
  const limit = gpus.reduce((s, g) => s + (g.power_limit_w ?? 0), 0)
  const avgUtil = gpus.length ? gpus.reduce((s, g) => s + g.utilization, 0) / gpus.length : 0
  const busy = gpus.filter((g) => g.utilization >= 5 || (g.processes?.length ?? 0) > 0).length
  return [
    {
      title: d.cards.util,
      value: gpus.length ? `${Math.round(avgUtil)}%` : "-",
      description: gpus.length ? d.cards.utilHint(formatNumber(busy), formatNumber(gpus.length)) : undefined,
      icon: <GaugeIcon aria-hidden="true" />,
    },
    {
      title: d.cards.mem,
      value: memTotal ? `${formatMiB(memUsed)} / ${formatMiB(memTotal)}` : "-",
      description: memTotal ? d.cards.memHint(pct(memUsed, memTotal)) : undefined,
      icon: <MemoryStickIcon aria-hidden="true" />,
    },
    {
      title: d.cards.power,
      value: gpus.length ? formatWatts(power) : "-",
      description: limit ? d.cards.powerHint(formatWatts(limit)) : undefined,
      icon: <ZapIcon aria-hidden="true" />,
    },
    {
      title: d.cards.traffic,
      value: formatNumber(traffic.requests),
      description: d.cards.trafficHint(
        formatNumber(traffic.errors),
        traffic.requests ? formatMs(traffic.avg_latency_ms) : "-"
      ),
      icon: <ActivityIcon aria-hidden="true" />,
    },
  ]
}

// ---------- GPU trend chart ----------

type GpuMetric = "utilization" | "memory_used_mib" | "temperature_c" | "power_w"

const METRIC_TABS: { value: GpuMetric; label: string }[] = [
  { value: "utilization", label: d.chart.util },
  { value: "memory_used_mib", label: d.chart.mem },
  { value: "temperature_c", label: d.chart.temp },
  { value: "power_w", label: d.chart.power },
]

function formatMetric(metric: GpuMetric, v: number) {
  switch (metric) {
    case "utilization":
      return `${Math.round(v)}%`
    case "memory_used_mib":
      return formatMiB(v)
    case "temperature_c":
      return `${Math.round(v)}°C`
    case "power_w":
      return formatWatts(v)
  }
}

type ChartRow = { bucket: string } & Record<string, number | null | string>

function ChartTooltipBox({
  active,
  payload,
  label,
  format,
}: {
  active?: boolean
  payload?: { dataKey: string; value: number | null; color?: string; name?: string }[]
  label?: string
  format: (key: string, v: number) => string
}) {
  const items = (payload ?? []).filter((p) => p.value != null)
  if (!active || !items.length) return null
  return (
    <div className="bg-popover text-popover-foreground flex min-w-[150px] flex-col gap-1.5 border p-3 shadow-lg">
      {label ? <div className="text-muted-foreground text-xs">{tooltipTime(label)}</div> : null}
      {items.map((item) => (
        <div key={item.dataKey} className="flex items-center justify-between gap-4">
          <span className="text-muted-foreground flex items-center gap-1.5 text-xs">
            <span className="size-2 rounded-full" style={{ backgroundColor: item.color }} />
            {item.name}
          </span>
          <span className="text-sm font-semibold tabular-nums">{format(item.dataKey, item.value as number)}</span>
        </div>
      ))}
    </div>
  )
}

function GpuTrendChart({
  detail,
  range,
  isLoading,
}: {
  detail: NodeDetail | undefined
  range: NodeRange
  isLoading: boolean
}) {
  const [metric, setMetric] = useState<GpuMetric>("utilization")
  const [hidden, setHidden] = useState<Set<number>>(new Set())

  const { rows, indexes } = useMemo(() => {
    const idx = new Set<number>()
    for (const g of detail?.node.info.gpus ?? []) idx.add(g.index)
    for (const p of detail?.metrics ?? []) for (const g of p.gpus) idx.add(g.index)
    const indexes = [...idx].sort((a, b) => a - b)
    const rows: ChartRow[] = (detail?.metrics ?? []).map((p) => {
      const row: ChartRow = { bucket: p.bucket }
      for (const i of indexes) row[`g${i}`] = null
      for (const g of p.gpus) row[`g${g.index}`] = g[metric]
      return row
    })
    return { rows, indexes }
  }, [detail, metric])

  const hasData = detail?.metrics.some((p) => p.gpus.length > 0) ?? false
  const memMax = Math.max(0, ...(detail?.node.info.gpus ?? []).map((g) => g.memory_total_mib))
  const config = Object.fromEntries(
    indexes.map((i) => [`g${i}`, { label: d.chart.gpu(i), color: gpuColor(i) }])
  ) satisfies ChartConfig

  const toggle = (i: number) =>
    setHidden((prev) => {
      const next = new Set(prev)
      if (next.has(i)) next.delete(i)
      else next.add(i)
      return next
    })

  return (
    <Section
      title={d.chart.title}
      className="w-full min-w-0"
      actions={
        <SegmentedControl
          value={metric}
          onValueChange={setMetric}
          options={METRIC_TABS}
          ariaLabel={d.chart.metric}
          size="sm"
          testId="gpu-chart-metric"
        />
      }
    >
      {isLoading ? (
        <Skeleton className="h-[280px] w-full" />
      ) : !hasData ? (
        <p className="text-muted-foreground py-16 text-center text-sm">{d.chart.empty}</p>
      ) : (
        <div className="flex flex-col gap-4">
          <ChartContainer config={config} className="-ms-4 h-[280px] w-full">
            <LineChart data={rows} margin={{ top: 5, right: 5, left: 5, bottom: 5 }}>
              <CartesianGrid strokeDasharray="4 8" vertical={false} stroke="var(--border)" />
              <XAxis
                dataKey="bucket"
                axisLine={false}
                tickLine={false}
                tick={{ fontSize: 12 }}
                tickMargin={10}
                minTickGap={32}
                tickFormatter={tickFormatter(range)}
              />
              <YAxis
                axisLine={false}
                tickLine={false}
                tick={{ fontSize: 12 }}
                tickMargin={10}
                width={56}
                domain={
                  metric === "utilization" ? [0, 100] : metric === "memory_used_mib" && memMax ? [0, memMax] : [0, "auto"]
                }
                tickFormatter={(v: number) => formatMetric(metric, v)}
              />
              <ChartTooltip
                content={<ChartTooltipBox format={(_, v) => formatMetric(metric, v)} />}
              />
              {indexes.map((i) => (
                <Line
                  key={i}
                  dataKey={`g${i}`}
                  name={d.chart.gpu(i)}
                  type="monotone"
                  stroke={gpuColor(i)}
                  strokeWidth={2}
                  dot={false}
                  hide={hidden.has(i)}
                  connectNulls={false}
                  isAnimationActive={false}
                />
              ))}
            </LineChart>
          </ChartContainer>
          {indexes.length > 1 ? (
            <div className="flex flex-wrap items-center justify-center gap-2" title={d.chart.toggleHint}>
              {indexes.map((i) => (
                <button
                  key={i}
                  type="button"
                  aria-pressed={!hidden.has(i)}
                  onClick={() => toggle(i)}
                  className="hover:bg-muted flex items-center gap-2 rounded-md px-2 py-1 transition-colors aria-[pressed=false]:opacity-40"
                >
                  <span className="size-2 rounded-full" style={{ backgroundColor: gpuColor(i) }} />
                  <span className="text-muted-foreground text-xs font-medium">{d.chart.gpu(i)}</span>
                </button>
              ))}
            </div>
          ) : null}
        </div>
      )}
    </Section>
  )
}

const hostConfig = {
  load: { label: d.hostChart.load, color: "var(--color-blue-600)" },
  mem: { label: d.hostChart.mem, color: "var(--color-violet-500)" },
} satisfies ChartConfig

function HostChart({ detail, range }: { detail: NodeDetail; range: NodeRange }) {
  const memTotal = detail.node.info.mem_total_mib
  const rows = detail.metrics.map((p) => ({
    bucket: p.bucket,
    load: p.load1,
    mem: p.mem_used_mib != null && memTotal ? (p.mem_used_mib / memTotal) * 100 : null,
  }))
  if (!rows.some((r) => r.load != null && (r.load > 0 || (r.mem ?? 0) > 0))) return null
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <span className="text-muted-foreground text-xs">{d.hostChart.title}</span>
        <div className="flex items-center gap-4">
          {Object.values(hostConfig).map((c) => (
            <span key={c.label} className="text-muted-foreground flex items-center gap-1.5 text-xs">
              <span className="size-2 rounded-full" style={{ backgroundColor: c.color }} />
              {c.label}
            </span>
          ))}
        </div>
      </div>
      <ChartContainer config={hostConfig} className="-ms-4 h-[160px] w-full">
        <LineChart data={rows} margin={{ top: 5, right: 5, left: 5, bottom: 5 }}>
          <CartesianGrid strokeDasharray="4 8" vertical={false} stroke="var(--border)" />
          <XAxis
            dataKey="bucket"
            axisLine={false}
            tickLine={false}
            tick={{ fontSize: 12 }}
            tickMargin={8}
            minTickGap={32}
            tickFormatter={tickFormatter(range)}
          />
          <YAxis yAxisId="load" axisLine={false} tickLine={false} tick={{ fontSize: 12 }} width={40} />
          <YAxis
            yAxisId="mem"
            orientation="right"
            axisLine={false}
            tickLine={false}
            tick={{ fontSize: 12 }}
            width={44}
            domain={[0, 100]}
            tickFormatter={(v: number) => `${v}%`}
          />
          <ChartTooltip
            content={
              <ChartTooltipBox
                format={(key, v) => (key === "mem" ? `${Math.round(v)}%` : v.toFixed(2))}
              />
            }
          />
          <Line yAxisId="load" dataKey="load" name={d.hostChart.load} type="monotone" stroke={hostConfig.load.color} strokeWidth={2} dot={false} isAnimationActive={false} />
          <Line yAxisId="mem" dataKey="mem" name={d.hostChart.mem} type="monotone" stroke={hostConfig.mem.color} strokeWidth={2} dot={false} isAnimationActive={false} />
        </LineChart>
      </ChartContainer>
    </div>
  )
}

// ---------- tables ----------

type Served = NodeDetail["upstreams"][number]

const servedColumns: ColumnDef<DataGridFeatures, Served>[] = [
  {
    id: "model",
    header: header(d.served.model),
    cell: ({ row }) => (
      <Link
        to="/models/$modelId"
        params={{ modelId: row.original.model_id }}
        className="text-foreground block truncate font-mono text-sm font-medium hover:underline"
      >
        {row.original.model_name}
      </Link>
    ),
    minSize: 140,
    size: 200,
  },
  {
    id: "upstream",
    header: header(d.served.upstream),
    cell: ({ row }) => (
      <span className="block truncate font-mono text-xs" title={row.original.upstream.url}>
        {row.original.upstream.url}
      </span>
    ),
    minSize: 160,
    size: 260,
  },
  { id: "status", header: header(d.served.status), cell: ({ row }) => <UpstreamStatus upstream={row.original.upstream} />, size: 100 },
  { id: "requests", header: header(d.served.requests), cell: ({ row }) => numberCell(row.original.requests), size: 90 },
  {
    id: "errors",
    header: header(d.served.errors),
    cell: ({ row }) => (
      <span className={`text-sm tabular-nums ${row.original.errors > 0 ? "text-destructive" : ""}`}>
        {formatNumber(row.original.errors)}
      </span>
    ),
    size: 80,
  },
  {
    id: "latency",
    header: header(d.served.latency),
    cell: ({ row }) => (
      <span className="text-sm tabular-nums">{row.original.requests ? formatMs(row.original.avg_latency_ms) : "-"}</span>
    ),
    size: 100,
  },
]

const STATUS_VARIANT: Record<DeploymentStatus, BadgeProps["variant"]> = {
  pending: "secondary",
  starting: "info-light",
  running: "success-light",
  stopped: "secondary",
  error: "destructive-light",
}

const deploymentColumns: ColumnDef<DataGridFeatures, Deployment>[] = [
  { id: "name", header: header(t.deployments.columns.name), cell: ({ row }) => <span className="truncate font-mono text-sm font-medium">{row.original.name}</span>, size: 160 },
  {
    id: "model",
    header: header(t.deployments.columns.model),
    cell: ({ row }) => (
      <span className="block truncate font-mono text-xs" title={row.original.model}>
        {row.original.model}
      </span>
    ),
    minSize: 160,
    size: 260,
  },
  { id: "gpus", header: header(t.deployments.columns.gpus), cell: ({ row }) => <span className="block truncate font-mono text-xs" title={gpuText(row.original)}>{gpuText(row.original)}</span>, size: 120 },
  { id: "port", header: header(t.deployments.columns.port), cell: ({ row }) => <span className="font-mono text-xs">{row.original.port}</span>, size: 80 },
  {
    id: "status",
    header: header(d.served.status),
    cell: ({ row }) => <Badge variant={STATUS_VARIANT[row.original.status]}>{t.deployments.status[row.original.status]}</Badge>,
    size: 100,
  },
]

// ---------- host / runtime facts ----------

function HostFacts({ n, detail, range }: { n: FabricNode; detail: NodeDetail; range: NodeRange }) {
  const i = n.info
  // Load, memory in use and uptime are only true while the node reports.
  const live = n.online
  const memUsed = (i.mem_total_mib ?? 0) - (i.mem_available_mib ?? 0)
  const up = i.uptime_seconds ?? 0
  return (
    <div className="flex flex-col gap-5">
      <dl className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Fact label={d.host.os}>{i.os_name || [i.os, i.arch].filter(Boolean).join(" / ") || "-"}</Fact>
        <Fact label={d.host.kernel}>{i.kernel || "-"}</Fact>
        <Fact label={d.host.cpu}>
          {i.cpu_model ? `${i.cpu_model} · ` : ""}
          {i.cpus ? t.nodes.cpusValue(i.cpus) : "-"}
        </Fact>
        <Fact label={d.host.load}>
          <span className="tabular-nums">
            {!live || (i.load5 == null && !i.load1)
              ? "-"
              : [i.load1, i.load5, i.load15].map((v) => (v != null ? v.toFixed(2) : "-")).join(" / ")}
          </span>
        </Fact>
        <Fact label={d.host.memory}>
          {i.mem_total_mib && !live ? (
            formatMiB(i.mem_total_mib)
          ) : i.mem_total_mib ? (
            <div className="flex flex-col gap-1">
              <span className="tabular-nums">
                {formatMiB(memUsed)} / {formatMiB(i.mem_total_mib)}
              </span>
              <Meter value={memUsed / i.mem_total_mib} label={d.host.memory} />
            </div>
          ) : (
            "-"
          )}
        </Fact>
        <Fact label={d.host.uptime}>
          {live && up > 0 ? d.host.uptimeValue(Math.floor(up / 86400), Math.floor((up % 86400) / 3600)) : "-"}
        </Fact>
      </dl>
      {i.disks?.length ? (
        <div className="flex flex-col gap-3">
          <span className="text-muted-foreground text-xs">{d.host.disks}</span>
          {i.disks.map((disk) => {
            const used = disk.total_bytes - disk.free_bytes
            return (
              <div key={disk.path} className="flex flex-col gap-1">
                <div className="flex items-center justify-between gap-3 text-xs">
                  <span className="truncate font-mono" title={disk.path}>
                    {disk.path}
                  </span>
                  <span className="text-muted-foreground shrink-0 tabular-nums">
                    {d.host.diskValue(formatBytes(disk.free_bytes), formatBytes(disk.total_bytes))}
                  </span>
                </div>
                <Meter value={disk.total_bytes ? used / disk.total_bytes : 0} label={disk.path} />
              </div>
            )
          })}
        </div>
      ) : null}
      <HostChart detail={detail} range={range} />
    </div>
  )
}

/** The node's labels; admins edit them in place (automatic placement can require them). */
function LabelsFact({ n, canEdit }: { n: FabricNode; canEdit: boolean }) {
  const queryClient = useQueryClient()
  const [text, setText] = useState<string | null>(null) // null = not editing
  const parsed = parseLabels(text ?? "")
  const save = useMutation({
    mutationFn: (labels: Record<string, string>) => api.nodes.setLabels(n.id, labels),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.nodes })
      setText(null)
      toast.success(t.nodes.labelsSaved)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })
  const labels = Object.entries(n.labels ?? {})
  if (text !== null)
    return (
      <Fact label={t.nodes.labels}>
        <form
          className="flex flex-col gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            if (!parsed.invalid) save.mutate(parsed.labels)
          }}
        >
          <Input
            id="node-labels"
            aria-label={t.nodes.labels}
            value={text}
            placeholder={t.nodes.labelsPlaceholder}
            className="font-mono"
            autoFocus
            onChange={(e) => setText(e.target.value)}
            aria-invalid={parsed.invalid ? true : undefined}
          />
          {parsed.invalid ? <FieldError>{t.deployments.form.envInvalid(parsed.invalid)}</FieldError> : null}
          <span className="flex gap-2">
            <Button type="submit" size="sm" disabled={save.isPending || Boolean(parsed.invalid)}>
              {t.common.save}
            </Button>
            <Button type="button" size="sm" variant="outline" onClick={() => setText(null)}>
              {t.common.cancel}
            </Button>
          </span>
        </form>
      </Fact>
    )
  return (
    <Fact label={t.nodes.labels}>
      <span className="flex flex-wrap items-center gap-1">
        {labels.length
          ? labels.map(([k, v]) => (
              <Badge key={k} variant="outline" className="font-mono">
                {k}={v}
              </Badge>
            ))
          : "-"}
        {canEdit ? (
          <Button type="button" size="icon-sm" variant="ghost" aria-label={t.common.edit} onClick={() => setText(labelsToText(n.labels))}>
            <PencilIcon aria-hidden="true" />
          </Button>
        ) : null}
      </span>
    </Fact>
  )
}

function RuntimeFacts({ n, canEdit }: { n: FabricNode; canEdit: boolean }) {
  const i = n.info
  return (
    <dl className="grid grid-cols-1 gap-4 sm:grid-cols-2">
      <Fact label={d.runtime.driver}>{i.driver_version || "-"}</Fact>
      {i.gpu_vendor === "amd" ? (
        <Fact label="ROCm">{i.rocm_version || "-"}</Fact>
      ) : (
        <Fact label={d.runtime.cuda}>{i.cuda_version || "-"}</Fact>
      )}
      <Fact label={d.runtime.agent}>
        <AgentVersion version={i.agent_version} />
      </Fact>
      <Fact label={d.runtime.manage}>
        {i.manage ? (
          <Badge variant="info-light">{t.nodes.manageOn}</Badge>
        ) : (
          <Badge variant="secondary">{t.nodes.manageOff}</Badge>
        )}
      </Fact>
      {i.manage ? (
        <>
          <Fact label={d.runtime.docker}>{i.docker || t.nodes.dockerMissing}</Fact>
          <Fact label={d.runtime.advertise}>
            <span className="font-mono">{n.address || "-"}</span>
          </Fact>
          <Fact label={d.runtime.images}>
            {(i.allowed_images ?? []).length ? (
              <span className="flex flex-wrap gap-1">
                {(i.allowed_images ?? []).map((img) => (
                  <Badge key={img} variant="outline" className="font-mono">
                    {img}
                  </Badge>
                ))}
              </span>
            ) : (
              "-"
            )}
          </Fact>
          {i.cluster ? null : <LabelsFact n={n} canEdit={canEdit} />}
        </>
      ) : null}
    </dl>
  )
}

/** Remote management or a new address the agent reports, for the admin to accept. */
function PendingApproval({ n, address }: { n: FabricNode; address: string }) {
  const queryClient = useQueryClient()
  const approve = useMutation({
    mutationFn: () => api.nodes.approve(n.id, address),
    onSuccess: () => toast.success(t.nodes.pending.approved),
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: queryKeys.nodes }),
  })
  return (
    <Alert variant="warning" data-testid="node-pending">
      <TriangleAlertIcon aria-hidden="true" />
      <AlertTitle>{n.info.manage ? t.nodes.pending.hostTitle : t.nodes.pending.manageTitle}</AlertTitle>
      <AlertDescription>
        {n.info.manage
          ? t.nodes.pending.hostDescription(n.address || "-", address || "-")
          : t.nodes.pending.manageDescription(address || "-")}
      </AlertDescription>
      <AlertAction>
        <Button type="button" size="sm" variant="outline" onClick={() => approve.mutate()} disabled={approve.isPending} data-testid="node-approve">
          {t.nodes.pending.approve}
        </Button>
      </AlertAction>
    </Alert>
  )
}

// ---------- page ----------

export function NodeDetailPage() {
  const { nodeId } = useParams({ strict: false }) as { nodeId: string }
  const [range, setRange] = useState<NodeRange>("24h")
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const isAdmin = me.data?.user.role === "admin"

  const q = useQuery({
    queryKey: queryKeys.node(nodeId, range),
    queryFn: () => api.nodes.get(nodeId, range),
    refetchInterval: 15_000,
    enabled: isAdmin,
    retry: (count, error) => !(error instanceof ApiError && error.status === 404) && count < 2,
  })
  const detail = q.data
  const n = detail?.node

  if (me.isSuccess && !isAdmin) {
    return (
      <Empty className="min-h-[60svh]">
        <EmptyHeader>
          <EmptyTitle>{t.errors.notFoundTitle}</EmptyTitle>
          <EmptyDescription>{t.errors.notFoundDescription}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  }


  if (q.error instanceof ApiError && q.error.status === 404) {
    return (
      <div className="flex w-full flex-col gap-6">
        <RegionError error={new Error(d.notFound)} />
      </div>
    )
  }

  // Agents before 1.1 do not send the extended fields.
  const oldAgent = n && n.info.gpus.length > 0 && n.info.gpus.every((g) => g.pstate == null && g.sm_clock_mhz == null)

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader
        title={n?.name ?? ""}
        badge={
          n ? (
            <span className="flex items-center gap-1.5">
              {n.online ? (
                <Badge variant="success-light">{t.nodes.online}</Badge>
              ) : (
                <Badge variant="destructive-light">{t.nodes.offline}</Badge>
              )}
            </span>
          ) : (
            <Skeleton className="h-5 w-32" />
          )
        }
        description={
          n ? (
            <span className="font-mono text-xs">
              {(n.info.cluster ? ["Kubernetes", n.info.cluster.version] : [n.hostname, n.agent_ip]).filter(Boolean).join(" · ") || "-"}
              {" · "}
              {n.last_seen_at ? t.nodes.lastSeen(formatRelative(n.last_seen_at)) : t.nodes.never}
            </span>
          ) : undefined
        }
        actions={
          <>
            <Select value={range} onValueChange={(v) => setRange(v as NodeRange)} items={RANGES}>
              <SelectTrigger size="sm" className="w-fit min-w-[140px]" aria-label={t.usage.range} data-testid="range-select">
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false} align="end">
                {RANGES.map((r) => (
                  <SelectItem key={r.value} value={r.value}>
                    {r.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button type="button" variant="outline" size="sm" onClick={() => q.refetch()} disabled={q.isFetching}>
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              {t.common.refresh}
            </Button>
          </>
        }
      />

      {q.isError ? <RegionError error={q.error} onRetry={() => q.refetch()} /> : null}

      {n?.info.error ? (
        <Alert variant="warning">
          <TriangleAlertIcon aria-hidden="true" />
          <AlertDescription>{n.info.error}</AlertDescription>
        </Alert>
      ) : null}
      {n?.info.pending ? <PendingApproval n={n} address={n.info.pending.address} /> : null}
      {oldAgent ? (
        <Alert variant="info">
          <AlertDescription>{d.oldAgent}</AlertDescription>
        </Alert>
      ) : null}

      {detail && n ? <MetricGrid metrics={n.info.cluster ? clusterMetrics(n, detail) : summaryMetrics(n, detail.traffic)} className={GRID} /> : q.isPending ? <MetricCardsSkeleton count={4} className={GRID} /> : null}

      {n?.info.cluster ? (
        <ClusterSections n={n} />
      ) : (
        <>
          <Section title={n ? gpuNames(n.info.gpus ?? []) || d.gpuTable.title : d.gpuTable.title} className="w-full min-w-0">
            {n ? <GpuPanel gpus={n.info.gpus ?? []} online={n.online} /> : <Skeleton className="h-80 w-full" />}
          </Section>

          <GpuTrendChart detail={detail} range={range} isLoading={q.isPending} />

          <div className="grid items-stretch gap-6 @4xl:grid-cols-2">
            <Section title={d.host.title}>
              {n && detail ? <HostFacts n={n} detail={detail} range={range} /> : <Skeleton className="h-40 w-full" />}
            </Section>
            <Section title={d.runtime.title}>
              {n ? <RuntimeFacts n={n} canEdit={isAdmin} /> : <Skeleton className="h-40 w-full" />}
            </Section>
          </div>

          {n?.info.manage ? <ModelFilesSection node={n} /> : null}
        </>
      )}

      <Section title={d.served.title} flush className="w-full min-w-0">
        <DetailTable
          columns={servedColumns}
          rows={detail?.upstreams}
          getRowId={(u) => `${u.model_id}:${u.upstream.id}`}
          isLoading={q.isPending}
          emptyMessage={d.served.empty}
        />
      </Section>

      {n?.info.manage || (detail?.deployments.length ?? 0) > 0 ? (
        <Section
          title={d.deployments.title}
          flush
          className="w-full min-w-0"
          actions={
            <Button variant="outline" size="sm" nativeButton={false} render={<Link to="/nodes" />}>
              {d.deployments.manage}
            </Button>
          }
        >
          <DetailTable
            columns={deploymentColumns}
            rows={detail?.deployments}
            getRowId={(x) => x.id}
            isLoading={q.isPending}
            emptyMessage={d.deployments.empty}
          />
        </Section>
      ) : null}
    </div>
  )
}
