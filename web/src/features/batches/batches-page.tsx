// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { useTable, type ColumnDef, type PaginationState } from "@tanstack/react-table"
import { CircleStopIcon, ListChecksIcon, PlusIcon, SettingsIcon } from "lucide-react"
import { useCallback, useMemo, useState } from "react"
import { toast } from "sonner"

import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog"
import { Meter } from "@/components/meter"
import { PageHeader } from "@/components/page-header"
import { RegionError } from "@/components/region-error"
import { Badge } from "@/components/reui/badge"
import {
  DataGrid,
  dataGridFeatures,
  type DataGridFeatures,
} from "@/components/reui/data-grid/data-grid"
import { DataGridColumnHeader } from "@/components/reui/data-grid/data-grid-column-header"
import { DataGridPagination } from "@/components/reui/data-grid/data-grid-pagination"
import { DataGridScrollArea } from "@/components/reui/data-grid/data-grid-scroll-area"
import { DataGridTable } from "@/components/reui/data-grid/data-grid-table"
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
import { Skeleton } from "@/components/ui/skeleton"
import { api, queryKeys, type Batch, type BatchQuery, type BatchStatus } from "@/lib/api"
import { displayKeyName, formatDateTime, formatNumber } from "@/lib/format"
import { dataGridLabels, projectName, t } from "@/lib/strings"

import { BatchCreateSheet } from "./batch-create-sheet"
import { BatchDetailSheet } from "./batch-detail-sheet"
import { batchErrorText, batchProgressText } from "./batch-fields"
import { BatchSettingsSheet } from "./batch-settings-sheet"
import { BatchStatusBadge, isActive } from "./batch-status"

const STATUS_OPTIONS = [
  { value: "", label: t.batches.allStatuses },
  ...(Object.keys(t.batches.status) as BatchStatus[]).map((value) => ({
    value,
    label: t.batches.status[value],
  })),
]

function Progress({ batch, windowStart }: { batch: Batch; windowStart: string }) {
  const text = batch.errors.map(batchErrorText).join("\n")
  const note = batchProgressText(batch, windowStart)
  const error = text ? (
    <span className="text-destructive block truncate text-xs" title={text}>
      {text}
    </span>
  ) : null
  if (batch.total === 0) return error ?? <span className="text-muted-foreground text-xs">-</span>
  const done = batch.completed + batch.failed
  return (
    <div className="flex flex-col gap-1">
      <span className="flex justify-between gap-2 text-xs tabular-nums">
        <span>
          {formatNumber(done)} / {formatNumber(batch.total)}
        </span>
        {batch.failed > 0 ? (
          <span className="text-destructive">{t.batches.failedCount(formatNumber(batch.failed))}</span>
        ) : null}
      </span>
      {/* Full is good here: no warning colors near 100%. */}
      <Meter value={done / batch.total} label={t.batches.columns.progress} warnAt={2} dangerAt={2} />
      {note ? (
        <span className="text-muted-foreground truncate text-xs" title={note}>
          {note}
        </span>
      ) : null}
      {error}
    </div>
  )
}

