// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useTable, type ColumnDef, type RowSelectionState, type SortingState } from "@tanstack/react-table"
import {
  KeySquareIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PowerIcon,
  PowerOffIcon,
  ShieldOffIcon,
  Trash2Icon,
  UserPlusIcon,
  UsersIcon,
} from "lucide-react"
import { useMemo, useState } from "react"
import { toast } from "sonner"

import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog"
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
import {
  DataGridTable,
  DataGridTableRowSelect,
  DataGridTableRowSelectAll,
} from "@/components/reui/data-grid/data-grid-table"
import { BulkBar } from "@/components/bulk-bar"
import { Frame, FramePanel } from "@/components/reui/frame"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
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
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty"
import { Skeleton } from "@/components/ui/skeleton"
import { api, isExternalAccount, queryKeys, type User } from "@/lib/api"
import { formatDate, formatDateTime } from "@/lib/format"
import { dataGridLabels, t } from "@/lib/strings"

import { errorMessage, UserFormSheet, type UserSheetMode } from "./user-form-sheet"

type Actions = {
  selfId: string | undefined
  onEdit: (u: User) => void
  onReset: (u: User) => void
  onResetMfa: (u: User) => void
  onToggle: (u: User) => void
  onDelete: (u: User) => void
}

function buildColumns(actions: Actions): ColumnDef<DataGridFeatures, User>[] {
  return [
    {
      accessorKey: "username",
      id: "username",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => {
        const display = row.original.display_name?.trim()
        return (
          <div className="flex min-w-0 flex-col gap-0.5">
            <div className="flex min-w-0 items-center gap-1.5">
              <span className="text-foreground truncate text-sm font-medium">
                {display || row.original.username}
              </span>
              {row.original.id === actions.selfId ? (
                <Badge variant="primary-light">{t.users.you}</Badge>
              ) : null}
            </div>
            {display ? (
              <span className="text-muted-foreground truncate text-xs">{row.original.username}</span>
            ) : null}
          </div>
        )
      },
      minSize: 160,
      size: 220,
      enableSorting: true,
      meta: { headerTitle: t.users.columns.username, skeleton: <Skeleton className="h-4 w-28" /> },
    },
    {
      accessorKey: "auth_source",
      id: "auth_source",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) =>
        row.original.auth_source === "oidc" ? (
          <Badge variant="primary-light">{t.users.sourceSso}</Badge>
        ) : row.original.auth_source === "feishu" ? (
          <Badge variant="info-light">{t.users.sourceFeishu}</Badge>
        ) : row.original.auth_source === "ldap" ? (
          <Badge variant="warning-light">{t.users.sourceLdap}</Badge>
        ) : (
          <Badge variant="outline">{t.users.sourceLocal}</Badge>
        ),
      size: 90,
      enableSorting: true,
      meta: { headerTitle: t.users.columns.source, skeleton: <Skeleton className="h-5 w-10" /> },
    },
    {
      accessorKey: "role",
      id: "role",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <Badge
          variant={
            row.original.role === "admin"
              ? "info-light"
              : row.original.role === "member"
                ? "primary-light"
                : "secondary"
          }
        >
          {t.user.role[row.original.role]}
        </Badge>
      ),
      size: 130,
      enableSorting: true,
      meta: { headerTitle: t.users.columns.role, skeleton: <Skeleton className="h-5 w-14" /> },
    },
    {
      accessorKey: "disabled",
      id: "disabled",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <div className="flex items-center gap-1.5">
          {row.original.disabled ? (
            <Badge variant="destructive-light">{t.users.disabledStatus}</Badge>
          ) : (
            <Badge variant="success-light">{t.users.active}</Badge>
          )}
          {row.original.mfa_enabled ? (
            <Badge variant="info-light">{t.users.mfaOn}</Badge>
          ) : null}
        </div>
      ),
      size: 130,
      enableSorting: true,
      meta: { headerTitle: t.users.columns.status, skeleton: <Skeleton className="h-5 w-12" /> },
    },
    {
      accessorKey: "last_login_at",
      id: "last_login_at",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="text-muted-foreground text-xs tabular-nums">
          {formatDateTime(row.original.last_login_at)}
        </span>
      ),
      size: 170,
      enableSorting: true,
      meta: { headerTitle: t.users.columns.lastLogin, skeleton: <Skeleton className="h-4 w-28" /> },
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
      meta: { headerTitle: t.users.columns.createdAt, skeleton: <Skeleton className="h-4 w-20" /> },
    },
    {
      id: "actions",
      header: "",
      cell: ({ row }) => {
        const self = row.original.id === actions.selfId
        // SSO users have no local password or local 2FA to reset.
        const isSso = isExternalAccount(row.original)
        return (
          <DropdownMenu>
            <DropdownMenuTrigger
              render={
                <Button
                  type="button"
                  size="icon"
                  variant="ghost"
                  className="size-7"
                  aria-label={t.common.actionsFor(row.original.username)}
                  data-testid="row-actions"
                />
              }
            >
              <MoreHorizontalIcon aria-hidden="true" />
            </DropdownMenuTrigger>
            <DropdownMenuContent side="bottom" align="end" className="min-w-36">
              <DropdownMenuGroup>
                <DropdownMenuItem disabled={self} onClick={() => actions.onEdit(row.original)}>
                  <PencilIcon aria-hidden="true" />
                  {t.common.edit}
                </DropdownMenuItem>
                {/* Your own password and 2FA are changed in personal settings, which ask
                    for the current password / code; the server rejects them here. */}
                {isSso || self ? null : (
                  <>
                    <DropdownMenuItem onClick={() => actions.onReset(row.original)}>
                      <KeySquareIcon aria-hidden="true" />
                      {t.users.resetPassword}
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      disabled={!row.original.mfa_enabled}
                      onClick={() => actions.onResetMfa(row.original)}
                    >
                      <ShieldOffIcon aria-hidden="true" />
                      {t.users.resetMfa}
                    </DropdownMenuItem>
                  </>
                )}
                <DropdownMenuItem disabled={self} onClick={() => actions.onToggle(row.original)}>
                  {row.original.disabled ? (
                    <PowerIcon aria-hidden="true" />
                  ) : (
                    <PowerOffIcon aria-hidden="true" />
                  )}
                  {row.original.disabled ? t.users.enable : t.users.disable}
                </DropdownMenuItem>
                <DropdownMenuSeparator />
                <DropdownMenuItem
                  variant="destructive"
                  disabled={self}
                  onClick={() => actions.onDelete(row.original)}
                >
                  <Trash2Icon aria-hidden="true" />
                  {t.common.delete}
                </DropdownMenuItem>
              </DropdownMenuGroup>
            </DropdownMenuContent>
          </DropdownMenu>
        )
      },
      size: 50,
      enableSorting: false,
      enableResizing: false,
      meta: { skeleton: <Skeleton className="size-7" /> },
    },
  ]
}

