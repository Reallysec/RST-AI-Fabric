// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import {
  useTable,
  type ColumnDef,
  type PaginationState,
} from "@tanstack/react-table"
import {
  BellIcon,
  BellOffIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  SendIcon,
  Trash2Icon,
} from "lucide-react"
import { useCallback, useMemo, useState } from "react"
import { toast } from "sonner"

import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog"
import { PageHeader } from "@/components/page-header"
import { RegionError } from "@/components/region-error"
import { Alert, AlertAction, AlertDescription } from "@/components/reui/alert"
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
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import {
  api,
  queryKeys,
  type AlertEvent,
  type Channel,
} from "@/lib/api"
import { formatDate, formatDateTime } from "@/lib/format"
import { dataGridLabels, t } from "@/lib/strings"

import { ChannelFormSheet } from "./channel-form-sheet"
import { isDirty, RulesSection, type RulesDraft } from "./rules-section"

/* ---------- channels ---------- */

type ChannelActions = {
  onEdit: (c: Channel) => void
  onTest: (c: Channel) => void
  onToggle: (c: Channel, enabled: boolean) => void
  onDelete: (c: Channel) => void
  testingId: string | null
}

function channelColumns(a: ChannelActions): ColumnDef<DataGridFeatures, Channel>[] {
  return [
    {
      accessorKey: "name",
      id: "name",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="truncate text-sm font-medium">{row.original.name}</span>
      ),
      size: 180,
      meta: { headerTitle: t.alerts.columns.name, skeleton: <Skeleton className="h-4 w-24" /> },
    },
    {
      accessorKey: "type",
      id: "type",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => <Badge variant="secondary">{t.alerts.type[row.original.type]}</Badge>,
      size: 110,
      meta: { headerTitle: t.alerts.columns.type, skeleton: <Skeleton className="h-5 w-14" /> },
    },
    {
      accessorKey: "target",
      id: "target",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span
          className="text-muted-foreground block truncate font-mono text-xs"
          title={row.original.target}
        >
          {row.original.target}
        </span>
      ),
      minSize: 200,
      size: 320,
      meta: { headerTitle: t.alerts.columns.target, skeleton: <Skeleton className="h-4 w-40" /> },
    },
    {
      accessorKey: "enabled",
      id: "enabled",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <Switch
          size="sm"
          checked={row.original.enabled}
          onCheckedChange={(checked) => a.onToggle(row.original, checked)}
          aria-label={t.alerts.columns.enabled}
        />
      ),
      size: 80,
      meta: { headerTitle: t.alerts.columns.enabled, skeleton: <Skeleton className="h-4 w-8" /> },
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
      meta: { headerTitle: t.alerts.columns.createdAt, skeleton: <Skeleton className="h-4 w-20" /> },
    },
    {
      id: "actions",
      header: "",
      cell: ({ row }) => (
        <div className="flex items-center justify-end gap-1">
          <Button
            type="button"
            variant="ghost"
            size="sm"
            disabled={a.testingId === row.original.id}
            onClick={() => a.onTest(row.original)}
          >
            {a.testingId === row.original.id ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <SendIcon data-icon="inline-start" aria-hidden="true" />
            )}
            {t.alerts.test}
          </Button>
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
            <DropdownMenuContent side="bottom" align="end" className="min-w-32">
              <DropdownMenuGroup>
                <DropdownMenuItem onClick={() => a.onEdit(row.original)}>
                  <PencilIcon aria-hidden="true" />
                  {t.common.edit}
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuItem variant="destructive" onClick={() => a.onDelete(row.original)}>
                  <Trash2Icon aria-hidden="true" />
                  {t.common.delete}
                </DropdownMenuItem>
              </DropdownMenuGroup>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      ),
      size: 150,
      enableResizing: false,
      meta: { skeleton: <Skeleton className="h-6 w-20" /> },
    },
  ]
}

function AddChannelButton({ onClick }: { onClick: () => void }) {
  return (
    <Button type="button" size="sm" onClick={onClick}>
      <PlusIcon data-icon="inline-start" aria-hidden="true" />
      {t.alerts.addChannel}
    </Button>
  )
}

