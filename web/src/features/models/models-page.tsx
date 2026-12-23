// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import {
  useTable,
  type ColumnDef,
  type SortingState,
} from "@tanstack/react-table"
import {
  CheckIcon,
  CopyIcon,
  LayersIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlugZapIcon,
  PlusIcon,
  PowerIcon,
  PowerOffIcon,
  Trash2Icon,
} from "lucide-react"
import { useMemo, useState } from "react"
import { toast } from "sonner"

import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog"
import { EngineStats } from "@/components/engine-stats"
import { useCanWrite } from "@/hooks/use-can-write"
import { useCopyToClipboard } from "@/hooks/use-copy-to-clipboard"
import { PageHeader } from "@/components/page-header"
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
import { Frame, FramePanel } from "@/components/reui/frame"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty"
import { Skeleton } from "@/components/ui/skeleton"
import { api, isLicenseRequired, queryKeys, type Model, type Upstream } from "@/lib/api"
import { formatDate, formatMs, formatNumber } from "@/lib/format"
import { dataGridLabels, t } from "@/lib/strings"

import { ModelFormSheet } from "./model-form-sheet"

type Actions = {
  onEdit: (m: Model) => void
  onToggle: (m: Model) => void
  onTest: (m: Model) => void
  onDelete: (m: Model) => void
  testingId: string | null
  canWrite: boolean
}

export function UpstreamStatus({ upstream }: { upstream: Upstream }) {
  if (!upstream.enabled) return <Badge variant="secondary">{t.models.upstreamDisabled}</Badge>
  if (upstream.auto_state)
    return <Badge variant="secondary">{t.models.autoscale.state[upstream.auto_state]}</Badge>
  return upstream.healthy ? (
    <Badge variant="success-light">{t.models.healthy}</Badge>
  ) : (
    <Badge variant="destructive-light">{t.models.unhealthy}</Badge>
  )
}

/**
 * One line per model instead of one per upstream: the addresses take the widest
 * column and are on the detail page anyway (audit U18).
 */
function UpstreamSummary({ upstreams }: { upstreams: Upstream[] }) {
  if (upstreams.length === 0) return <span className="text-muted-foreground text-xs">-</span>
  const active = upstreams.filter((u) => u.enabled && !u.auto_state)
  const healthy = active.filter((u) => u.healthy).length
  const inflight = upstreams.reduce((sum, u) => sum + u.inflight, 0)
  const engines = active.flatMap((u) => (u.engine ? [u.engine] : []))
  const engine = engines.length
    ? {
        running: engines.reduce((sum, e) => sum + e.running, 0),
        waiting: engines.reduce((sum, e) => sum + e.waiting, 0),
        // the fullest cache is the one that starts queueing first
        kv_cache_usage: Math.max(...engines.map((e) => e.kv_cache_usage)),
      }
    : null
  let status
  if (active.length === 0) status = <UpstreamStatus upstream={upstreams[0]} />
  else if (upstreams.length === 1) status = <UpstreamStatus upstream={active[0]} />
  else
    status = (
      <Badge
        variant={healthy === active.length ? "success-light" : healthy === 0 ? "destructive-light" : "warning-light"}
        className="tabular-nums"
      >
        {t.models.healthyCount(healthy, active.length)}
      </Badge>
    )
  return (
    <div className="flex min-w-0 flex-col gap-0.5 py-0.5">
      <div className="flex min-w-0 items-center gap-1.5">
        {status}
        {inflight > 0 ? (
          <Badge variant="info-light" className="shrink-0 tabular-nums">
            {t.models.inflight(formatNumber(inflight))}
          </Badge>
        ) : null}
      </div>
      {engine ? <EngineStats engine={engine} /> : null}
    </div>
  )
}

function price(value: number) {
  return value.toFixed(value % 1 === 0 ? 0 : 2)
}

