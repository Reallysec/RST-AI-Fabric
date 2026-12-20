// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Shared pieces of the API key and model detail pages.
import { cn } from "@/lib/utils"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { useTable, type ColumnDef } from "@tanstack/react-table"
import { RefreshCwIcon, ScrollTextIcon } from "lucide-react"
import { useMemo, type ReactNode } from "react"

import { Badge } from "@/components/reui/badge"
import {
  DataGrid,
  dataGridFeatures,
  type DataGridFeatures,
} from "@/components/reui/data-grid/data-grid"
import { DataGridColumnHeader } from "@/components/reui/data-grid/data-grid-column-header"
import { DataGridScrollArea } from "@/components/reui/data-grid/data-grid-scroll-area"
import { DataGridTable } from "@/components/reui/data-grid/data-grid-table"
import {
  Frame,
  FrameDescription,
  FrameHeader,
  FramePanel,
  FrameTitle,
} from "@/components/reui/frame"
import { Button } from "@/components/ui/button"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import {
  api,
  queryKeys,
  type DetailFigures,
  type DetailSeriesPoint,
  type Log,
  type LogQuery,
  type StatsRange,
} from "@/lib/api"
import {
  displayKeyName,
  formatCompact,
  formatCost,
  formatDateTime,
  formatMs,
  formatNumber,
} from "@/lib/format"
import { dataGridLabels, t } from "@/lib/strings"

import { MetricTrend, trafficMetrics, type TrendMetric } from "../overview/metric-trend"

const RANGE_OPTIONS: { value: StatsRange; label: string }[] = [
  { value: "24h", label: t.overview.range["24h"] },
  { value: "7d", label: t.overview.range["7d"] },
  { value: "30d", label: t.overview.range["30d"] },
]

