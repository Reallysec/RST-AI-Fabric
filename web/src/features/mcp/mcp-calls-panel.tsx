// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { keepPreviousData, useQuery } from "@tanstack/react-query"
import { useTable, type ColumnDef, type PaginationState } from "@tanstack/react-table"
import { FileTextIcon, RefreshCwIcon } from "lucide-react"
import { useMemo, useState } from "react"

import { RegionError } from "@/components/region-error"
import { Badge, type BadgeProps } from "@/components/reui/badge"
import { CodeBlock, CodeBlockCopyButton } from "@/components/reui/code-block/code-block"
import { DataGrid, dataGridFeatures, type DataGridFeatures } from "@/components/reui/data-grid/data-grid"
import { DataGridColumnHeader } from "@/components/reui/data-grid/data-grid-column-header"
import { DataGridPagination } from "@/components/reui/data-grid/data-grid-pagination"
import { DataGridScrollArea } from "@/components/reui/data-grid/data-grid-scroll-area"
import { DataGridTable } from "@/components/reui/data-grid/data-grid-table"
import { Frame, FrameFooter, FramePanel } from "@/components/reui/frame"
import { Button } from "@/components/ui/button"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Skeleton } from "@/components/ui/skeleton"
import { api, queryKeys, type McpCall, type McpCallStatus, type McpServer } from "@/lib/api"
import { formatDateTime, formatMs } from "@/lib/format"
import { dataGridLabels, projectName, t } from "@/lib/strings"

const STATUS_VARIANT: Record<McpCallStatus, BadgeProps["variant"]> = {
  ok: "success-light",
  tool_error: "warning-light",
  error: "destructive-light",
  denied: "warning-light",
  canceled: "secondary",
}

const ALL = "all"
const STATUS_OPTIONS = [
  { value: ALL, label: t.mcp.calls.allStatus },
  ...(Object.keys(STATUS_VARIANT) as McpCallStatus[]).map((s) => ({ value: s as string, label: t.mcp.calls.status[s] })),
]

