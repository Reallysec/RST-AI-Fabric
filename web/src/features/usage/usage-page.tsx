// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { keepPreviousData, useQueries, useQuery } from "@tanstack/react-query"
import { useTable, type ColumnDef, type SortingState } from "@tanstack/react-table"
import {
  ActivityIcon,
  ChartColumnIcon,
  CircleAlertIcon,
  CoinsIcon,
  DownloadIcon,
  WalletIcon,
} from "lucide-react"
import { useMemo, useState } from "react"
import { toast } from "sonner"

import { PageHeader } from "@/components/page-header"
import { useCanWrite } from "@/hooks/use-can-write"
import { RegionError } from "@/components/region-error"
import { Badge } from "@/components/reui/badge"
import {
  DataGrid,
  dataGridFeatures,
  type DataGridFeatures,
} from "@/components/reui/data-grid/data-grid"
import { DataGridColumnHeader } from "@/components/reui/data-grid/data-grid-column-header"
import { DataGridScrollArea } from "@/components/reui/data-grid/data-grid-scroll-area"
import { DataGridTable } from "@/components/reui/data-grid/data-grid-table"
import { Frame, FrameFooter, FramePanel } from "@/components/reui/frame"
import { Button } from "@/components/ui/button"
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty"
import { Progress } from "@/components/ui/progress"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Separator } from "@/components/ui/separator"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import {
  api,
  queryKeys,
  type UsageGroup,
  type UsageQuery,
  type UsageRow,
  type UsageTotals,
  type UsageTrendRow,
  type UsageTrendGroup,
} from "@/lib/api"
import {
  formatCompact,
  formatCost,
  formatDate,
  formatNumber,
  formatPercent,
  fromDateParam,
  toDateParam,
} from "@/lib/format"
import { acceptLanguage } from "@/lib/i18n/locale"
import { dataGridLabels, projectName, t } from "@/lib/strings"

import { KeyLink } from "../detail/detail-parts"
import { MetricCardsSkeleton, MetricGrid, type Metric } from "../overview/metric-cards"
import { rowLabel } from "./spend"
import { SpendSection, SPLITS } from "./spend-section"
import { ValuePanel } from "./usage-value"
import { DateRangePicker, MAX_RANGE_DAYS, presetRange, rangeDays, shiftDays } from "./date-range-picker"

const GROUPS: UsageGroup[] = ["project", "key", "model", "day"]
const ALL = "__all__"
const KPI_GRID = "grid grid-cols-2 items-stretch gap-3 sm:gap-6 xl:grid-cols-4"

/** Downloads a CSV export, checking the status first so a JSON error body
 * is shown as a toast instead of being saved as the file. */
async function downloadExport(url: string) {
  try {
    const res = await fetch(url, {
      credentials: "same-origin",
      headers: { "Accept-Language": acceptLanguage },
    })
    if (!res.ok) {
      let message = res.statusText || `HTTP ${res.status}`
      try {
        message = ((await res.json()) as { error?: { message?: string } })?.error?.message ?? message
      } catch {
        // body was not JSON
      }
      toast.error(t.common.requestFailed, { description: message })
      return
    }
    const name =
      /filename="([^"]+)"/.exec(res.headers.get("Content-Disposition") ?? "")?.[1] ?? "usage.csv"
    const href = URL.createObjectURL(await res.blob())
    const a = document.createElement("a")
    a.href = href
    a.download = name
    a.click()
    URL.revokeObjectURL(href)
  } catch (error) {
    toast.error(t.common.requestFailed, { description: (error as Error).message })
  }
}

/** The equally long period right before [from, to]. */
function previousRange(from: string, to: string) {
  const start = fromDateParam(from)
  const days = Math.round((fromDateParam(to).getTime() - start.getTime()) / 86_400_000) + 1
  return { from: toDateParam(shiftDays(start, -days)), to: toDateParam(shiftDays(start, -1)) }
}

/** "↑ 12.3%" against the previous period; nothing when there is no baseline. */
function deltaBadge(current: number, previous: number | undefined): Metric["badge"] {
  if (previous === undefined || previous <= 0) return undefined
  const change = (current - previous) / previous
  const arrow = change > 0 ? "↑" : change < 0 ? "↓" : ""
  return {
    label: t.usage.vsPrevious(`${arrow} ${formatPercent(Math.abs(change))}`.trim()),
    variant: "primary-light",
  }
}

function errorRate(totals: UsageTotals) {
  return totals.requests > 0 ? totals.errors / totals.requests : 0
}