export function UsersPage() {
  const queryClient = useQueryClient()
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const isAdmin = me.data?.user.role === "admin"
  const users = useQuery({
    queryKey: queryKeys.users,
    queryFn: api.users.list,
    enabled: isAdmin,
  })

  const [sheet, setSheet] = useState<UserSheetMode | null>(null)
  const [deleting, setDeleting] = useState<User | null>(null)
  const [resettingMfa, setResettingMfa] = useState<User | null>(null)

  const resetMfa = useMutation({
    mutationFn: (u: User) => api.users.update(u.id, { mfa_reset: true }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.users })
      setResettingMfa(null)
      toast.success(t.users.mfaResetToast)
    },
    onError: (error) => {
      toast.error(t.common.requestFailed, { description: errorMessage(error) })
      setResettingMfa(null)
    },
  })
  const [sorting, setSorting] = useState<SortingState>([{ id: "created_at", desc: false }])

  const toggle = useMutation({
    mutationFn: (u: User) => api.users.update(u.id, { disabled: !u.disabled }),
    onSuccess: ({ user }) => {
      queryClient.invalidateQueries({ queryKey: queryKeys.users })
      toast.success(user.disabled ? t.users.disabledToast : t.users.enabledToast)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: errorMessage(error) }),
  })

  const remove = useMutation({
    mutationFn: (u: User) => api.users.remove(u.id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.users })
      setDeleting(null)
      toast.success(t.common.deleted)
    },
    onError: (error) => {
      toast.error(t.common.requestFailed, { description: errorMessage(error) })
      setDeleting(null)
    },
  })

  const [rowSelection, setRowSelection] = useState<RowSelectionState>({})
  const columns = useMemo(
    () => [
      {
        id: "select",
        header: () => <DataGridTableRowSelectAll />,
        // Rows the user may not change (own account, keys outside their reach) get no checkbox.
        cell: ({ row }) => (row.getCanSelect() ? <DataGridTableRowSelect row={row} /> : null),
        size: 40,
        enableSorting: false,
        enableResizing: false,
      } satisfies ColumnDef<DataGridFeatures, User>,
      ...buildColumns({
        selfId: me.data?.user.id,
        onEdit: (user) => setSheet({ kind: "edit", user }),
        onReset: (user) => setSheet({ kind: "reset", user }),
        onResetMfa: (u) => setResettingMfa(u),
        onToggle: (u) => toggle.mutate(u),
        onDelete: (u) => setDeleting(u),
      }),
    ],
    [me.data, toggle.mutate]
  )

  const rows = useMemo(() => users.data?.items ?? [], [users.data])
  const table = useTable({
    features: dataGridFeatures,
    columns,
    data: rows,
    getRowId: (row) => row.id,
    state: { sorting, rowSelection },
    onSortingChange: setSorting,
    onRowSelectionChange: setRowSelection,
    // You cannot disable or delete yourself, so your own row is not selectable.
    enableRowSelection: (row) => row.original.id !== me.data?.user.id,
  })
  const selectedIds = Object.keys(rowSelection).filter((id) => rowSelection[id] && rows.some((r) => r.id === id))

  if (me.isSuccess && !isAdmin) {
    return (
      <Empty className="min-h-[60svh]">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <UsersIcon aria-hidden="true" />
          </EmptyMedia>
          <EmptyTitle>{t.errors.notFoundTitle}</EmptyTitle>
          <EmptyDescription>{t.errors.notFoundDescription}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  }

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader
        title={t.users.title}
        count={users.isSuccess ? rows.length : undefined}
        actions={
          <Button type="button" size="sm" onClick={() => setSheet({ kind: "create" })}>
            <UserPlusIcon data-icon="inline-start" aria-hidden="true" />
            {t.users.create}
          </Button>
        }
      />

      <BulkBar
        count={selectedIds.length}
        run={(action) => api.users.batch(action, selectedIds)}
        onDone={() => {
          setRowSelection({})
          queryClient.invalidateQueries({ queryKey: queryKeys.users })
        }}
        onClear={() => setRowSelection({})}
        deleteTitle={t.bulk.confirmDeleteUsers(String(selectedIds.length))}
        deleteDescription={t.bulk.confirmDeleteUsersDescription}
      />

      {users.isError ? (
        <RegionError error={users.error} onRetry={() => users.refetch()} />
      ) : (
        <DataGrid
          table={table}
          isLoading={users.isPending}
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

      <UserFormSheet mode={sheet} onClose={() => setSheet(null)} />

      <AlertDialog
        open={resettingMfa !== null}
        onOpenChange={(open) => !open && setResettingMfa(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {resettingMfa ? t.users.mfaResetTitle(resettingMfa.username) : ""}
            </AlertDialogTitle>
            <AlertDialogDescription>{t.users.mfaResetDescription}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={resetMfa.isPending}>{t.common.cancel}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={resetMfa.isPending}
              onClick={() => resettingMfa && resetMfa.mutate(resettingMfa)}
            >
              {resetMfa.isPending ? <Spinner data-icon="inline-start" /> : null}
              {t.users.mfaResetConfirm}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <ConfirmDeleteDialog
        open={deleting !== null}
        title={deleting ? t.users.deleteTitle(deleting.username) : ""}
        description={t.users.deleteDescription}
        pending={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting)}
        onOpenChange={(open) => {
          if (!open) setDeleting(null)
        }}
      />
    </div>
  )
}
