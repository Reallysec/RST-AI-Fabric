// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { keepPreviousData, useQuery } from "@tanstack/react-query"
import { Link, useSearch } from "@tanstack/react-router"
import {
  useTable,
  type ColumnDef,
  type PaginationState,
} from "@tanstack/react-table"
import {
  ArrowRightIcon,
  CircleDotIcon,
  DownloadIcon,
  FilterIcon,
  FolderKanbanIcon,
  FunnelXIcon,
  KeyRoundIcon,
  LayersIcon,
  PanelRightOpenIcon,
  RefreshCwIcon,
  ScrollTextIcon,
} from "lucide-react"
import { useCallback, useMemo, useState } from "react"

import { PageHeader } from "@/components/page-header"
import { RegionError } from "@/components/region-error"
import {
  DataGrid,
  dataGridFeatures,
  type DataGridFeatures,
} from "@/components/reui/data-grid/data-grid"
import { DataGridColumnHeader } from "@/components/reui/data-grid/data-grid-column-header"
import { DataGridPagination } from "@/components/reui/data-grid/data-grid-pagination"
import { DataGridScrollArea } from "@/components/reui/data-grid/data-grid-scroll-area"
import { DataGridTable } from "@/components/reui/data-grid/data-grid-table"
import { Filters } from "@/components/reui/filters/filters"
import {
  createFilterQuery,
  createFilterRule,
  flattenFilterConditions,
} from "@/components/reui/filters/filters-query"
import type {
  FilterField,
  FilterOperator,
  FilterQuery,
} from "@/components/reui/filters/filters-types"
import { Badge } from "@/components/reui/badge"
import { Frame, FrameFooter, FramePanel } from "@/components/reui/frame"
import { Button } from "@/components/ui/button"
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Separator } from "@/components/ui/separator"
import { Skeleton } from "@/components/ui/skeleton"
import { api, queryKeys, type Log, type LogQuery } from "@/lib/api"
import { getActiveFilters } from "@/lib/filters"
import { displayKeyName, formatCost, formatDateTime, formatMs, formatNumber } from "@/lib/format"
import { dataGridLabels, filterLabels, filterOperatorLabels, projectName, t } from "@/lib/strings"

import { LogDetailSheet } from "./log-detail-sheet"
import { isRejected, LogCacheBadge, LogStatusBadge } from "./log-status"
import { describeSafety } from "./safety-note"
import type { TimeWindow } from "./log-buckets"
import { LogSummaryStrip } from "./log-summary"
import { LogVolume } from "./log-volume"

type RangeKey = keyof typeof t.logs.range
type FilterKey = "key_id" | "project_id" | "model" | "status"

const RANGE_MS: Record<RangeKey, number | null> = {
  "1h": 3_600_000,
  "24h": 86_400_000,
  "7d": 7 * 86_400_000,
  "30d": 30 * 86_400_000,
  all: null,
}

const RANGE_OPTIONS = (Object.keys(RANGE_MS) as RangeKey[]).map((value) => ({
  value,
  label: t.logs.range[value],
}))

// The server filters by equality only, so each field offers just "is".
const IS_ONLY: FilterOperator[] = [{ value: "is", label: filterOperatorLabels.is }]

function rangeFrom(range: RangeKey) {
  const ms = RANGE_MS[range]
  return ms === null ? undefined : new Date(Date.now() - ms).toISOString()
}

/** The filter tree as plain field -> value pairs (only "is" rules are sent). */
function activeValues(query: FilterQuery) {
  const out: Partial<Record<FilterKey, string>> = {}
  for (const f of getActiveFilters(flattenFilterConditions(query))) {
    if (f.operator !== "is" || f.negated) continue
    out[f.field as FilterKey] = String(f.values[0] ?? "")
  }
  return out
}

function filterQueryOf(values: Partial<Record<FilterKey, string>>) {
  return createFilterQuery(
    (Object.entries(values) as [FilterKey, string | undefined][])
      .filter(([, value]) => value)
      .map(([field, value]) => createFilterRule({ id: `${field}-${value}`, path: [field], operator: "is", value }))
  )
}