function ChannelsSection({ onAdd, onEdit }: { onAdd: () => void; onEdit: (channel: Channel) => void }) {
  const queryClient = useQueryClient()
  const channels = useQuery({ queryKey: queryKeys.alertChannels, queryFn: api.alerts.channels })
  const [deleting, setDeleting] = useState<Channel | null>(null)

  const invalidate = () => queryClient.invalidateQueries({ queryKey: queryKeys.alertChannels })

  const test = useMutation({
    mutationFn: (c: Channel) => api.alerts.testChannel(c.id),
    onSuccess: (res, c) => {
      if (res.ok) toast.success(t.alerts.testOk, { description: c.name })
      else toast.error(t.alerts.testFailed, { description: res.error ?? c.name })
      queryClient.invalidateQueries({ queryKey: ["alerts", "history"] })
    },
    onError: (error) => toast.error(t.alerts.testFailed, { description: error.message }),
  })
  const toggle = useMutation({
    mutationFn: ({ c, enabled }: { c: Channel; enabled: boolean }) =>
      api.alerts.updateChannel(c.id, { enabled }),
    onSuccess: ({ channel }) => {
      invalidate()
      toast.success(channel.enabled ? t.alerts.enabledToast : t.alerts.disabledToast)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })
  const remove = useMutation({
    mutationFn: (c: Channel) => api.alerts.removeChannel(c.id),
    onSuccess: () => {
      invalidate()
      setDeleting(null)
      toast.success(t.common.deleted)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  const testingId = test.isPending ? (test.variables?.id ?? null) : null
  const columns = useMemo(
    () =>
      channelColumns({
        onEdit,
        onTest: (c) => test.mutate(c),
        onToggle: (c, enabled) => toggle.mutate({ c, enabled }),
        onDelete: (c) => setDeleting(c),
        testingId,
      }),
    [onEdit, test.mutate, toggle.mutate, testingId]
  )
  const rows = useMemo(() => channels.data?.items ?? [], [channels.data])
  const table = useTable({
    features: dataGridFeatures,
    columns,
    data: rows,
    getRowId: (r) => r.id,
  })

  return (
    <Frame variant="default" spacing="sm" className="w-full">
      <FramePanel className="p-0! shadow-none!">
        {channels.isError ? (
          <div className="p-4">
            <RegionError error={channels.error} onRetry={() => channels.refetch()} />
          </div>
        ) : channels.isSuccess && rows.length === 0 ? (
          <Empty>
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <BellIcon aria-hidden="true" />
              </EmptyMedia>
              <EmptyTitle>{t.alerts.emptyChannels}</EmptyTitle>
              <EmptyDescription>{t.alerts.emptyChannelsDescription}</EmptyDescription>
            </EmptyHeader>
            <EmptyContent>
              <AddChannelButton onClick={onAdd} />
            </EmptyContent>
          </Empty>
        ) : (
          <DataGrid
            table={table}
            isLoading={channels.isPending}
            loadingMode="skeleton"
            recordCount={rows.length}
            i18n={{ labels: dataGridLabels }}
            tableLayout={{ columnsResizable: true, dense: true }}
          >
            <DataGridScrollArea>
              <DataGridTable />
            </DataGridScrollArea>
          </DataGrid>
        )}
      </FramePanel>

      <ConfirmDeleteDialog
        open={deleting !== null}
        title={deleting ? t.alerts.deleteTitle(deleting.name) : ""}
        description={t.alerts.deleteDescription}
        pending={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting)}
        onOpenChange={(open) => !open && setDeleting(null)}
      />
    </Frame>
  )
}

/* ---------- history ---------- */

const historyColumns: ColumnDef<DataGridFeatures, AlertEvent>[] = [
  {
    accessorKey: "created_at",
    id: "created_at",
    header: ({ column }) => <DataGridColumnHeader column={column} />,
    cell: ({ row }) => (
      <span className="text-xs tabular-nums">{formatDateTime(row.original.created_at)}</span>
    ),
    size: 160,
    meta: { headerTitle: t.alerts.columns.time, skeleton: <Skeleton className="h-4 w-32" /> },
  },
  {
    accessorKey: "kind",
    id: "kind",
    header: ({ column }) => <DataGridColumnHeader column={column} />,
    cell: ({ row }) => {
      const k = row.original.kind
      const variant =
        k === "upstream_up" || k === "node_online" || k === "standby_online" || k === "test"
          ? "success-light"
          : k === "budget_warn" || k === "license_expiring" || k === "balance_low"
            ? "warning-light"
            : "destructive-light"
      return <Badge variant={variant}>{t.alerts.kind[k] ?? k}</Badge>
    },
    size: 130,
    meta: { headerTitle: t.alerts.columns.kind, skeleton: <Skeleton className="h-5 w-16" /> },
  },
  {
    accessorKey: "title",
    id: "title",
    header: ({ column }) => <DataGridColumnHeader column={column} />,
    cell: ({ row }) => (
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="truncate text-sm">{row.original.title}</span>
        <span className="text-muted-foreground truncate text-xs" title={row.original.message}>
          {row.original.message}
        </span>
      </div>
    ),
    minSize: 220,
    size: 360,
    meta: { headerTitle: t.alerts.columns.titleCol, skeleton: <Skeleton className="h-8 w-48" /> },
  },
  {
    id: "channels",
    header: ({ column }) => <DataGridColumnHeader column={column} />,
    cell: ({ row }) => (
      <span className="text-muted-foreground block truncate text-xs">
        {row.original.channels.join(t.common.listSeparator) || "-"}
      </span>
    ),
    size: 160,
    meta: { headerTitle: t.alerts.columns.channels, skeleton: <Skeleton className="h-4 w-20" /> },
  },
  {
    id: "result",
    header: ({ column }) => <DataGridColumnHeader column={column} />,
    cell: ({ row }) =>
      row.original.error ? (
        <span title={row.original.error}>
          <Badge variant="destructive-light">{t.alerts.failed}</Badge>
        </span>
      ) : row.original.channels.length === 0 ? (
        <Badge variant="secondary">{t.alerts.notSent}</Badge>
      ) : (
        <Badge variant="success-light">{t.alerts.sent}</Badge>
      ),
    size: 90,
    meta: { headerTitle: t.alerts.columns.result, skeleton: <Skeleton className="h-5 w-12" /> },
  },
]

function HistorySection() {
  const [pagination, setPagination] = useState<PaginationState>({ pageIndex: 0, pageSize: 25 })
  const history = useQuery({
    queryKey: queryKeys.alertHistory(pagination.pageIndex + 1, pagination.pageSize),
    queryFn: () => api.alerts.history(pagination.pageIndex + 1, pagination.pageSize),
    placeholderData: keepPreviousData,
  })
  const total = history.data?.total ?? 0
  const items = useMemo(() => history.data?.items ?? [], [history.data])
  const table = useTable({
    features: dataGridFeatures,
    columns: historyColumns,
    data: items,
    getRowId: (r) => String(r.id),
    manualPagination: true,
    rowCount: total,
    state: { pagination },
    onPaginationChange: setPagination,
  })

  return (
    <Frame variant="default" spacing="sm" className="w-full">
      {history.isError ? (
        <FramePanel>
          <RegionError error={history.error} onRetry={() => history.refetch()} />
        </FramePanel>
      ) : (
        <DataGrid
          table={table}
          isLoading={history.isPending}
          loadingMode="skeleton"
          recordCount={total}
          emptyMessage={t.alerts.emptyHistory}
          i18n={{ labels: dataGridLabels }}
          tableLayout={{ columnsResizable: true, dense: true }}
        >
          <FramePanel className="p-0! shadow-none!">
            <DataGridScrollArea>
              <DataGridTable />
            </DataGridScrollArea>
          </FramePanel>
          <FrameFooter>
            <DataGridPagination sizes={[25, 50, 100]} />
          </FrameFooter>
        </DataGrid>
      )}
    </Frame>
  )
}

type AlertTab = "history" | "rules" | "channels"

export function AlertsPage() {
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const isAdmin = me.data?.user.role === "admin"
  const channels = useQuery({ queryKey: queryKeys.alertChannels, queryFn: api.alerts.channels, enabled: isAdmin })
  const rules = useQuery({ queryKey: queryKeys.alertRules, queryFn: api.alerts.rules, enabled: isAdmin })
  const [tab, setTab] = useState<AlertTab>("history")
  const [draft, setDraft] = useState<RulesDraft>({})
  const [sheetOpen, setSheetOpen] = useState(false)
  const [editing, setEditing] = useState<Channel | null>(null)

  const openSheet = useCallback((channel: Channel | null) => {
    setEditing(channel)
    setSheetOpen(true)
  }, [])
  const unheard = channels.isSuccess && !channels.data.items.some((channel) => channel.enabled)

  if (me.isSuccess && me.data.user.role !== "admin") {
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
        title={t.alerts.title}
        actions={
          tab === "channels" && channels.data && channels.data.items.length > 0 ? (
            <AddChannelButton onClick={() => openSheet(null)} />
          ) : undefined
        }
      />
      <Tabs value={tab} onValueChange={(value) => setTab(value as AlertTab)} className="gap-6">
        <TabsList>
          <TabsTrigger value="history">{t.alerts.tabs.history}</TabsTrigger>
          <TabsTrigger value="rules">
            {t.alerts.tabs.rules}
            {isDirty(draft, rules.data) ? (
              <span className="bg-warning size-1.5 rounded-full" role="img" aria-label={t.alerts.rules.unsaved} />
            ) : null}
          </TabsTrigger>
          <TabsTrigger value="channels">{t.alerts.tabs.channels}</TabsTrigger>
        </TabsList>
        {unheard && tab !== "channels" ? (
          <Alert variant="warning">
            <BellOffIcon aria-hidden="true" />
            <AlertDescription>{t.alerts.noChannel}</AlertDescription>
            <AlertAction>
              <Button type="button" variant="outline" size="sm" onClick={() => setTab("channels")}>
                {t.alerts.setUpChannel}
              </Button>
            </AlertAction>
          </Alert>
        ) : null}
        <TabsContent value="history">
          <HistorySection />
        </TabsContent>
        <TabsContent value="rules">
          <RulesSection draft={draft} onDraftChange={setDraft} />
        </TabsContent>
        <TabsContent value="channels">
          <ChannelsSection onAdd={() => openSheet(null)} onEdit={openSheet} />
        </TabsContent>
      </Tabs>
      <ChannelFormSheet open={sheetOpen} onOpenChange={setSheetOpen} editing={editing} />
    </div>
  )
}
