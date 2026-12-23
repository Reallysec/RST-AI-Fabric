// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useNavigate } from "@tanstack/react-router"
import { useTable, type ColumnDef, type SortingState } from "@tanstack/react-table"
import {
  FolderKanbanIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  ReceiptTextIcon,
  ScrollTextIcon,
  Trash2Icon,
  UsersIcon,
  WalletIcon,
} from "lucide-react"
import { Suspense, useMemo, useState } from "react"
import { toast } from "sonner"

import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog"
import { PageHeader } from "@/components/page-header"
import { RegionError } from "@/components/region-error"
import { UsageBudget } from "@/components/usage-budget"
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
import { ee } from "@/ee-registry"
import { useCanWrite } from "@/hooks/use-can-write"
import { useWallet } from "@/hooks/use-wallet"
import {
  ApiError,
  api,
  isLicenseRequired,
  queryKeys,
  type Project,
  type ProjectRole,
} from "@/lib/api"
import { formatCost, formatDate, formatNumber } from "@/lib/format"
import { dataGridLabels, projectDescription, projectName, t } from "@/lib/strings"

import { BalanceText } from "./balance-text"
import { ProjectFormSheet } from "./project-form-sheet"
import { ProjectMembersSheet, ProjectRoleBadge } from "./project-members-sheet"

type Actions = {
  onEdit: (p: Project) => void
  onDelete: (p: Project) => void
  onMembers: (p: Project) => void
  onRecharge: (p: Project) => void
  onTransactions: (p: Project) => void
  onStatement: (p: Project) => void
  canWrite: boolean
  /** Recharge, transactions and statements can be used. */
  wallet: boolean
  /** Member users: their own role per project (shown as a badge). */
  myRoles: Record<string, ProjectRole> | null
}

const balanceColumn: ColumnDef<DataGridFeatures, Project> = {
  accessorKey: "balance",
  id: "balance",
  header: ({ column }) => <DataGridColumnHeader column={column} />,
  cell: ({ row }) =>
    row.original.billing_mode === "prepaid" ? (
      <BalanceText value={row.original.balance} className="text-sm" />
    ) : (
      <span className="text-muted-foreground text-xs">-</span>
    ),
  size: 120,
  enableSorting: true,
  meta: { headerTitle: t.projects.balance, skeleton: <Skeleton className="h-4 w-16" /> },
}

function buildColumns(actions: Actions): ColumnDef<DataGridFeatures, Project>[] {
  return [
    {
      accessorKey: "name",
      id: "name",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <div className="flex min-w-0 flex-col gap-0.5">
          <div className="flex min-w-0 items-center gap-1.5">
            <span className="text-foreground truncate text-sm font-medium">
              {projectName(row.original.id, row.original.name)}
            </span>
            {row.original.is_default ? (
              <Badge variant="secondary">{t.projects.defaultBadge}</Badge>
            ) : null}
            {row.original.record_content ? (
              <Badge variant="info-light">{t.projects.recordBadge}</Badge>
            ) : null}
            {ee.wallet && row.original.billing_mode === "prepaid" ? (
              <Badge variant="primary-light">{t.projects.prepaidBadge}</Badge>
            ) : null}
            {actions.myRoles?.[row.original.id] ? (
              <ProjectRoleBadge role={actions.myRoles[row.original.id]} />
            ) : null}
          </div>
          {row.original.description ? (
            <span className="text-muted-foreground truncate text-xs">
              {projectDescription(row.original.id, row.original.description)}
            </span>
          ) : null}
        </div>
      ),
      minSize: 180,
      size: 240,
      enableSorting: true,
      meta: {
        headerTitle: t.projects.columns.name,
        skeleton: <Skeleton className="h-4 w-32" />,
      },
    },
    {
      accessorKey: "key_count",
      id: "key_count",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="text-sm tabular-nums">{formatNumber(row.original.key_count)}</span>
      ),
      size: 90,
      enableSorting: true,
      meta: { headerTitle: t.projects.columns.keys, skeleton: <Skeleton className="h-4 w-8" /> },
    },
    {
      accessorKey: "tokens_today",
      id: "tokens_today",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <UsageBudget
          used={row.original.tokens_today}
          budget={row.original.daily_token_budget}
          label={t.projects.columns.today}
        />
      ),
      size: 170,
      enableSorting: true,
      meta: { headerTitle: t.projects.columns.today, skeleton: <Skeleton className="h-4 w-24" /> },
    },
    {
      accessorKey: "tokens_month",
      id: "tokens_month",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <UsageBudget
          used={row.original.tokens_month}
          budget={row.original.monthly_token_budget}
          label={t.projects.columns.month}
        />
      ),
      size: 170,
      enableSorting: true,
      meta: { headerTitle: t.projects.columns.month, skeleton: <Skeleton className="h-4 w-24" /> },
    },
    {
      accessorKey: "cost_month",
      id: "cost_month",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="text-sm tabular-nums">{formatCost(row.original.cost_month)}</span>
      ),
      size: 120,
      enableSorting: true,
      meta: { headerTitle: t.projects.columns.cost, skeleton: <Skeleton className="h-4 w-16" /> },
    },
    ...(ee.wallet ? [balanceColumn] : []),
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
      meta: {
        headerTitle: t.projects.columns.createdAt,
        skeleton: <Skeleton className="h-4 w-20" />,
      },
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
                aria-label={t.common.actionsFor(projectName(row.original.id, row.original.name))}
                  data-testid="row-actions"
              />
            }
          >
            <MoreHorizontalIcon aria-hidden="true" />
          </DropdownMenuTrigger>
          <DropdownMenuContent side="bottom" align="end" className="min-w-36">
            <DropdownMenuGroup>
              <DropdownMenuItem onClick={() => actions.onMembers(row.original)}>
                <UsersIcon aria-hidden="true" />
                {t.projects.members}
              </DropdownMenuItem>
              {actions.wallet ? (
                <DropdownMenuItem onClick={() => actions.onStatement(row.original)}>
                  <ReceiptTextIcon aria-hidden="true" />
                  {t.projects.statement}
                </DropdownMenuItem>
              ) : null}
              {actions.wallet && row.original.billing_mode === "prepaid" ? (
                <>
                  <DropdownMenuItem onClick={() => actions.onTransactions(row.original)}>
                    <ScrollTextIcon aria-hidden="true" />
                    {t.projects.transactions}
                  </DropdownMenuItem>
                  <DropdownMenuItem
                    disabled={!actions.canWrite}
                    onClick={() => actions.onRecharge(row.original)}
                  >
                    <WalletIcon aria-hidden="true" />
                    {t.projects.recharge}
                  </DropdownMenuItem>
                </>
              ) : null}
              <DropdownMenuItem
                disabled={!actions.canWrite}
                onClick={() => actions.onEdit(row.original)}
              >
                <PencilIcon aria-hidden="true" />
                {t.common.edit}
              </DropdownMenuItem>
              <DropdownMenuSeparator />
              <DropdownMenuItem
                variant="destructive"
                disabled={!actions.canWrite || row.original.is_default}
                onClick={() => actions.onDelete(row.original)}
              >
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