function buildColumns(actions: Actions): ColumnDef<DataGridFeatures, Model>[] {
  return [
    {
      accessorKey: "name",
      id: "name",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <div className="flex min-w-0 flex-col gap-1">
          <Link
            to="/models/$modelId"
            params={{ modelId: row.original.id }}
            className="text-foreground truncate font-mono text-sm font-medium hover:underline"
          >
            {row.original.name}
          </Link>
          {row.original.aliases?.length ? (
            <span
              className="text-muted-foreground truncate font-mono text-xs"
              title={row.original.aliases.join(", ")}
            >
              {t.models.aliasesLabel(row.original.aliases.join(", "))}
            </span>
          ) : null}
          {row.original.fallback_models?.length ? (
            <Badge variant="outline" className="w-fit font-mono">
              {t.models.fallbackLabel(row.original.fallback_models.join(" → "))}
            </Badge>
          ) : null}
        </div>
      ),
      size: 220,
      enableSorting: true,
      meta: { headerTitle: t.models.columns.name, skeleton: <Skeleton className="h-4 w-32" /> },
    },
    {
      id: "upstream",
      accessorFn: (row) => row.upstreams.length,
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => <UpstreamSummary upstreams={row.original.upstreams} />,
      size: 260,
      enableSorting: false,
      meta: {
        headerTitle: t.models.columns.upstream,
        skeleton: (
          <div className="flex flex-col gap-0.5">
            <Skeleton className="h-3.5 w-48" />
            <Skeleton className="h-3 w-24" />
          </div>
        ),
      },
    },
    {
      accessorKey: "enabled",
      id: "enabled",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) =>
        row.original.enabled ? (
          <Badge variant="success-light">{t.common.enabled}</Badge>
        ) : (
          <Badge variant="secondary">{t.common.disabled}</Badge>
        ),
      size: 90,
      enableSorting: true,
      meta: { headerTitle: t.models.columns.status, skeleton: <Skeleton className="h-5 w-12" /> },
    },
    {
      accessorKey: "max_concurrency",
      id: "max_concurrency",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <div className="flex flex-col gap-1">
          <span className="text-xs tabular-nums">
            {row.original.max_concurrency > 0
              ? formatNumber(row.original.max_concurrency)
              : t.common.unlimited}
          </span>
          {row.original.priority_scheduling ? (
            <Badge variant="primary-light" className="w-fit">
              {t.models.priorityScheduling}
            </Badge>
          ) : null}
        </div>
      ),
      size: 120,
      enableSorting: true,
      meta: {
        headerTitle: t.models.columns.concurrency,
        skeleton: <Skeleton className="h-4 w-12" />,
      },
    },
    {
      id: "price",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="text-muted-foreground text-xs tabular-nums">
          {t.models.priceValue(price(row.original.input_price), price(row.original.output_price))}
        </span>
      ),
      size: 190,
      enableSorting: false,
      meta: { headerTitle: t.models.columns.price, skeleton: <Skeleton className="h-4 w-28" /> },
    },
    {
      accessorKey: "created_at",
      id: "created_at",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="text-muted-foreground text-xs tabular-nums">
          {formatDate(row.original.created_at)}
        </span>
      ),
      size: 110,
      enableSorting: true,
      meta: { headerTitle: t.models.columns.createdAt, skeleton: <Skeleton className="h-4 w-20" /> },
    },
    {
      id: "actions",
      header: "",
      cell: ({ row }) => (
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                type="button"
                size="icon"
                variant="ghost"
                className="size-7"
                aria-label={t.common.actionsFor(row.original.name)}
                  data-testid="row-actions"
              />
            }
          >
            <MoreHorizontalIcon aria-hidden="true" />
          </DropdownMenuTrigger>
          <DropdownMenuContent side="bottom" align="end" className="min-w-40">
            <DropdownMenuGroup>
              {/* Testing an upstream is admin-only on the server. */}
              {actions.canWrite ? (
                <DropdownMenuItem
                  disabled={actions.testingId === row.original.id}
                  onClick={() => actions.onTest(row.original)}
                >
                  <PlugZapIcon aria-hidden="true" />
                  {actions.testingId === row.original.id ? t.models.testing : t.models.test}
                </DropdownMenuItem>
              ) : null}
              <DropdownMenuItem disabled={!actions.canWrite} onClick={() => actions.onEdit(row.original)}>
                <PencilIcon aria-hidden="true" />
                {t.common.edit}
              </DropdownMenuItem>
              <DropdownMenuItem disabled={!actions.canWrite} onClick={() => actions.onToggle(row.original)}>
                {row.original.enabled ? (
                  <PowerOffIcon aria-hidden="true" />
                ) : (
                  <PowerIcon aria-hidden="true" />
                )}
                {row.original.enabled ? t.common.disable : t.common.enable}
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem variant="destructive" disabled={!actions.canWrite} onClick={() => actions.onDelete(row.original)}>
                <Trash2Icon aria-hidden="true" />
                {t.common.delete}
              </DropdownMenuItem>
            </DropdownMenuGroup>
          </DropdownMenuContent>
        </DropdownMenu>
      ),
      size: 50,
      enableSorting: false,
      enableResizing: false,
      meta: { skeleton: <Skeleton className="size-7" /> },
    },
  ]
}

/** Where business systems should call: the gateway, never the backends listed below. */
function GatewayUrlLine() {
  const { copyToClipboard, isCopied } = useCopyToClipboard()
  const url = `${window.location.origin}/v1`
  return (
    <div className="-mt-3 flex flex-col gap-1 text-sm" data-testid="gateway-url">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-muted-foreground">{t.models.callHintTitle}</span>
        <code className="bg-muted rounded px-1.5 py-0.5 font-mono text-xs">{url}</code>
        <Button
          type="button"
          size="icon-xs"
          variant="ghost"
          aria-label={isCopied ? t.common.copied : t.common.copy}
          onClick={() => void copyToClipboard(url)}
        >
          {isCopied ? <CheckIcon aria-hidden="true" /> : <CopyIcon aria-hidden="true" />}
        </Button>
        <Link to="/integration" className="text-foreground text-xs font-medium underline underline-offset-4">
          {t.models.callHintDocs}
        </Link>
      </div>
      <p className="text-muted-foreground text-xs">{t.models.callHint}</p>
    </div>
  )
}

