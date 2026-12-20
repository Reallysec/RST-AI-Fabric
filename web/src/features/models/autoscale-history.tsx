// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// What autoscaling did to a model's deployments, why, and how it ended.
import { keepPreviousData, useQuery } from "@tanstack/react-query"
import { useTable, type ColumnDef, type PaginationState } from "@tanstack/react-table"
import { useMemo, useState } from "react"

import { RegionError } from "@/components/region-error"
import { Badge, type BadgeProps } from "@/components/reui/badge"
import { DataGrid, dataGridFeatures, type DataGridFeatures } from "@/components/reui/data-grid/data-grid"
import { DataGridPagination } from "@/components/reui/data-grid/data-grid-pagination"
import { DataGridScrollArea } from "@/components/reui/data-grid/data-grid-scroll-area"
import { DataGridTable } from "@/components/reui/data-grid/data-grid-table"
import { Skeleton } from "@/components/ui/skeleton"
import { api, queryKeys, type AutoscaleDecision } from "@/lib/api"
import { formatDateTime, formatMs, formatNumber, formatPercent } from "@/lib/format"
import { dataGridLabels, t } from "@/lib/strings"

import { header } from "../detail/detail-parts"

const s = t.models.autoscale
const PAGE_SIZE = 10

const OUTCOME_VARIANT: Record<AutoscaleDecision["outcome"], BadgeProps["variant"]> = {
  pending: "info-light",
  done: "success-light",
  failed: "destructive-light",
  cancelled: "secondary",
}

/** "Sustained high load: measured 18, limit 16". */
function reasonText(d: AutoscaleDecision) {
  const label = s.reason[d.reason] ?? d.reason
  if (d.value == null || d.limit == null) return label
  const show =
    d.reason === "queue_wait" || d.reason === "ttft"
      ? formatMs
      : d.reason === "kv_cache"
        ? formatPercent
        : (v: number) => formatNumber(Math.round(v * 10) / 10)
  const detail =
    d.reason === "idle"
      ? s.perReplica(show(d.value))
      : d.reason === "load"
        ? s.measured(s.perReplica(show(d.value)), show(d.limit))
        : d.reason === "below_min" || d.reason === "schedule" || d.reason === "above_max"
          ? s.replicasOf(show(d.value), show(d.limit))
          : s.measured(show(d.value), show(d.limit))
  return t.common.withDetail(label, detail)
}

function outcomeText(d: AutoscaleDecision) {
  const why = d.outcome_reason ? (s.reason[d.outcome_reason] ?? d.outcome_reason) : ""
  const took =
    d.action === "start" && d.outcome === "done" && d.finished_at
      ? s.took(Math.round((Date.parse(d.finished_at) - Date.parse(d.created_at)) / 1000))
      : ""
  return [took, why, d.message].filter(Boolean).join(" · ")
}

const columns: ColumnDef<DataGridFeatures, AutoscaleDecision>[] = [
  {
    id: "time",
    header: header(t.detail.columns.time),
    cell: ({ row }) => <span className="text-xs tabular-nums">{formatDateTime(row.original.created_at)}</span>,
    size: 160,
    meta: { skeleton: <Skeleton className="h-4 w-32" /> },
  },
  {
    id: "action",
    header: header(t.audit.columns.action),
    cell: ({ row }) => <span className="text-sm">{s.action[row.original.action]}</span>,
    size: 110,
    meta: { skeleton: <Skeleton className="h-4 w-12" /> },
  },
  {
    id: "deployment",
    header: header(s.deployment),
    cell: ({ row }) => (
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="truncate font-mono text-sm">{row.original.deployment}</span>
        <span className="text-muted-foreground truncate text-xs">{row.original.node}</span>
      </div>
    ),
    size: 160,
    meta: { skeleton: <Skeleton className="h-8 w-24" /> },
  },
  {
    id: "reason",
    header: header(s.reasonTitle),
    cell: ({ row }) => <span className="block text-xs whitespace-normal">{reasonText(row.original) || "-"}</span>,
    minSize: 180,
    size: 280,
    meta: { skeleton: <Skeleton className="h-4 w-40" /> },
  },
  {
    id: "outcome",
    header: header(s.outcomeTitle),
    cell: ({ row }) => {
      const text = outcomeText(row.original)
      return (
        <div className="flex min-w-0 items-center gap-2">
          <Badge variant={OUTCOME_VARIANT[row.original.outcome]}>{s.outcome[row.original.outcome]}</Badge>
          <span className="text-muted-foreground truncate text-xs" title={text}>
            {text}
          </span>
        </div>
      )
    },
    minSize: 180,
    size: 280,
    meta: { skeleton: <Skeleton className="h-5 w-24" /> },
  },
]

export function AutoscaleHistory({ modelId, live }: { modelId: string; live: boolean }) {
  const [pagination, setPagination] = useState<PaginationState>({ pageIndex: 0, pageSize: PAGE_SIZE })
  const page = pagination.pageIndex + 1
  const history = useQuery({
    queryKey: queryKeys.modelAutoscaleHistory(modelId, page, pagination.pageSize),
    queryFn: () => api.models.autoscaleHistory(modelId, page, pagination.pageSize),
    placeholderData: keepPreviousData,
    refetchInterval: live ? 10_000 : false,
  })
  const items = useMemo(() => history.data?.items ?? [], [history.data])
  const total = history.data?.total ?? 0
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

  if (!live && history.isSuccess && total === 0) return null
  return (
    <div className="border-t" data-testid="autoscale-history">
      <h3 className="px-4 pt-3 pb-1 text-sm font-medium">{s.history}</h3>
      {history.isError ? (
        <RegionError error={history.error} onRetry={() => void history.refetch()} />
      ) : (
        <DataGrid
          table={table}
          isLoading={history.isPending}
          loadingMode="skeleton"
          recordCount={total}
          emptyMessage={s.noHistory}
          i18n={{ labels: dataGridLabels }}
          tableLayout={{ dense: true }}
        >
          <DataGridScrollArea>
            <DataGridTable />
          </DataGridScrollArea>
          {total > PAGE_SIZE ? (
            <div className="border-t px-4 py-2">
              <DataGridPagination sizes={[PAGE_SIZE, 25, 50]} />
            </div>
          ) : null}
        </DataGrid>
      )}
    </div>
  )
}