function buildKpis(cur: UsageTotals, prev: UsageTotals | undefined): Metric[] {
  const tokens = cur.prompt_tokens + cur.completion_tokens
  const prevTokens = prev ? prev.prompt_tokens + prev.completion_tokens : undefined
  const rate = errorRate(cur)
  return [
    {
      title: t.usage.kpi.tokens,
      value: formatCompact(tokens),
      badge: deltaBadge(tokens, prevTokens),
      description: t.overview.tokensSplit(formatCompact(cur.prompt_tokens), formatCompact(cur.completion_tokens)),
      icon: <CoinsIcon aria-hidden="true" />,
    },
    {
      title: t.usage.kpi.cost,
      value: formatCost(cur.cost),
      badge: deltaBadge(cur.cost, prev?.cost),
      description: prev ? t.usage.previous(formatCost(prev.cost)) : t.overview.costHint,
      icon: <WalletIcon aria-hidden="true" />,
    },
    {
      title: t.usage.kpi.requests,
      value: formatNumber(cur.requests),
      badge: deltaBadge(cur.requests, prev?.requests),
      description: prev ? t.usage.previous(formatNumber(prev.requests)) : undefined,
      icon: <ActivityIcon aria-hidden="true" />,
    },
    {
      title: t.usage.kpi.errorRate,
      value: formatPercent(rate),
      badge: {
        label: t.usage.errorsCount(formatNumber(cur.errors)),
        variant: rate >= 0.05 ? "destructive-light" : rate >= 0.01 ? "warning-light" : "success-light",
      },
      description: prev ? t.usage.previous(formatPercent(errorRate(prev))) : undefined,
      icon: <CircleAlertIcon aria-hidden="true" />,
    },
  ]
}

function numberCell(get: (r: UsageRow) => number, money = false) {
  return ({ row }: { row: { original: UsageRow } }) => (
    <span className="text-sm tabular-nums">
      {money ? formatCost(get(row.original)) : formatNumber(get(row.original))}
    </span>
  )
}

/** A day row's id is YYYY-MM-DD; anything else is shown as it came. */
function dayLabel(id: string) {
  const d = fromDateParam(id)
  return Number.isNaN(d.getTime()) ? id : formatDate(d.toISOString())
}

function buildColumns(group: UsageGroup, totalTokens: number): ColumnDef<DataGridFeatures, UsageRow>[] {
  return [
    {
      accessorKey: "name",
      id: "name",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) =>
        group === "key" ? (
          <KeyLink keyId={row.original.id} name={row.original.name} />
        ) : (
          <span className="block truncate text-sm font-medium" title={row.original.id}>
            {group === "day" ? dayLabel(row.original.id) : rowLabel(row.original, group)}
          </span>
        ),
      minSize: 160,
      size: 240,
      enableSorting: true,
      meta: { headerTitle: t.usage.columns.name, skeleton: <Skeleton className="h-4 w-32" /> },
    },
    {
      accessorKey: "requests",
      id: "requests",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: numberCell((r) => r.requests),
      size: 110,
      enableSorting: true,
      meta: { headerTitle: t.usage.columns.requests, skeleton: <Skeleton className="h-4 w-12" /> },
    },
    {
      accessorKey: "errors",
      id: "errors",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => {
        const { errors, requests } = row.original
        if (errors === 0) return <span className="text-muted-foreground text-sm tabular-nums">0</span>
        const rate = requests > 0 ? errors / requests : 0
        return (
          <span className="flex items-center gap-1.5">
            <span className="text-sm tabular-nums">{formatNumber(errors)}</span>
            <Badge
              variant={rate >= 0.05 ? "destructive-light" : rate >= 0.01 ? "warning-light" : "secondary"}
              className="tabular-nums"
            >
              {formatPercent(rate)}
            </Badge>
          </span>
        )
      },
      size: 130,
      enableSorting: true,
      meta: { headerTitle: t.usage.columns.errors, skeleton: <Skeleton className="h-4 w-10" /> },
    },
    {
      accessorKey: "prompt_tokens",
      id: "prompt_tokens",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: numberCell((r) => r.prompt_tokens),
      size: 120,
      enableSorting: true,
      meta: { headerTitle: t.usage.columns.prompt, skeleton: <Skeleton className="h-4 w-16" /> },
    },
    {
      accessorKey: "completion_tokens",
      id: "completion_tokens",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: numberCell((r) => r.completion_tokens),
      size: 120,
      enableSorting: true,
      meta: { headerTitle: t.usage.columns.completion, skeleton: <Skeleton className="h-4 w-16" /> },
    },
    {
      id: "total_tokens",
      accessorFn: (r) => r.prompt_tokens + r.completion_tokens,
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: numberCell((r) => r.prompt_tokens + r.completion_tokens),
      size: 120,
      enableSorting: true,
      meta: { headerTitle: t.usage.columns.total, skeleton: <Skeleton className="h-4 w-16" /> },
    },
    {
      accessorKey: "cost",
      id: "cost",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: numberCell((r) => r.cost, true),
      size: 110,
      enableSorting: true,
      meta: { headerTitle: t.usage.columns.cost, skeleton: <Skeleton className="h-4 w-14" /> },
    },
    {
      id: "share",
      accessorFn: (r) => r.prompt_tokens + r.completion_tokens,
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => {
        const tokens = row.original.prompt_tokens + row.original.completion_tokens
        const share = totalTokens > 0 ? tokens / totalTokens : 0
        return (
          <span className="flex items-center gap-2.5">
            <Progress
              value={share * 100}
              aria-label={formatPercent(share)}
              className="flex-1 gap-0"
            />
            <span className="text-muted-foreground w-12 text-end text-xs tabular-nums">{formatPercent(share)}</span>
          </span>
        )
      },
      minSize: 140,
      size: 180,
      enableSorting: false,
      meta: { headerTitle: t.usage.columns.share, skeleton: <Skeleton className="h-2 w-28" /> },
    },
  ]
}