/** Time-range select + refresh, as on the overview. */
export function RangeActions({
  range,
  onRangeChange,
  onRefresh,
  refreshing,
}: {
  range: StatsRange
  onRangeChange: (range: StatsRange) => void
  onRefresh: () => void
  refreshing: boolean
}) {
  return (
    <>
      <Select
        value={range}
        onValueChange={(value) => onRangeChange(value as StatsRange)}
        items={RANGE_OPTIONS}
      >
        <SelectTrigger size="sm" className="w-fit min-w-[140px]" aria-label={t.usage.range} data-testid="range-select">
          <SelectValue />
        </SelectTrigger>
        <SelectContent alignItemWithTrigger={false} align="end">
          {RANGE_OPTIONS.map((option) => (
            <SelectItem key={option.value} value={option.value}>
              {option.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      <Button type="button" variant="outline" size="sm" onClick={onRefresh} disabled={refreshing}>
        <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
        {t.common.refresh}
      </Button>
    </>
  )
}

/** The figures and trend of a key or a model; undefined while loading. */
export function DetailMetrics({
  stats,
  hourly,
}: {
  stats: (DetailFigures & { previous?: DetailFigures }) | undefined
  hourly: boolean
}) {
  const metrics = useMemo((): TrendMetric[] | undefined => {
    if (!stats) return undefined
    const { previous } = stats
    const ttft = (series: DetailSeriesPoint[] | undefined) =>
      series?.map((point) => ({ t: point.bucket, value: point.avg_ttft_ms }))
    return [
      ...trafficMetrics(stats, previous, (point) => point.bucket),
      {
        key: "ttft",
        label: t.detail.avgTtft,
        headline: formatMs,
        lowerIsBetter: true,
        detail: t.detail.avgTtftHint,
        value: stats.totals.avg_ttft_ms || null,
        previous: previous && (previous.totals.avg_ttft_ms || null),
        points: ttft(stats.series),
        previousPoints: ttft(previous?.series),
      },
    ]
  }, [stats])
  return <MetricTrend metrics={metrics} hourly={hourly} />
}

/** A titled frame around a table or a fact list. */
export function Section({
  title,
  description,
  actions,
  flush,
  className,
  children,
}: {
  title: string
  description?: string
  actions?: ReactNode
  /** No panel padding (tables). */
  flush?: boolean
  className?: string
  children: ReactNode
}) {
  return (
    <Frame dense className={className ?? "h-full w-full min-w-0"}>
      <FrameHeader className="flex-row items-center justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-0.5">
          <FrameTitle className="text-base font-semibold">{title}</FrameTitle>
          {description ? (
            <FrameDescription className="text-xs">{description}</FrameDescription>
          ) : null}
        </div>
        {actions}
      </FrameHeader>
      <FramePanel className={flush ? "flex-1 p-0!" : "flex-1"}>{children}</FramePanel>
    </Frame>
  )
}

/** One label/value pair in a config summary. */
export function Fact({ label, children, className }: { label: string; children: ReactNode; className?: string }) {
  return (
    <div className={cn("flex min-w-0 flex-col gap-1", className)}>
      <dt className="text-muted-foreground text-xs">{label}</dt>
      <dd className="min-w-0 text-sm break-words">{children}</dd>
    </div>
  )
}

/** Compact read-only DataGrid used by every detail table. */
export function DetailTable<T extends object>({
  columns,
  rows,
  getRowId,
  isLoading,
  emptyMessage = t.overview.emptyList,
  hiddenColumns,
}: {
  columns: ColumnDef<DataGridFeatures, T>[]
  rows: T[] | undefined
  getRowId: (row: T) => string
  isLoading?: boolean
  emptyMessage?: string
  /** Columns hidden until turned on from a header's column menu (see header(title, true)). */
  hiddenColumns?: string[]
}) {
  const data = rows ?? []
  const table = useTable({
    features: dataGridFeatures,
    columns,
    data,
    getRowId,
    initialState: hiddenColumns
      ? { columnVisibility: Object.fromEntries(hiddenColumns.map((id) => [id, false])) }
      : undefined,
  })
  return (
    <DataGrid
      table={table}
      isLoading={isLoading}
      loadingMode="skeleton"
      recordCount={data.length}
      emptyMessage={emptyMessage}
      i18n={{ labels: dataGridLabels }}
      tableLayout={{ dense: true, columnsVisibility: Boolean(hiddenColumns) }}
    >
      <DataGridScrollArea>
        <DataGridTable />
      </DataGridScrollArea>
    </DataGrid>
  )
}

/** Column header with a fixed title (detail tables are not sortable); `visibility` adds the column menu. */
export function header<T extends object>(title: string, visibility = false): ColumnDef<DataGridFeatures, T>["header"] {
  return ({ column }) => <DataGridColumnHeader column={column} title={title} visibility={visibility} />
}

export function numberCell(value: number) {
  return <span className="text-sm tabular-nums">{formatNumber(value)}</span>
}

export function compactCell(value: number) {
  return <span className="text-sm tabular-nums">{formatCompact(value)}</span>
}

export function costCell(value: number) {
  return <span className="text-sm tabular-nums">{formatCost(value)}</span>
}

/** Link to a key's detail page; synthetic keys (playground, deleted) stay plain text. */
export function KeyLink({ keyId, name }: { keyId: string; name: string }) {
  const label = displayKeyName(keyId, name)
  if (keyId === "playground" || !name || name.startsWith("(已删除) ")) {
    return <span className="block truncate text-sm">{label}</span>
  }
  return (
    <Link
      to="/keys/$keyId"
      params={{ keyId }}
      className="text-foreground block truncate text-sm font-medium hover:underline"
    >
      {label}
    </Link>
  )
}

function LogStatus({ log }: { log: Log }) {
  const ok = log.status_code < 400
  const rejected = log.status_code === 403 || log.status_code === 429
  return (
    <Badge
      variant={ok ? "success-light" : rejected ? "warning-light" : "destructive-light"}
      className="tabular-nums"
    >
      {log.status_code}
    </Badge>
  )
}

/**
 * Latest 10 request logs for one key or model, with a link to the full,
 * pre-filtered logs page.
 */
export function RecentRequests({
  filter,
  range,
  show,
}: {
  /** With model_id the list covers every name the model logs under (aliases
   * too); `model` still drives the "view all" link to the logs page. */
  filter: { key_id: string } | { model: string; model_id?: string }
  range: StatsRange
  /** Which identity column to show next to the time. */
  show: "key" | "model"
}) {
  const params: LogQuery & { model_id?: string } =
    "key_id" in filter
      ? { page: 1, page_size: 10, key_id: filter.key_id }
      : filter.model_id
        ? { page: 1, page_size: 10, model_id: filter.model_id }
        : { page: 1, page_size: 10, model: filter.model }
  const linkFilter = "key_id" in filter ? { key_id: filter.key_id } : { model: filter.model }
  const logs = useQuery({
    queryKey: queryKeys.logs(params),
    queryFn: () => api.logs.list(params),
    refetchInterval: 60_000,
  })

  const columns: ColumnDef<DataGridFeatures, Log>[] = [
    {
      id: "created_at",
      header: header(t.detail.columns.time),
      cell: ({ row }) => (
        <span className="text-xs tabular-nums">{formatDateTime(row.original.created_at)}</span>
      ),
      size: 170,
      meta: { skeleton: <Skeleton className="h-4 w-32" /> },
    },
    show === "key"
      ? {
          id: "key",
          header: header(t.detail.columns.key),
          cell: ({ row }) => <KeyLink keyId={row.original.key_id} name={row.original.key_name} />,
          size: 180,
          meta: { skeleton: <Skeleton className="h-4 w-24" /> },
        }
      : {
          id: "model",
          header: header(t.detail.columns.model),
          cell: ({ row }) => (
            <span className="block truncate font-mono text-xs">{row.original.model}</span>
          ),
          size: 180,
          meta: { skeleton: <Skeleton className="h-4 w-24" /> },
        },
    {
      id: "status",
      header: header(t.detail.columns.status),
      cell: ({ row }) => <LogStatus log={row.original} />,
      size: 90,
      meta: { skeleton: <Skeleton className="h-5 w-12" /> },
    },
    {
      id: "tokens",
      header: header(t.detail.columns.tokens),
      cell: ({ row }) => (
        <span className="text-xs tabular-nums">
          {t.logs.tokensValue(
            formatNumber(row.original.prompt_tokens),
            formatNumber(row.original.completion_tokens)
          )}
        </span>
      ),
      size: 140,
      meta: { skeleton: <Skeleton className="h-4 w-20" /> },
    },
    {
      id: "latency",
      header: header(t.detail.columns.latency),
      cell: ({ row }) => (
        <span className="text-xs tabular-nums">{formatMs(row.original.latency_ms)}</span>
      ),
      size: 90,
      meta: { skeleton: <Skeleton className="h-4 w-14" /> },
    },
    {
      id: "error",
      header: header(t.logs.columns.error),
      cell: ({ row }) => (
        <span
          className="text-muted-foreground block truncate text-xs"
          title={row.original.error ?? undefined}
        >
          {row.original.error ?? "-"}
        </span>
      ),
      minSize: 160,
      size: 260,
      meta: { skeleton: <Skeleton className="h-4 w-24" /> },
    },
  ]

  return (
    <Section
      title={t.detail.recent}
      flush
      className="w-full min-w-0"
      actions={
        <Button
          variant="outline"
          size="sm"
          nativeButton={false}
          render={<Link to="/logs" search={{ ...linkFilter, range }} />}
        >
          <ScrollTextIcon data-icon="inline-start" aria-hidden="true" />
          {t.detail.viewAll}
        </Button>
      }
    >
      {logs.isError ? (
        <p className="text-destructive px-4 py-6 text-center text-sm">{logs.error.message}</p>
      ) : (
        <DetailTable
          columns={columns}
          rows={logs.data?.items}
          getRowId={(l) => String(l.id)}
          isLoading={logs.isPending}
          emptyMessage={t.logs.emptyFiltered}
        />
      )}
    </Section>
  )
}
