// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useTable, type ColumnDef } from "@tanstack/react-table"
import { ActivityIcon, MoreHorizontalIcon, PencilIcon, PlugIcon, PlusIcon, Trash2Icon, WrenchIcon } from "lucide-react"
import { useMemo, useState } from "react"
import { toast } from "sonner"

import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog"
import { PageHeader } from "@/components/page-header"
import { RegionError } from "@/components/region-error"
import { Badge } from "@/components/reui/badge"
import { DataGrid, dataGridFeatures, type DataGridFeatures } from "@/components/reui/data-grid/data-grid"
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { api, queryKeys, type McpServer } from "@/lib/api"
import { formatNumber } from "@/lib/format"
import { dataGridLabels, projectName, t } from "@/lib/strings"

import { McpCallsPanel } from "./mcp-calls-panel"
import { McpConnectDialog, McpTestDialog } from "./mcp-dialogs"
import { McpFormSheet } from "./mcp-form-sheet"

type Actions = {
  onConnect: (s: McpServer) => void
  onTest: (s: McpServer) => void
  onEdit: (s: McpServer) => void
  onDelete: (s: McpServer) => void
}

/** Admins get the row menu; members do not get the address column (the API leaves it empty). */
function buildColumns(
  a: Actions,
  role: string | undefined,
  projectNames: Map<string, string>
): ColumnDef<DataGridFeatures, McpServer>[] {
  const isAdmin = role === "admin"
  const columns: ColumnDef<DataGridFeatures, McpServer>[] = [
    {
      accessorKey: "name",
      id: "name",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="truncate font-mono text-sm font-medium">{row.original.name}</span>
          {row.original.description ? (
            <span className="text-muted-foreground truncate text-xs" title={row.original.description}>
              {row.original.description}
            </span>
          ) : null}
        </div>
      ),
      size: 220,
      meta: { headerTitle: t.mcp.columns.name, skeleton: <Skeleton className="h-8 w-24" /> },
    },
    {
      accessorKey: "url",
      id: "url",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="block truncate font-mono text-xs" title={row.original.url}>
          {row.original.url}
        </span>
      ),
      size: 240,
      meta: { headerTitle: t.mcp.columns.url, skeleton: <Skeleton className="h-4 w-36" /> },
    },
    {
      id: "projects",
      accessorFn: (s) => s.project_ids.length,
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => {
        const names = row.original.project_ids.map((p) => projectNames.get(p) ?? p).join(t.common.listSeparator)
        return names ? (
          <span className="block truncate text-sm" title={names}>
            {names}
          </span>
        ) : (
          <Badge variant="warning-light">{t.mcp.noProjects}</Badge>
        )
      },
      size: 180,
      meta: { headerTitle: t.mcp.columns.projects, skeleton: <Skeleton className="h-4 w-24" /> },
    },
    {
      id: "tools",
      accessorFn: (s) => s.allowed_tools?.length ?? -1,
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => {
        const tools = row.original.allowed_tools
        return (
          <span className="text-sm" title={tools?.join(t.common.listSeparator)}>
            {tools ? t.mcp.someTools(formatNumber(tools.length)) : t.mcp.allTools}
          </span>
        )
      },
      size: 110,
      meta: { headerTitle: t.mcp.columns.tools, skeleton: <Skeleton className="h-4 w-16" /> },
    },
    {
      accessorKey: "enabled",
      id: "enabled",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <Badge variant={row.original.enabled ? "success-light" : "secondary"}>
          {row.original.enabled ? t.common.enabled : t.common.disabled}
        </Badge>
      ),
      size: 90,
      meta: { headerTitle: t.mcp.columns.status, skeleton: <Skeleton className="h-5 w-12" /> },
    },
    {
      id: "actions",
      header: "",
      cell: ({ row }) => {
        const s = row.original
        return (
          <div className="flex items-center justify-end gap-1">
            <Button type="button" variant="ghost" size="sm" onClick={() => a.onConnect(s)} data-testid="mcp-connect-button">
              <PlugIcon data-icon="inline-start" aria-hidden="true" />
              {t.mcp.connect}
            </Button>
            {isAdmin ? (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <Button
                      type="button"
                      size="icon"
                      variant="ghost"
                      className="size-7"
                      aria-label={t.common.actionsFor(s.name)}
                      data-testid="row-actions"
                    />
                  }
                >
                  <MoreHorizontalIcon aria-hidden="true" />
                </DropdownMenuTrigger>
                <DropdownMenuContent side="bottom" align="end" className="min-w-44">
                  <DropdownMenuGroup>
                    <DropdownMenuItem onClick={() => a.onTest(s)}>
                      <ActivityIcon aria-hidden="true" />
                      {t.mcp.test}
                    </DropdownMenuItem>
                    <DropdownMenuItem onClick={() => a.onEdit(s)}>
                      <PencilIcon aria-hidden="true" />
                      {t.common.edit}
                    </DropdownMenuItem>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem variant="destructive" onClick={() => a.onDelete(s)}>
                      <Trash2Icon aria-hidden="true" />
                      {t.common.delete}
                    </DropdownMenuItem>
                  </DropdownMenuGroup>
                </DropdownMenuContent>
              </DropdownMenu>
            ) : null}
          </div>
        )
      },
      size: 130,
      enableResizing: false,
      meta: { skeleton: <Skeleton className="h-6 w-20" /> },
    },
  ]
  return role === "member" ? columns.filter((c) => c.id !== "url" && c.id !== "enabled") : columns
}