export function UsagePage() {
  const projects = useQuery({ queryKey: queryKeys.projects, queryFn: api.projects.list })

  const [from, setFrom] = useState(() => presetRange("month").from)
  const [to, setTo] = useState(() => presetRange("month").to)
  const [group, setGroup] = useState<UsageGroup>("project")
  const [projectId, setProjectId] = useState<string>(ALL)
  const [sorting, setSorting] = useState<SortingState>([{ id: "cost", desc: true }])

  const tooLong = rangeDays({ from, to }) > MAX_RANGE_DAYS
  const invalidRange = from > to || tooLong
  const [exporting, setExporting] = useState(false)
  const project = projectId === ALL ? undefined : projectId
  const params = useMemo<UsageQuery>(() => ({ from, to, group, project_id: project }), [from, to, group, project])
  const prevParams = useMemo<UsageQuery>(
    () => ({ ...previousRange(from, to), group: "project", project_id: project }),
    [from, to, project]
  )

  const usage = useQuery({
    queryKey: queryKeys.usage(params),
    queryFn: () => api.usage.list(params),
    enabled: !invalidRange,
    // Keep the old rows only while the grouping stays the same: project rows
    // rendered with the day columns parse project ids as dates and crash.
    placeholderData: (prev, prevQuery) => (prevQuery?.queryKey[1].group === group ? prev : undefined),
  })
  const previous = useQuery({
    queryKey: queryKeys.usage(prevParams),
    queryFn: () => api.usage.list(prevParams),
    enabled: !invalidRange,
  })
  const valueParams = useMemo(() => ({ from, to, project_id: project }), [from, to, project])
  const value = useQuery({
    queryKey: queryKeys.usageValue(valueParams),
    queryFn: () => api.usage.value(valueParams),
    enabled: !invalidRange,
    placeholderData: keepPreviousData,
  })
  const { canWrite } = useCanWrite()
  const trends = useQueries({
    queries: SPLITS.map((split) => {
      const query = { from, to, group: split, project_id: project }
      return { queryKey: queryKeys.usageTrend(query), queryFn: () => api.usage.trend(query), enabled: !invalidRange }
    }),
  })
  const trendRows = Object.fromEntries(SPLITS.map((split, i) => [split, trends[i].data?.items])) as Record<
    UsageTrendGroup,
    UsageTrendRow[] | undefined
  >

  // Day rows read best in date order; other groups by cost.
  const effectiveSorting = useMemo<SortingState>(
    () =>
      group === "day" && sorting[0]?.id === "cost" ? [{ id: "name", desc: false }] : sorting,
    [group, sorting]
  )

  const rows = useMemo(() => usage.data?.items ?? [], [usage.data])
  const totals = usage.data?.totals
  const totalTokens = totals ? totals.prompt_tokens + totals.completion_tokens : 0
  const columns = useMemo(() => buildColumns(group, totalTokens), [group, totalTokens])
  const table = useTable({
    features: dataGridFeatures,
    columns,
    data: rows,
    getRowId: (row) => row.id,
    state: { sorting: effectiveSorting },
    onSortingChange: setSorting,
  })

  const projectOptions = useMemo(
    () => [
      { value: ALL, label: t.usage.allProjects },
      ...(projects.data?.items ?? []).map((p) => ({ value: p.id, label: projectName(p.id, p.name) })),
    ],
    [projects.data]
  )

  const isEmpty = usage.isSuccess && rows.length === 0

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader
        title={t.usage.title}
        actions={
          <>
            <DateRangePicker
              value={{ from, to }}
              onChange={(r) => {
                setFrom(r.from)
                setTo(r.to)
              }}
            />
            <Select
              value={projectId}
              onValueChange={(v) => setProjectId(String(v))}
              items={projectOptions}
            >
              <SelectTrigger size="sm" className="w-fit min-w-[140px]" aria-label={t.logs.columns.project} data-testid="project-select">
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false} align="end">
                {projectOptions.map((o) => (
                  <SelectItem key={o.value} value={o.value}>
                    {o.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button
              size="sm"
              variant="outline"
              type="button"
              disabled={invalidRange || exporting}
              onClick={() => {
                setExporting(true)
                void downloadExport(api.usage.exportUrl(params)).finally(() => setExporting(false))
              }}
            >
              <DownloadIcon data-icon="inline-start" aria-hidden="true" />
              {t.usage.export}
            </Button>
          </>
        }
      />

      {invalidRange ? (
        <RegionError error={new Error(tooLong ? t.usage.rangeTooLong : t.usage.invalidRange)} />
      ) : usage.isError ? (
        <RegionError error={usage.error} onRetry={() => usage.refetch()} />
      ) : (
        <>
          {totals ? (
            <MetricGrid metrics={buildKpis(totals, previous.data?.totals)} className={KPI_GRID} />
          ) : (
            <MetricCardsSkeleton count={4} className={KPI_GRID} />
          )}

          <SpendSection
            rows={trendRows}
            isLoading={trends.some((query) => query.isPending)}
            error={trends.find((query) => query.error)?.error ?? null}
            onRetry={() => trends.forEach((query) => void query.refetch())}
            from={from}
            to={to}
            onProject={project ? undefined : setProjectId}
          />

          <ValuePanel
            data={value.data}
            isLoading={value.isPending}
            canEditModels={canWrite}
            reportSearch={valueParams}
          />

          <DataGrid
            table={table}
            isLoading={usage.isPending}
            loadingMode="skeleton"
            recordCount={rows.length}
            i18n={{ labels: dataGridLabels }}
            tableLayout={{ columnsResizable: true, headerSticky: true, dense: true }}
          >
            <Frame variant="default" spacing="sm" className="w-full">
              <FramePanel className="p-0! shadow-none!">
                <div className="flex flex-wrap items-center gap-2 px-(--frame-panel-header-px) py-2.5">
                  <Tabs value={group} onValueChange={(v) => setGroup(v as UsageGroup)}>
                    <TabsList>
                      {GROUPS.map((g) => (
                        <TabsTrigger key={g} value={g}>
                          {t.usage.group[g]}
                        </TabsTrigger>
                      ))}
                    </TabsList>
                  </Tabs>
                </div>
                <Separator />
                {isEmpty ? (
                  <Empty>
                    <EmptyHeader>
                      <EmptyMedia variant="icon">
                        <ChartColumnIcon aria-hidden="true" />
                      </EmptyMedia>
                      <EmptyTitle>{t.usage.emptyTitle}</EmptyTitle>
                      <EmptyDescription>{t.usage.emptyDescription}</EmptyDescription>
                    </EmptyHeader>
                  </Empty>
                ) : (
                  <DataGridScrollArea>
                    <DataGridTable />
                  </DataGridScrollArea>
                )}
              </FramePanel>
              {totals && !isEmpty ? (
                <FrameFooter>
                  <div className="flex flex-wrap items-center gap-x-6 gap-y-1 text-xs">
                    <span className="text-foreground font-medium">{t.usage.totalRow}</span>
                    <dl className="contents">
                      <div className="flex gap-1.5">
                        <dt className="text-muted-foreground">{t.usage.columns.requests}</dt>
                        <dd className="tabular-nums">{formatNumber(totals.requests)}</dd>
                      </div>
                      <div className="flex gap-1.5">
                        <dt className="text-muted-foreground">{t.usage.columns.errors}</dt>
                        <dd className="tabular-nums">{formatNumber(totals.errors)}</dd>
                      </div>
                      <div className="flex gap-1.5">
                        <dt className="text-muted-foreground">{t.usage.columns.prompt}</dt>
                        <dd className="tabular-nums">{formatNumber(totals.prompt_tokens)}</dd>
                      </div>
                      <div className="flex gap-1.5">
                        <dt className="text-muted-foreground">{t.usage.columns.completion}</dt>
                        <dd className="tabular-nums">{formatNumber(totals.completion_tokens)}</dd>
                      </div>
                      <div className="flex gap-1.5">
                        <dt className="text-muted-foreground">{t.usage.columns.cost}</dt>
                        <dd className="font-medium tabular-nums">{formatCost(totals.cost)}</dd>
                      </div>
                    </dl>
                  </div>
                </FrameFooter>
              ) : null}
            </Frame>
          </DataGrid>
        </>
      )}
    </div>
  )
}