export function ModelsPage() {
  const queryClient = useQueryClient()
  const models = useQuery({ queryKey: queryKeys.models, queryFn: api.models.list })
  const { canWrite, isAdmin, hidesModels } = useCanWrite()

  const [sheetOpen, setSheetOpen] = useState(false)
  const [editing, setEditing] = useState<Model | null>(null)
  const [deleting, setDeleting] = useState<Model | null>(null)
  const [sorting, setSorting] = useState<SortingState>([{ id: "name", desc: false }])

  const toggle = useMutation({
    mutationFn: (m: Model) => api.models.update(m.id, { enabled: !m.enabled }),
    onSuccess: ({ model }) => {
      queryClient.invalidateQueries({ queryKey: queryKeys.models })
      toast.success(model.enabled ? t.models.enabledToast : t.models.disabledToast)
    },
  })

  const test = useMutation({
    mutationFn: (m: Model) => api.models.test(m.id),
    onSuccess: ({ results }, m) => {
      const ok = results.filter((r) => r.ok).length
      const lines = (
        <ul className="flex flex-col gap-0.5">
          {results.map((r) => (
            <li key={r.upstream_id} className="break-all">
              {r.ok ? "✓" : "✗"} {r.url} · {r.ok ? formatMs(r.latency_ms) : (r.error ?? t.models.testFailed)}
              {r.max_model_len ? ` · ${t.models.testContext(formatNumber(r.max_model_len))}` : null}
            </li>
          ))}
        </ul>
      )
      const title = t.common.withDetail(m.name, t.models.testSummary(ok, results.length))
      if (results.length > 0 && ok === results.length) toast.success(title, { description: lines })
      else toast.error(title, { description: lines })
      queryClient.invalidateQueries({ queryKey: queryKeys.models })
    },
    onError: (error) => toast.error(t.models.testFailed, { description: error.message }),
  })

  const remove = useMutation({
    mutationFn: (m: Model) => api.models.remove(m.id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.models })
      setDeleting(null)
      toast.success(t.common.deleted)
    },
    onError: (error) => {
      if (!isLicenseRequired(error))
        toast.error(t.common.requestFailed, { description: error.message })
    },
  })

  const testingId = test.isPending ? (test.variables?.id ?? null) : null
  const columns = useMemo(
    () =>
      buildColumns({
        onEdit: (m) => {
          setEditing(m)
          setSheetOpen(true)
        },
        onToggle: (m) => toggle.mutate(m),
        onTest: (m) => test.mutate(m),
        onDelete: (m) => setDeleting(m),
        testingId,
        canWrite: isAdmin,
      }),
    [toggle.mutate, test.mutate, testingId, isAdmin]
  )

  const rows = useMemo(() => models.data?.items ?? [], [models.data])
  const table = useTable({
    features: dataGridFeatures,
    columns,
    data: rows,
    getRowId: (row) => row.id,
    state: { sorting },
    onSortingChange: setSorting,
  })

  const createButton = (
    <Button
      type="button"
      size="sm"
      disabled={!canWrite}
      onClick={() => {
        setEditing(null)
        setSheetOpen(true)
      }}
    >
      <PlusIcon data-icon="inline-start" aria-hidden="true" />
      {t.models.create}
    </Button>
  )

  // Model configuration is not visible to project members and auditors.
  if (hidesModels) {
    return (
      <Empty className="min-h-[60svh]">
        <EmptyHeader>
          <EmptyTitle>{t.errors.notFoundTitle}</EmptyTitle>
          <EmptyDescription>{t.errors.notFoundDescription}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  }

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader
        title={t.models.title}
        count={models.isSuccess ? rows.length : undefined}
        actions={isAdmin && rows.length > 0 ? createButton : undefined}
      />

      <GatewayUrlLine />

      {models.isError ? (
        <RegionError error={models.error} onRetry={() => models.refetch()} />
      ) : models.isSuccess && rows.length === 0 ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <LayersIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.models.emptyTitle}</EmptyTitle>
            <EmptyDescription>
              {t.models.emptyDescription}
            </EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            {canWrite ? createButton : null}
          </EmptyContent>
        </Empty>
      ) : (
        <DataGrid
          table={table}
          isLoading={models.isPending}
          loadingMode="skeleton"
          recordCount={rows.length}
          i18n={{ labels: dataGridLabels }}
          tableLayout={{ columnsResizable: true, headerSticky: true, dense: true }}
        >
          <Frame variant="default" spacing="sm" className="w-full">
            <FramePanel className="p-0! shadow-none!">
              <DataGridScrollArea>
                <DataGridTable />
              </DataGridScrollArea>
            </FramePanel>
          </Frame>
        </DataGrid>
      )}

      <ModelFormSheet
        open={sheetOpen}
        onOpenChange={setSheetOpen}
        editing={editing}
        models={rows}
      />

      <ConfirmDeleteDialog
        open={deleting !== null}
        title={deleting ? t.models.deleteTitle(deleting.name) : ""}
        description={t.models.deleteDescription}
        pending={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting)}
        onOpenChange={(open) => {
          if (!open) setDeleting(null)
        }}
      />
    </div>
  )
}
