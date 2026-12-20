// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { keepPreviousData, useQuery } from "@tanstack/react-query"
import {
  useTable,
  type ColumnDef,
  type PaginationState,
} from "@tanstack/react-table"
import {
  DownloadIcon,
  FilterIcon,
  FunnelXIcon,
  HistoryIcon,
  ListIcon,
  RefreshCwIcon,
  UserIcon,
} from "lucide-react"
import { useMemo, useState } from "react"

import { PageHeader } from "@/components/page-header"
import { RegionError } from "@/components/region-error"
import { Badge, type BadgeProps } from "@/components/reui/badge"
import { CodeBlock } from "@/components/reui/code-block/code-block"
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
  flattenFilterConditions,
} from "@/components/reui/filters/filters-query"
import type {
  FilterField,
  FilterOperator,
  FilterQuery,
} from "@/components/reui/filters/filters-types"
import { Frame, FrameFooter, FramePanel } from "@/components/reui/frame"
import { Button } from "@/components/ui/button"
import {
  Empty,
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
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { Skeleton } from "@/components/ui/skeleton"
import { api, queryKeys, type Audit, type AuditQuery } from "@/lib/api"
import { getActiveFilters } from "@/lib/filters"
import { formatDateTime } from "@/lib/format"
import { dataGridLabels, filterLabels, filterOperatorLabels, t } from "@/lib/strings"

type RangeKey = keyof typeof t.logs.range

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

const IS_ONLY: FilterOperator[] = [{ value: "is", label: filterOperatorLabels.is }]

function rangeFrom(range: RangeKey) {
  const ms = RANGE_MS[range]
  return ms === null ? undefined : new Date(Date.now() - ms).toISOString()
}

function actionLabel(action: string) {
  return t.audit.actions[action] ?? action
}

function actionVariant(action: string): BadgeProps["variant"] {
  if (action === "auth.login_failed" || action === "auth.confirm_failed") return "destructive-light"
  if (action.endsWith(".delete")) return "warning-light"
  if (action.startsWith("auth.")) return "secondary"
  return "info-light"
}

const filterFields: FilterField[] = [
  {
    id: "username",
    label: t.audit.fieldUser,
    icon: <UserIcon className="size-3.5" aria-hidden />,
    type: "text",
    operators: IS_ONLY,
  },
  {
    id: "action",
    label: t.audit.fieldAction,
    icon: <ListIcon className="size-3.5" aria-hidden />,
    type: "select",
    searchable: true,
    operators: IS_ONLY,
    options: Object.entries(t.audit.actions).map(([value, label]) => ({ value, label })),
  },
]

function buildColumns(onDetail: (a: Audit) => void): ColumnDef<DataGridFeatures, Audit>[] {
  return [
    {
      accessorKey: "created_at",
      id: "created_at",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="text-xs tabular-nums">{formatDateTime(row.original.created_at)}</span>
      ),
      size: 160,
      enableSorting: false,
      meta: { headerTitle: t.audit.columns.time, skeleton: <Skeleton className="h-4 w-32" /> },
    },
    {
      accessorKey: "username",
      id: "username",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="block truncate text-sm">{row.original.username || "-"}</span>
      ),
      size: 140,
      enableSorting: false,
      meta: { headerTitle: t.audit.columns.user, skeleton: <Skeleton className="h-4 w-20" /> },
    },
    {
      accessorKey: "action",
      id: "action",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <Badge variant={actionVariant(row.original.action)}>
          {actionLabel(row.original.action)}
        </Badge>
      ),
      size: 130,
      enableSorting: false,
      meta: { headerTitle: t.audit.columns.action, skeleton: <Skeleton className="h-5 w-16" /> },
    },
    {
      id: "target",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => {
        const { target_type: type, target_id: id } = row.original
        if (!type && !id) return <span className="text-muted-foreground text-xs">-</span>
        const name = targetName(row.original)
        return (
          <span className="block truncate text-sm" title={id}>
            <span className="text-muted-foreground">{t.audit.targets[type] ?? type}</span>
            {name ? <span className={name === id ? "font-mono text-xs" : undefined}> {name}</span> : null}
          </span>
        )
      },
      minSize: 160,
      size: 260,
      enableSorting: false,
      meta: { headerTitle: t.audit.columns.target, skeleton: <Skeleton className="h-4 w-32" /> },
    },
    {
      accessorKey: "ip",
      id: "ip",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="text-muted-foreground font-mono text-xs">{row.original.ip || "-"}</span>
      ),
      size: 130,
      enableSorting: false,
      meta: { headerTitle: t.audit.columns.ip, skeleton: <Skeleton className="h-4 w-20" /> },
    },
    {
      id: "detail",
      header: "",
      cell: ({ row }) => (
        <Button type="button" variant="ghost" size="sm" onClick={() => onDetail(row.original)}>
          {t.audit.detail}
        </Button>
      ),
      size: 80,
      enableSorting: false,
      enableResizing: false,
      meta: { skeleton: <Skeleton className="h-6 w-12" /> },
    },
  ]
}

/**
 * The target's current name, else the one recorded with the action (it may be
 * deleted by now), else its ID. Singletons such as the settings have none.
 */
function targetName({ target_type: type, target_id: id, target_name: name, detail }: Audit) {
  if (name) return name
  const recorded = detail?.name ?? (type === "user" ? detail?.username : undefined)
  if (typeof recorded === "string" && recorded) return recorded
  return ["settings", "system", "license"].includes(type) ? "" : id
}