/** Latency cue relative to this filter's P95: nothing for typical rows, amber / red for the slow tail. */
function LatencyCell({ log, p95 }: { log: Log; p95: number }) {
  const slow = log.status_code < 400 && p95 > 0 && log.latency_ms > p95
  const verySlow = slow && log.latency_ms > p95 * 2
  return (
    <span className="flex items-center gap-1.5 text-xs tabular-nums">
      {slow ? (
        <span
          className={`size-1.5 shrink-0 rounded-full ${verySlow ? "bg-destructive" : "bg-warning"}`}
          title={verySlow ? t.logs.verySlowHint : t.logs.slowHint}
          aria-label={verySlow ? t.logs.verySlowHint : t.logs.slowHint}
          role="img"
        />
      ) : null}
      {formatMs(log.latency_ms)}
    </span>
  )
}

function buildColumns(p95: number, onView: (log: Log) => void): ColumnDef<DataGridFeatures, Log>[] {
  return [
    {
      accessorKey: "created_at",
      id: "created_at",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="text-xs tabular-nums">{formatDateTime(row.original.created_at)}</span>
      ),
      size: 160,
      enableSorting: false,
      enableHiding: false,
      meta: { headerTitle: t.logs.columns.time, skeleton: <Skeleton className="h-4 w-32" /> },
    },
    {
      accessorKey: "status_code",
      id: "status_code",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="flex flex-wrap items-center gap-1">
          <LogStatusBadge log={row.original} />
          <LogCacheBadge log={row.original} />
          {row.original.safety_note ? (
            <Badge variant="warning-light" title={describeSafety(row.original.safety_note).join("\n")}>
              {t.logs.safetyFlag}
            </Badge>
          ) : null}
        </span>
      ),
      size: 140,
      enableSorting: false,
      meta: { headerTitle: t.logs.columns.status, skeleton: <Skeleton className="h-5 w-12" /> },
    },
    {
      accessorKey: "key_name",
      id: "key_name",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="block truncate text-sm" title={row.original.key_id}>
          {displayKeyName(row.original.key_id, row.original.key_name)}
        </span>
      ),
      size: 150,
      enableSorting: false,
      meta: { headerTitle: t.logs.columns.key, skeleton: <Skeleton className="h-4 w-24" /> },
    },
    {
      accessorKey: "project_name",
      id: "project_name",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="text-muted-foreground block truncate text-sm" title={row.original.project_id}>
          {projectName(row.original.project_id, row.original.project_name) || "-"}
        </span>
      ),
      size: 130,
      enableSorting: false,
      meta: { headerTitle: t.logs.columns.project, skeleton: <Skeleton className="h-4 w-20" /> },
    },
    {
      accessorKey: "model",
      id: "model",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="block truncate font-mono text-xs">{row.original.model || "-"}</span>
      ),
      size: 150,
      enableSorting: false,
      meta: { headerTitle: t.logs.columns.model, skeleton: <Skeleton className="h-4 w-24" /> },
    },
    {
      id: "tokens",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="flex items-center gap-1 text-xs tabular-nums">
          {formatNumber(row.original.prompt_tokens)}
          <ArrowRightIcon className="text-muted-foreground size-3" aria-hidden="true" />
          {formatNumber(row.original.completion_tokens)}
        </span>
      ),
      size: 130,
      enableSorting: false,
      meta: { headerTitle: t.logs.columns.tokens, skeleton: <Skeleton className="h-4 w-20" /> },
    },
    {
      accessorKey: "latency_ms",
      id: "latency_ms",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => <LatencyCell log={row.original} p95={p95} />,
      size: 100,
      enableSorting: false,
      meta: { headerTitle: t.logs.columns.latency, skeleton: <Skeleton className="h-4 w-14" /> },
    },
    {
      accessorKey: "ttft_ms",
      id: "ttft_ms",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="text-muted-foreground text-xs tabular-nums">
          {formatMs(row.original.ttft_ms)}
        </span>
      ),
      size: 90,
      enableSorting: false,
      meta: { headerTitle: t.logs.columns.ttft, skeleton: <Skeleton className="h-4 w-14" /> },
    },
    {
      accessorKey: "cost",
      id: "cost",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="text-xs tabular-nums">{formatCost(row.original.cost)}</span>
      ),
      size: 100,
      enableSorting: false,
      meta: { headerTitle: t.logs.columns.cost, skeleton: <Skeleton className="h-4 w-14" /> },
    },
    {
      accessorKey: "upstream",
      id: "upstream",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="text-muted-foreground block truncate font-mono text-xs">
          {row.original.upstream || "-"}
        </span>
      ),
      size: 150,
      enableSorting: false,
      meta: { headerTitle: t.logs.columns.upstream, skeleton: <Skeleton className="h-4 w-24" /> },
    },
    {
      accessorKey: "queue_ms",
      id: "queue_ms",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="text-muted-foreground text-xs tabular-nums">
          {row.original.queue_ms > 0 ? formatMs(row.original.queue_ms) : "-"}
        </span>
      ),
      size: 90,
      enableSorting: false,
      meta: { headerTitle: t.logs.columns.queue, skeleton: <Skeleton className="h-4 w-14" /> },
    },
    {
      accessorKey: "client_ip",
      id: "client_ip",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="text-muted-foreground font-mono text-xs">{row.original.client_ip}</span>
      ),
      size: 130,
      enableSorting: false,
      meta: { headerTitle: t.logs.columns.ip, skeleton: <Skeleton className="h-4 w-20" /> },
    },
    {
      accessorKey: "error",
      id: "error",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) =>
        row.original.error ? (
          <span
            className={`block truncate text-xs ${isRejected(row.original) ? "text-muted-foreground" : "text-destructive"}`}
            title={row.original.error}
          >
            {row.original.error}
          </span>
        ) : (
          <span className="text-muted-foreground text-xs">-</span>
        ),
      minSize: 160,
      size: 240,
      enableSorting: false,
      meta: { headerTitle: t.logs.columns.error, skeleton: <Skeleton className="h-4 w-24" /> },
    },
    {
      id: "detail",
      header: "",
      cell: ({ row }) => (
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={t.logs.viewDetail}
          title={t.logs.viewDetail}
          onClick={(event) => {
            // The row opens it too; one open per click.
            event.stopPropagation()
            onView(row.original)
          }}
        >
          <PanelRightOpenIcon aria-hidden="true" />
        </Button>
      ),
      size: 52,
      enableSorting: false,
      enableHiding: false,
      enableResizing: false,
      meta: { skeleton: <Skeleton className="size-6" /> },
    },
  ]
}