function buildColumns(
  windowStart: string,
  onOpen: (b: Batch) => void,
  onCancel: (b: Batch) => void
): ColumnDef<DataGridFeatures, Batch>[] {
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
      meta: { headerTitle: t.batches.columns.created, skeleton: <Skeleton className="h-4 w-32" /> },
    },
    {
      accessorKey: "input_filename",
      id: "input_filename",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <div className="flex min-w-0 flex-col">
          <button
            type="button"
            className="truncate text-left text-sm font-medium hover:underline"
            data-testid="batch-open"
            onClick={(event) => {
              // The row opens it too; one open per click.
              event.stopPropagation()
              onOpen(row.original)
            }}
          >
            {row.original.input_filename || t.batches.detail.title}
          </button>
          <span className="text-muted-foreground truncate font-mono text-xs" title={row.original.id}>
            {row.original.id}
          </span>
        </div>
      ),
      size: 190,
      enableSorting: false,
      meta: { headerTitle: t.batches.columns.batch, skeleton: <Skeleton className="h-8 w-36" /> },
    },
    {
      accessorKey: "status",
      id: "status",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <BatchStatusBadge status={row.original.status} />
      ),
      size: 110,
      enableSorting: false,
      meta: { headerTitle: t.batches.columns.status, skeleton: <Skeleton className="h-5 w-14" /> },
    },
    {
      id: "progress",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => <Progress batch={row.original} windowStart={windowStart} />,
      size: 190,
      enableSorting: false,
      meta: { headerTitle: t.batches.columns.progress, skeleton: <Skeleton className="h-6 w-40" /> },
    },
    {
      accessorKey: "endpoint",
      id: "endpoint",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="block truncate font-mono text-xs">{row.original.endpoint}</span>
      ),
      size: 170,
      enableSorting: false,
      meta: { headerTitle: t.batches.columns.endpoint, skeleton: <Skeleton className="h-4 w-28" /> },
    },
    {
      accessorKey: "project_name",
      id: "project_name",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="block truncate text-sm">{projectName(row.original.project_id, row.original.project_name) || "-"}</span>
      ),
      size: 112,
      enableSorting: false,
      meta: { headerTitle: t.batches.columns.project, skeleton: <Skeleton className="h-4 w-20" /> },
    },
    {
      accessorKey: "key_name",
      id: "key_name",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="text-muted-foreground block truncate text-sm">
          {displayKeyName(row.original.key_id, row.original.key_name)}
        </span>
      ),
      size: 112,
      enableSorting: false,
      meta: { headerTitle: t.batches.columns.key, skeleton: <Skeleton className="h-4 w-20" /> },
    },
    {
      id: "actions",
      header: "",
      cell: ({ row }) =>
        row.original.can_cancel ? (
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label={t.batches.cancelNamed(row.original.id)}
            title={t.batches.cancel}
            data-testid="batch-cancel"
            onClick={(event) => {
              event.stopPropagation()
              onCancel(row.original)
            }}
          >
            <CircleStopIcon aria-hidden="true" />
          </Button>
        ) : null,
      size: 52,
      enableSorting: false,
      enableResizing: false,
      meta: { skeleton: <Skeleton className="size-6" /> },
    },
  ]
}

function FilterSelect({
  value,
  label,
  options,
  onChange,
  testId,
}: {
  value: string
  label: string
  options: { value: string; label: string }[]
  onChange: (value: string) => void
  testId: string
}) {
  return (
    <Select value={value} onValueChange={(v) => onChange(v ?? "")} items={options}>
      <SelectTrigger size="sm" className="w-fit min-w-[140px]" aria-label={label} data-testid={testId}>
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
  )
}