function formatSize(bytes: number) {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / 1024 / 1024).toFixed(1)} MB`
}

function buildColumns(onArguments: (call: McpCall) => void): ColumnDef<DataGridFeatures, McpCall>[] {
  return [
    {
      accessorKey: "created_at",
      id: "created_at",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => <span className="text-xs tabular-nums">{formatDateTime(row.original.created_at)}</span>,
      size: 160,
      meta: { headerTitle: t.mcp.calls.columns.time, skeleton: <Skeleton className="h-4 w-28" /> },
    },
    {
      accessorKey: "tool",
      id: "tool",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="truncate font-mono text-xs font-medium">{row.original.tool}</span>
          <span className="text-muted-foreground truncate font-mono text-xs">{row.original.server_name}</span>
        </div>
      ),
      size: 200,
      meta: { headerTitle: t.mcp.calls.columns.tool, skeleton: <Skeleton className="h-8 w-28" /> },
    },
    {
      accessorKey: "key_name",
      id: "key_name",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="truncate text-sm">{row.original.key_name || "-"}</span>
          <span className="text-muted-foreground truncate text-xs">{projectName(row.original.project_id, row.original.project_name)}</span>
        </div>
      ),
      size: 170,
      meta: { headerTitle: t.mcp.calls.columns.key, skeleton: <Skeleton className="h-8 w-24" /> },
    },
    {
      accessorKey: "status",
      id: "status",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <div className="flex min-w-0 flex-col items-start gap-0.5">
          <Badge variant={STATUS_VARIANT[row.original.status]}>{t.mcp.calls.status[row.original.status]}</Badge>
          {row.original.error ? (
            <span className="text-muted-foreground max-w-full truncate text-xs" title={row.original.error}>
              {row.original.error}
            </span>
          ) : null}
        </div>
      ),
      size: 190,
      meta: { headerTitle: t.mcp.calls.columns.status, skeleton: <Skeleton className="h-5 w-14" /> },
    },
    {
      accessorKey: "duration_ms",
      id: "duration_ms",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => <span className="text-xs tabular-nums">{formatMs(row.original.duration_ms)}</span>,
      size: 90,
      meta: { headerTitle: t.mcp.calls.columns.duration, skeleton: <Skeleton className="h-4 w-12" /> },
    },
    {
      accessorKey: "response_bytes",
      id: "size",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="text-xs tabular-nums">
          {formatSize(row.original.request_bytes)} / {formatSize(row.original.response_bytes)}
        </span>
      ),
      size: 150,
      meta: { headerTitle: t.mcp.calls.columns.size, skeleton: <Skeleton className="h-4 w-20" /> },
    },
    {
      id: "actions",
      header: "",
      cell: ({ row }) =>
        row.original.has_arguments ? (
          <Button
            type="button"
            size="icon"
            variant="ghost"
            className="size-7"
            aria-label={t.mcp.calls.arguments}
            title={t.mcp.calls.arguments}
            onClick={() => onArguments(row.original)}
            data-testid="mcp-call-arguments"
          >
            <FileTextIcon aria-hidden="true" />
          </Button>
        ) : null,
      size: 56,
      enableResizing: false,
      meta: { skeleton: <Skeleton className="h-6 w-6" /> },
    },
  ]
}

function prettyJSON(text: string) {
  try {
    return JSON.stringify(JSON.parse(text), null, 2)
  } catch {
    return text // cut off at the size limit
  }
}

function ArgumentsSheet({ call, onClose }: { call: McpCall | null; onClose: () => void }) {
  const args = useQuery({
    queryKey: queryKeys.mcpCallArguments(call?.id ?? 0),
    queryFn: () => api.mcp.callArguments(call?.id ?? 0),
    enabled: call !== null,
    // Every read is audited, so do not repeat it in the background.
    staleTime: Infinity,
  })
  return (
    <Sheet open={call !== null} onOpenChange={(open) => !open && onClose()}>
      <SheetContent className="w-full gap-0 sm:max-w-lg">
        <SheetHeader>
          <SheetTitle className="font-mono break-all">{call?.tool}</SheetTitle>
          <SheetDescription>{call ? formatDateTime(call.created_at) : ""}</SheetDescription>
        </SheetHeader>
        <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto px-4 py-2">
          {args.isError ? (
            <RegionError error={args.error} onRetry={() => args.refetch()} />
          ) : args.data ? (
            <>
              {args.data.truncated ? (
                <p className="text-muted-foreground text-xs">{t.mcp.calls.truncated}</p>
              ) : null}
              <CodeBlock code={prettyJSON(args.data.arguments)} language="json" wrap>
                <CodeBlockCopyButton labels={{ copy: t.common.copy, copied: t.common.copied }} />
              </CodeBlock>
            </>
          ) : (
            <Skeleton className="h-32 w-full" />
          )}
        </div>
      </SheetContent>
    </Sheet>
  )
}

export function McpCallsPanel({ servers }: { servers: McpServer[] }) {
  const [serverId, setServerId] = useState(ALL)
  const [status, setStatus] = useState(ALL)
  const [pagination, setPagination] = useState<PaginationState>({ pageIndex: 0, pageSize: 50 })
  const [detail, setDetail] = useState<McpCall | null>(null)

  const params = {
    page: pagination.pageIndex + 1,
    page_size: pagination.pageSize,
    server_id: serverId === ALL ? undefined : serverId,
    status: status === ALL ? undefined : (status as McpCallStatus),
  }
  const calls = useQuery({
    queryKey: queryKeys.mcpCalls(params),
    queryFn: () => api.mcp.calls(params),
    placeholderData: keepPreviousData,
  })
  const columns = useMemo(() => buildColumns(setDetail), [])
  const items = useMemo(() => calls.data?.items ?? [], [calls.data])
  const total = calls.data?.total ?? 0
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
  const serverOptions = [
    { value: ALL, label: t.mcp.calls.allServers },
    ...servers.map((s) => ({ value: s.id, label: s.name })),
  ]
  const filters = [
    { id: "server", label: t.mcp.calls.columns.tool, value: serverId, set: setServerId, options: serverOptions },
    { id: "status", label: t.mcp.calls.columns.status, value: status, set: setStatus, options: STATUS_OPTIONS },
  ]

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        {filters.map((f) => (
          <Select
            key={f.id}
            value={f.value}
            onValueChange={(v) => {
              f.set(String(v))
              setPagination((p) => ({ ...p, pageIndex: 0 }))
            }}
            items={f.options}
          >
            <SelectTrigger size="sm" className="w-fit min-w-[140px]" aria-label={f.options[0].label} data-testid={`mcp-calls-${f.id}`}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent alignItemWithTrigger={false}>
              {f.options.map((o) => (
                <SelectItem key={o.value} value={o.value}>
                  {o.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        ))}
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="ml-auto"
          disabled={calls.isFetching}
          onClick={() => calls.refetch()}
        >
          <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
          {t.common.refresh}
        </Button>
      </div>

      {calls.isError ? (
        <RegionError error={calls.error} onRetry={() => calls.refetch()} />
      ) : (
        <DataGrid
          table={table}
          isLoading={calls.isPending}
          loadingMode="skeleton"
          recordCount={total}
          emptyMessage={t.mcp.calls.empty}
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
      <ArgumentsSheet call={detail} onClose={() => setDetail(null)} />
    </div>
  )
}