export function LogsPage() {
  const keys = useQuery({ queryKey: queryKeys.keys, queryFn: () => api.keys.list() })
  const models = useQuery({ queryKey: queryKeys.models, queryFn: api.models.list })
  const projects = useQuery({ queryKey: queryKeys.projects, queryFn: api.projects.list })
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const isAdmin = me.data?.user.role === "admin"
  const [viewing, setViewing] = useState<Log | null>(null)
  const [detailOpen, setDetailOpen] = useState(false)
  const openDetail = useCallback((log: Log) => {
    setViewing(log)
    setDetailOpen(true)
  }, [])

  // ?key_id= / ?model= / ?range= (from the key and model detail pages) seed the filters.
  const search = useSearch({ strict: false }) as { key_id?: string; model?: string; range?: RangeKey }
  const [range, setRange] = useState<RangeKey>(() => search.range ?? "24h")
  const [from, setFrom] = useState<string | undefined>(() => rangeFrom(search.range ?? "24h"))
  // The span picked on the chart; it narrows everything but the chart itself.
  const [zoom, setZoom] = useState<TimeWindow | null>(null)
  const [filterQuery, setFilterQuery] = useState<FilterQuery>(() =>
    filterQueryOf({ key_id: search.key_id, model: search.model })
  )
  const [pagination, setPagination] = useState<PaginationState>({ pageIndex: 0, pageSize: 50 })

  const filterFields = useMemo<FilterField[]>(
    () => [
      {
        id: "key_id",
        label: t.logs.fieldKey,
        icon: <KeyRoundIcon className="size-3.5" aria-hidden />,
        type: "select",
        searchable: true,
        operators: IS_ONLY,
        options: (keys.data?.items ?? []).map((k) => ({ value: k.id, label: k.name })),
      },
      {
        id: "project_id",
        label: t.logs.fieldProject,
        icon: <FolderKanbanIcon className="size-3.5" aria-hidden />,
        type: "select",
        searchable: true,
        operators: IS_ONLY,
        options: (projects.data?.items ?? []).map((p) => ({ value: p.id, label: projectName(p.id, p.name) })),
      },
      {
        id: "model",
        label: t.logs.fieldModel,
        icon: <LayersIcon className="size-3.5" aria-hidden />,
        type: "select",
        searchable: true,
        operators: IS_ONLY,
        options: (models.data?.items ?? []).map((m) => ({ value: m.name, label: m.name })),
      },
      {
        id: "status",
        label: t.logs.fieldStatus,
        icon: <CircleDotIcon className="size-3.5" aria-hidden />,
        type: "select",
        searchable: false,
        operators: IS_ONLY,
        options: [
          { value: "success", label: t.logs.success },
          { value: "error", label: t.logs.error },
        ],
      },
    ],
    [keys.data, models.data, projects.data]
  )

  const filters = useMemo(() => activeValues(filterQuery), [filterQuery])
  const params = useMemo<LogQuery>(() => {
    const q: LogQuery = {
      page: pagination.pageIndex + 1,
      page_size: pagination.pageSize,
      from: zoom ? new Date(zoom.from).toISOString() : from,
      to: zoom ? new Date(zoom.to).toISOString() : undefined,
      key_id: filters.key_id,
      project_id: filters.project_id,
      model: filters.model,
    }
    if (filters.status === "success" || filters.status === "error") q.status = filters.status
    return q
  }, [pagination, from, zoom, filters])
  // The summary ignores paging, so share one cache entry across pages.
  const summaryParams = useMemo<LogQuery>(() => ({ ...params, page: 1, page_size: 0 }), [params])

  const chartParams = useMemo<LogQuery>(() => ({ ...summaryParams, from, to: undefined }), [summaryParams, from])
  const logs = useQuery({
    queryKey: queryKeys.logs(params),
    queryFn: () => api.logs.list(params),
    placeholderData: keepPreviousData,
  })
  const summary = useQuery({
    queryKey: queryKeys.logSummary(summaryParams),
    queryFn: () => api.logs.summary(summaryParams),
    placeholderData: keepPreviousData,
  })

  const histogram = useQuery({
    queryKey: queryKeys.logHistogram(chartParams),
    queryFn: () => api.logs.histogram(chartParams),
    placeholderData: keepPreviousData,
  })

  const p95 = summary.data?.p95_latency_ms ?? 0
  const columns = useMemo(() => buildColumns(p95, openDetail), [p95, openDetail])
  const total = logs.data?.total ?? 0
  const items = useMemo(() => logs.data?.items ?? [], [logs.data])
  const table = useTable({
    features: dataGridFeatures,
    columns,
    data: items,
    getRowId: (row) => String(row.id),
    initialState: {
      columnPinning: { start: ["created_at"], end: ["detail"] },
      // Rarely needed for scanning; still in the detail sheet and the column menu.
      columnVisibility: { queue_ms: false, client_ip: false },
    },
    manualPagination: true,
    rowCount: total,
    state: { pagination },
    onPaginationChange: setPagination,
  })

  const applyFilter = (field: "key_id" | "model", value: string) => {
    setFilterQuery(filterQueryOf({ ...filters, [field]: value }))
    setPagination((p) => ({ ...p, pageIndex: 0 }))
    setDetailOpen(false)
  }

  const hasFilters = params.key_id || params.project_id || params.model || params.status
  const isEmptyAll = logs.isSuccess && total === 0 && !hasFilters && range === "all"

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader
        title={t.logs.title}
        actions={
          <>
            <Select
              value={range}
              onValueChange={(value) => {
                const next = value as RangeKey
                setRange(next)
                setFrom(rangeFrom(next))
                setZoom(null)
                setPagination((p) => ({ ...p, pageIndex: 0 }))
              }}
              items={RANGE_OPTIONS}
            >
              <SelectTrigger size="sm" className="w-fit min-w-[140px]" aria-label={t.usage.range} data-testid="range-select">
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false} align="end">
                {RANGE_OPTIONS.map((o) => (
                  <SelectItem key={o.value} value={o.value}>
                    {o.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={logs.isFetching}
              onClick={() => {
                const next = rangeFrom(range)
                if (next === from) {
                  // "All time" has no moving start; refetch in place.
                  logs.refetch()
                  summary.refetch()
                  histogram.refetch()
                } else {
                  setFrom(next)
                }
              }}
            >
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              {t.common.refresh}
            </Button>
            <Button size="sm" variant="outline" nativeButton={false} render={<a href={api.logs.exportUrl(params)} download />}>
              <DownloadIcon data-icon="inline-start" aria-hidden="true" />
              {t.common.exportCsv}
            </Button>
          </>
        }
      />

      {logs.isError ? (
        <RegionError error={logs.error} onRetry={() => logs.refetch()} />
      ) : isEmptyAll ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ScrollTextIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.logs.emptyTitle}</EmptyTitle>
            <EmptyDescription>{t.logs.emptyDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button size="sm" variant="outline" nativeButton={false} render={<Link to="/integration" />}>
              {t.logs.emptyAction}
            </Button>
          </EmptyContent>
        </Empty>
      ) : (
        <>
          {summary.isError ? (
            <RegionError error={summary.error} onRetry={() => summary.refetch()} />
          ) : (
            <LogSummaryStrip summary={summary.data} />
          )}
          <DataGrid
            table={table}
            isLoading={logs.isPending}
            loadingMode="skeleton"
            recordCount={total}
            emptyMessage={hasFilters ? t.logs.emptyFiltered : t.logs.emptyRange}
            onRowClick={openDetail}
            i18n={{ labels: dataGridLabels }}
            tableLayout={{
              columnsResizable: true,
              columnsPinnable: true,
              columnsVisibility: true,
              headerSticky: true,
              dense: true,
            }}
          >
            <Frame variant="default" spacing="sm" className="w-full">
              <FramePanel className="p-0! shadow-none!">
                {histogram.isError ? null : (
                  <>
                    <LogVolume
                      histogram={histogram.data}
                      zoom={zoom}
                      onZoomChange={(next) => {
                        setZoom(next)
                        setPagination((p) => ({ ...p, pageIndex: 0 }))
                      }}
                    />
                    <Separator />
                  </>
                )}
                <div className="flex flex-wrap items-center justify-between gap-2 px-(--frame-panel-header-px) py-2.5">
                  <Filters
                    query={filterQuery}
                    fields={filterFields}
                    onQueryChange={(q) => {
                      setFilterQuery(q)
                      setPagination((p) => ({ ...p, pageIndex: 0 }))
                    }}
                    labels={filterLabels}
                    operatorLabels={filterOperatorLabels}
                    size="sm"
                    trigger={
                      <Button type="button" variant="outline" size="sm">
                        <FilterIcon data-icon="inline-start" aria-hidden />
                        {t.logs.filters}
                      </Button>
                    }
                  />
                  {hasFilters ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => {
                        setFilterQuery(createFilterQuery())
                        setPagination((p) => ({ ...p, pageIndex: 0 }))
                      }}
                    >
                      <FunnelXIcon data-icon="inline-start" aria-hidden />
                      {t.logs.clear}
                    </Button>
                  ) : null}
                </div>
                <Separator />
                <DataGridScrollArea>
                  <DataGridTable />
                </DataGridScrollArea>
              </FramePanel>
              <FrameFooter>
                <DataGridPagination sizes={[25, 50, 100]} />
              </FrameFooter>
            </Frame>
          </DataGrid>
        </>
      )}

      <LogDetailSheet
        log={viewing}
        open={detailOpen}
        canViewContent={isAdmin}
        onClose={() => setDetailOpen(false)}
        onFilter={applyFilter}
      />
    </div>
  )
}