export function McpPage() {
  const queryClient = useQueryClient()
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const role = me.data?.user.role
  const isAdmin = role === "admin"
  const servers = useQuery({ queryKey: queryKeys.mcpServers, queryFn: api.mcp.list })
  const projects = useQuery({ queryKey: queryKeys.projects, queryFn: api.projects.list })

  const [formOpen, setFormOpen] = useState(false)
  const [editing, setEditing] = useState<McpServer | null>(null)
  const [deleting, setDeleting] = useState<McpServer | null>(null)
  const [connecting, setConnecting] = useState<McpServer | null>(null)
  const [testing, setTesting] = useState<McpServer | null>(null)

  const remove = useMutation({
    mutationFn: (s: McpServer) => api.mcp.remove(s.id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.mcpServers })
      toast.success(t.common.deleted)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
    onSettled: () => setDeleting(null),
  })

  const columns = useMemo(
    () =>
      buildColumns(
        {
          onConnect: setConnecting,
          onTest: setTesting,
          onEdit: (s) => {
            setEditing(s)
            setFormOpen(true)
          },
          onDelete: setDeleting,
        },
        role,
        new Map((projects.data?.items ?? []).map((p) => [p.id, projectName(p.id, p.name)]))
      ),
    [role, projects.data]
  )
  const rows = useMemo(() => servers.data?.items ?? [], [servers.data])
  const table = useTable({ features: dataGridFeatures, columns, data: rows, getRowId: (r) => r.id })

  const addButton = (
    <Button
      type="button"
      size="sm"
      onClick={() => {
        setEditing(null)
        setFormOpen(true)
      }}
      data-testid="mcp-add"
    >
      <PlusIcon data-icon="inline-start" aria-hidden="true" />
      {t.mcp.add}
    </Button>
  )

  const list = servers.isError ? (
    <RegionError error={servers.error} onRetry={() => servers.refetch()} />
  ) : servers.isSuccess && rows.length === 0 ? (
    <Empty className="border">
      <EmptyHeader>
        <EmptyMedia variant="icon">
          <WrenchIcon aria-hidden="true" />
        </EmptyMedia>
        <EmptyTitle>{t.mcp.emptyTitle}</EmptyTitle>
        <EmptyDescription>{role === "member" ? t.mcp.emptyMember : t.mcp.emptyDescription}</EmptyDescription>
      </EmptyHeader>
      {isAdmin ? <EmptyContent>{addButton}</EmptyContent> : null}
    </Empty>
  ) : (
    <DataGrid
      table={table}
      isLoading={servers.isPending}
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
  )

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader
        title={t.mcp.title}
        count={servers.data ? rows.length : undefined}
        actions={isAdmin && rows.length > 0 ? addButton : undefined}
      />
      {isAdmin ? (
        <Tabs defaultValue="servers" className="gap-6">
          <TabsList>
            <TabsTrigger value="servers">{t.mcp.tabServers}</TabsTrigger>
            <TabsTrigger value="calls">{t.mcp.tabCalls}</TabsTrigger>
          </TabsList>
          <TabsContent value="servers">{list}</TabsContent>
          <TabsContent value="calls">
            <McpCallsPanel servers={rows} />
          </TabsContent>
        </Tabs>
      ) : (
        list
      )}

      <McpConnectDialog server={connecting} onClose={() => setConnecting(null)} />
      {isAdmin ? (
        <>
          <McpFormSheet open={formOpen} onOpenChange={setFormOpen} editing={editing} />
          <McpTestDialog server={testing} onClose={() => setTesting(null)} />
          <ConfirmDeleteDialog
            open={deleting !== null}
            title={deleting ? t.mcp.deleteTitle(deleting.name) : ""}
            description={t.mcp.deleteDescription}
            pending={remove.isPending}
            onConfirm={() => deleting && remove.mutate(deleting)}
            onOpenChange={(open) => !open && setDeleting(null)}
          />
        </>
      ) : null}
    </div>
  )
}