function AuditDetailSheet({ entry, onClose }: { entry: Audit | null; onClose: () => void }) {
  const hasDetail = entry && Object.keys(entry.detail ?? {}).length > 0
  return (
    <Sheet open={entry !== null} onOpenChange={(open) => !open && onClose()}>
      <SheetContent className="w-full gap-0 sm:max-w-lg">
        <SheetHeader>
          <SheetTitle>{t.audit.detailTitle}</SheetTitle>
          <SheetDescription>
            {entry ? `${actionLabel(entry.action)} · ${formatDateTime(entry.created_at)}` : ""}
          </SheetDescription>
        </SheetHeader>
        {entry ? (
          <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 py-2">
            <dl className="grid grid-cols-1 gap-3 text-sm sm:grid-cols-2">
              <div className="flex flex-col gap-0.5">
                <dt className="text-muted-foreground text-xs">{t.audit.columns.user}</dt>
                <dd>{entry.username || "-"}</dd>
              </div>
              <div className="flex flex-col gap-0.5">
                <dt className="text-muted-foreground text-xs">{t.audit.columns.ip}</dt>
                <dd className="font-mono text-xs">{entry.ip || "-"}</dd>
              </div>
              <div className="flex flex-col gap-0.5 sm:col-span-2">
                <dt className="text-muted-foreground text-xs">{t.audit.columns.target}</dt>
                <dd className="break-all">
                  {[t.audit.targets[entry.target_type] ?? entry.target_type, targetName(entry)].filter(Boolean).join(" ") || "-"}
                  {entry.target_id && targetName(entry) !== entry.target_id ? (
                    <span className="text-muted-foreground block font-mono text-xs">{entry.target_id}</span>
                  ) : null}
                </dd>
              </div>
            </dl>
            {hasDetail ? (
              <CodeBlock code={JSON.stringify(entry.detail, null, 2)} language="json" />
            ) : (
              <p className="text-muted-foreground text-sm">{t.audit.noDetail}</p>
            )}
          </div>
        ) : null}
      </SheetContent>
    </Sheet>
  )
}

export function AuditPage() {
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const canRead = me.data?.user.role === "admin" || me.data?.user.role === "auditor"

  const [range, setRange] = useState<RangeKey>("7d")
  const [from, setFrom] = useState<string | undefined>(() => rangeFrom("7d"))
  const [filterQuery, setFilterQuery] = useState<FilterQuery>(() => createFilterQuery())
  const [pagination, setPagination] = useState<PaginationState>({ pageIndex: 0, pageSize: 50 })
  const [detail, setDetail] = useState<Audit | null>(null)

  const params = useMemo<AuditQuery>(() => {
    const q: AuditQuery = {
      page: pagination.pageIndex + 1,
      page_size: pagination.pageSize,
      from,
    }
    for (const f of getActiveFilters(flattenFilterConditions(filterQuery))) {
      if (f.operator !== "is" || f.negated) continue
      const value = String(f.values[0] ?? "").trim()
      if (!value) continue
      if (f.field === "username") q.username = value
      if (f.field === "action") q.action = value
    }
    return q
  }, [pagination, from, filterQuery])

  const audit = useQuery({
    queryKey: queryKeys.audit(params),
    queryFn: () => api.audit.list(params),
    placeholderData: keepPreviousData,
    enabled: canRead,
  })

  const columns = useMemo(() => buildColumns(setDetail), [])
  const total = audit.data?.total ?? 0
  const items = useMemo(() => audit.data?.items ?? [], [audit.data])
  const table = useTable({
    features: dataGridFeatures,
    columns,
    data: items,
    getRowId: (row) => String(row.id),
    manualPagination: true,
    rowCount: total,
    state: { pagination },
    onPaginationChange: setPagination,
  })

  if (me.isSuccess && !canRead) {
    return (
      <Empty className="min-h-[60svh]">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <HistoryIcon aria-hidden="true" />
          </EmptyMedia>
          <EmptyTitle>{t.errors.notFoundTitle}</EmptyTitle>
          <EmptyDescription>{t.errors.notFoundDescription}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  }

  const hasFilters = Boolean(params.username || params.action)
  const isEmptyAll = audit.isSuccess && total === 0 && !hasFilters && range === "all"

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader
        title={t.audit.title}
        actions={
          <>
            <Select
              value={range}
              onValueChange={(value) => {
                const next = value as RangeKey
                setRange(next)
                setFrom(rangeFrom(next))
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
              disabled={audit.isFetching}
              onClick={() => {
                setFrom(rangeFrom(range))
                audit.refetch()
              }}
            >
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              {t.common.refresh}
            </Button>
            <Button size="sm" variant="outline" nativeButton={false} render={<a href={api.audit.exportUrl(params)} download />}>
              <DownloadIcon data-icon="inline-start" aria-hidden="true" />
              {t.common.exportCsv}
            </Button>
          </>
        }
      />

      {audit.isError ? (
        <RegionError error={audit.error} onRetry={() => audit.refetch()} />
      ) : isEmptyAll ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <HistoryIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.audit.emptyTitle}</EmptyTitle>
            <EmptyDescription>{t.audit.emptyDescription}</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : (
        <DataGrid
          table={table}
          isLoading={audit.isPending}
          loadingMode="skeleton"
          recordCount={total}
          emptyMessage={hasFilters ? t.audit.emptyFiltered : t.logs.emptyRange}
          i18n={{ labels: dataGridLabels }}
          tableLayout={{ columnsResizable: true, headerSticky: true, dense: true }}
        >
          <Frame variant="default" spacing="sm" className="w-full">
            <FramePanel className="p-0! shadow-none!">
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
                    onClick={() => setFilterQuery(createFilterQuery())}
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
      )}

      <AuditDetailSheet entry={detail} onClose={() => setDetail(null)} />
    </div>
  )
}