export function BatchesPage() {
  const queryClient = useQueryClient()
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const isAdmin = me.data?.user.role === "admin"
  const mayCreate = isAdmin || me.data?.user.role === "member"
  const projects = useQuery({ queryKey: queryKeys.projects, queryFn: api.projects.list })
  const settings = useQuery({ queryKey: queryKeys.batchSettings, queryFn: api.batches.settings })
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [cancelling, setCancelling] = useState<Batch | null>(null)
  const [creating, setCreating] = useState(false)
  const [viewing, setViewing] = useState("")
  const [detailOpen, setDetailOpen] = useState(false)
  const openDetail = useCallback((b: { id: string }) => {
    setViewing(b.id)
    setDetailOpen(true)
  }, [])
  const [projectId, setProjectId] = useState("")
  const [status, setStatus] = useState("")
  const [pagination, setPagination] = useState<PaginationState>({ pageIndex: 0, pageSize: 50 })

  const params: BatchQuery = {
    page: pagination.pageIndex + 1,
    page_size: pagination.pageSize,
    project_id: projectId || undefined,
    status: (status || undefined) as BatchStatus | undefined,
  }
  const batches = useQuery({
    queryKey: queryKeys.batches(params),
    queryFn: () => api.batches.list(params),
    placeholderData: keepPreviousData,
    refetchInterval: (q) => (q.state.data?.items.some((b) => isActive(b.status)) ? 5000 : 30_000),
  })
  const cancel = useMutation({
    mutationFn: (b: Batch) => api.batches.cancel(b.id),
    onSuccess: () => {
      setCancelling(null)
      toast.success(t.batches.cancelRequested)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
    onSettled: () => queryClient.invalidateQueries({ queryKey: ["batches"] }),
  })

  const windowStart = settings.data?.window_start ?? ""
  const columns = useMemo(() => buildColumns(windowStart, openDetail, setCancelling), [windowStart, openDetail])
  const items = useMemo(() => batches.data?.items ?? [], [batches.data])
  const total = batches.data?.total ?? 0
  const table = useTable({
    features: dataGridFeatures,
    columns,
    data: items,
    getRowId: (row) => row.id,
    manualPagination: true,
    rowCount: total,
    state: { pagination },
    onPaginationChange: setPagination,
  })

  const projectOptions = [
    { value: "", label: t.batches.allProjects },
    ...(projects.data?.items ?? []).map((p) => ({ value: p.id, label: projectName(p.id, p.name) })),
  ]
  const filterBy = (set: (v: string) => void) => (value: string) => {
    set(value)
    setPagination((p) => ({ ...p, pageIndex: 0 }))
  }
  const cfg = settings.data
  const off = cfg?.enabled === false
  const filtered = projectId !== "" || status !== ""
  const isEmpty = batches.isSuccess && total === 0 && !filtered

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader
        title={t.batches.title}
        badge={
          off ? (
            <Badge variant="secondary">{t.batches.off}</Badge>
          ) : cfg?.window_start ? (
            <Badge variant="secondary">{t.batches.windowBadge(cfg.window_start, cfg.window_end)}</Badge>
          ) : null
        }
        actions={
          <>
            <FilterSelect
              value={projectId}
              label={t.batches.columns.project}
              options={projectOptions}
              onChange={filterBy(setProjectId)}
              testId="batch-project-filter"
            />
            <FilterSelect
              value={status}
              label={t.batches.columns.status}
              options={STATUS_OPTIONS}
              onChange={filterBy(setStatus)}
              testId="batch-status-filter"
            />
            {isAdmin && !(isEmpty && off) ? (
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={!cfg}
                data-testid="batch-settings-open"
                onClick={() => setSettingsOpen(true)}
              >
                <SettingsIcon data-icon="inline-start" aria-hidden="true" />
                {t.batches.settings}
              </Button>
            ) : null}
            {mayCreate && cfg?.enabled && !isEmpty ? (
              <Button type="button" size="sm" data-testid="batch-create-open" onClick={() => setCreating(true)}>
                <PlusIcon data-icon="inline-start" aria-hidden="true" />
                {t.batches.create.title}
              </Button>
            ) : null}
          </>
        }
      />

      {batches.isError || settings.isError ? (
        <RegionError
          error={(batches.error ?? settings.error)!}
          onRetry={() => {
            void batches.refetch()
            void settings.refetch()
          }}
        />
      ) : isEmpty ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ListChecksIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{off ? t.batches.offTitle : t.batches.emptyTitle}</EmptyTitle>
            <EmptyDescription>
              {off
                ? isAdmin
                  ? t.batches.offAdmin
                  : t.batches.offMember
                : t.batches.emptyDescription}
            </EmptyDescription>
          </EmptyHeader>
          {off && !isAdmin ? null : (
            <EmptyContent>
              {off ? (
                <Button size="sm" onClick={() => setSettingsOpen(true)}>
                  {t.batches.settings}
                </Button>
              ) : mayCreate ? (
                <Button size="sm" onClick={() => setCreating(true)}>
                  {t.batches.create.title}
                </Button>
              ) : (
                <Button size="sm" variant="outline" nativeButton={false} render={<Link to="/integration" />}>
                  {t.logs.emptyAction}
                </Button>
              )}
            </EmptyContent>
          )}
        </Empty>
      ) : (
        <DataGrid
          table={table}
          isLoading={batches.isPending}
          loadingMode="skeleton"
          recordCount={total}
          emptyMessage={t.batches.emptyFiltered}
          onRowClick={openDetail}
          i18n={{ labels: dataGridLabels }}
          tableLayout={{ columnsResizable: true, headerSticky: true, dense: true }}
        >
          <Frame variant="default" spacing="sm" className="w-full">
            <FramePanel className="p-0! shadow-none!">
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

      {cfg ? (
        <BatchSettingsSheet settings={cfg} open={settingsOpen} onOpenChange={setSettingsOpen} />
      ) : null}
      <BatchCreateSheet open={creating} projectId={projectId} onOpenChange={setCreating} onCreated={openDetail} />
      <BatchDetailSheet
        batchId={viewing}
        open={detailOpen}
        windowStart={windowStart}
        onClose={() => setDetailOpen(false)}
        onOpen={setViewing}
      />
      <ConfirmDeleteDialog
        open={cancelling !== null}
        title={t.batches.cancelTitle}
        description={t.batches.cancelDescription}
        confirmLabel={t.batches.cancel}
        pending={cancel.isPending}
        onConfirm={() => cancelling && cancel.mutate(cancelling)}
        onOpenChange={(open) => !open && setCancelling(null)}
      />
    </div>
  )
}