export function ProjectsPage() {
  const queryClient = useQueryClient()
  const projects = useQuery({ queryKey: queryKeys.projects, queryFn: api.projects.list })
  const { isAdmin, isMember, myProjectRoles } = useCanWrite()
  const [membersOf, setMembersOf] = useState<Project | null>(null)
  const [recharging, setRecharging] = useState<Project | null>(null)
  const [txOf, setTxOf] = useState<Project | null>(null)
  const navigate = useNavigate()
  const wallet = useWallet()

  const [sheetOpen, setSheetOpen] = useState(false)
  const [editing, setEditing] = useState<Project | null>(null)
  const [deleting, setDeleting] = useState<Project | null>(null)
  const [sorting, setSorting] = useState<SortingState>([{ id: "created_at", desc: false }])

  const remove = useMutation({
    mutationFn: (p: Project) => api.projects.remove(p.id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.projects })
      setDeleting(null)
      toast.success(t.common.deleted)
    },
    onError: (error) => {
      if (isLicenseRequired(error)) return
      const message =
        error instanceof ApiError && error.code === "project_not_empty"
          ? t.projects.notEmpty
          : error instanceof ApiError && error.code === "default_project"
            ? t.projects.defaultProject
            : error.message
      toast.error(t.common.requestFailed, { description: message })
      setDeleting(null)
    },
  })

  const columns = useMemo(
    () =>
      buildColumns({
        onEdit: (p) => {
          setEditing(p)
          setSheetOpen(true)
        },
        onDelete: (p) => setDeleting(p),
        onMembers: (p) => setMembersOf(p),
        onRecharge: (p) => setRecharging(p),
        onTransactions: (p) => setTxOf(p),
        onStatement: (p) =>
          navigate({ to: "/projects/$projectId/statement", params: { projectId: p.id } }),
        // Project changes are admin-only; they don't need a license.
        canWrite: isAdmin,
        wallet: wallet !== undefined,
        myRoles: isMember ? myProjectRoles : null,
      }),
    [isAdmin, isMember, myProjectRoles, navigate, wallet]
  )

  const rows = useMemo(() => projects.data?.items ?? [], [projects.data])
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
      disabled={!isAdmin}
      onClick={() => {
        setEditing(null)
        setSheetOpen(true)
      }}
    >
      <PlusIcon data-icon="inline-start" aria-hidden="true" />
      {t.projects.create}
    </Button>
  )

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader
        title={t.projects.title}
        count={projects.isSuccess ? rows.length : undefined}
        actions={isMember || rows.length === 0 ? undefined : createButton}
      />

      {projects.isError ? (
        <RegionError error={projects.error} onRetry={() => projects.refetch()} />
      ) : projects.isSuccess && rows.length === 0 ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <FolderKanbanIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.projects.emptyTitle}</EmptyTitle>
            <EmptyDescription>{t.projects.emptyDescription}</EmptyDescription>
          </EmptyHeader>
          {isMember ? null : <EmptyContent>{createButton}</EmptyContent>}
        </Empty>
      ) : (
        <DataGrid
          table={table}
          isLoading={projects.isPending}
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

      <ProjectFormSheet open={sheetOpen} onOpenChange={setSheetOpen} editing={editing} />
      <ProjectMembersSheet project={membersOf} onClose={() => setMembersOf(null)} />
      {wallet ? (
        <Suspense fallback={null}>
          <wallet.RechargeDialog project={recharging} onClose={() => setRecharging(null)} />
          <wallet.TransactionsSheet project={txOf} onClose={() => setTxOf(null)} />
        </Suspense>
      ) : null}

      <ConfirmDeleteDialog
        open={deleting !== null}
        title={deleting ? t.projects.deleteTitle(projectName(deleting.id, deleting.name)) : ""}
        description={t.projects.deleteDescription}
        pending={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting)}
        onOpenChange={(open) => {
          if (!open) setDeleting(null)
        }}
      />
    </div>
  )
}
