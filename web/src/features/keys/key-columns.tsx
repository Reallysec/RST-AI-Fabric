// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { Link } from "@tanstack/react-router"
import type { ColumnDef } from "@tanstack/react-table"
import {
  CopyIcon,
  EyeIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PowerIcon,
  PowerOffIcon,
  RefreshCwIcon,
  Trash2Icon,
} from "lucide-react"
import { toast } from "sonner"

import { Badge } from "@/components/reui/badge"
import type { DataGridFeatures } from "@/components/reui/data-grid/data-grid"
import { DataGridColumnHeader } from "@/components/reui/data-grid/data-grid-column-header"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { Progress } from "@/components/ui/progress"
import { Skeleton } from "@/components/ui/skeleton"
import { UsageBudget } from "@/components/usage-budget"
import { useCopyToClipboard } from "@/hooks/use-copy-to-clipboard"
import type { Key, KeyStatus } from "@/lib/api"
import { formatCompact, formatDate, formatDateTime, formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

export type KeyActions = {
  onEdit: (key: Key) => void
  onToggle: (key: Key) => void
  onDelete: (key: Key) => void
  /** Whether the current user may edit/disable/delete this key. */
  canManage: (key: Key) => boolean
  /** May re-enable a disabled key. Admins only: members may only tighten a key. */
  canEnable: boolean
  /** View the secret again (admins and the key's creator). */
  onReveal: (key: Key) => void
  canReveal: (key: Key) => boolean
  /** Replace the secret; the same people as viewing it may do this. */
  onRegenerate: (key: Key) => void
}

export function isExpired(key: Key) {
  return key.expires_at !== null && new Date(key.expires_at).getTime() < Date.now()
}

export function KeyStatusBadge({ status }: { status: KeyStatus }) {
  return status === "active" ? (
    <Badge variant="success-light">{t.keys.status.active}</Badge>
  ) : (
    <Badge variant="secondary">{t.keys.status.disabled}</Badge>
  )
}

function ActionsCell({ row, actions }: { row: Key; actions: KeyActions }) {
  const { copyToClipboard } = useCopyToClipboard()
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            type="button"
            size="icon"
            variant="ghost"
            className="size-7"
            aria-label={t.common.actionsFor(row.name)}
            data-testid="row-actions"
          />
        }
      >
        <MoreHorizontalIcon aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent side="bottom" align="end" className="min-w-40">
        <DropdownMenuGroup>
          <DropdownMenuItem
            disabled={!actions.canManage(row)}
            onClick={() => actions.onEdit(row)}
          >
            <PencilIcon aria-hidden="true" />
            {t.common.edit}
          </DropdownMenuItem>
          <DropdownMenuItem
            disabled={
              !actions.canManage(row) || (row.status !== "active" && !actions.canEnable)
            }
            onClick={() => actions.onToggle(row)}
          >
            {row.status === "active" ? (
              <PowerOffIcon aria-hidden="true" />
            ) : (
              <PowerIcon aria-hidden="true" />
            )}
            {row.status === "active" ? t.keys.disable : t.keys.enable}
          </DropdownMenuItem>
          <DropdownMenuItem
            onClick={() => {
              void copyToClipboard(row.prefix).then((ok) =>
                ok
                  ? toast.success(t.common.copied, { description: row.prefix })
                  : toast.error(t.common.copyFailed)
              )
            }}
          >
            <CopyIcon aria-hidden="true" />
            {t.keys.copyPrefix}
          </DropdownMenuItem>
          {actions.canReveal(row) ? (
            <DropdownMenuItem disabled={!row.revealable} onClick={() => actions.onReveal(row)}>
              <EyeIcon aria-hidden="true" />
              {row.revealable ? t.keys.reveal.action : t.keys.reveal.notStored}
            </DropdownMenuItem>
          ) : null}
          {actions.canReveal(row) ? (
            <DropdownMenuItem onClick={() => actions.onRegenerate(row)}>
              <RefreshCwIcon aria-hidden="true" />
              {t.keys.regenerate.action}
            </DropdownMenuItem>
          ) : null}
          <DropdownMenuSeparator />
          <DropdownMenuItem
            variant="destructive"
            disabled={!actions.canManage(row)}
            onClick={() => actions.onDelete(row)}
          >
            <Trash2Icon aria-hidden="true" />
            {t.common.delete}
          </DropdownMenuItem>
        </DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function limitsText(key: Key) {
  const parts = [
    key.priority !== "normal" ? t.keys.priorityBadge(t.keys.priority[key.priority]) : null,
    key.rpm_limit > 0 ? t.keys.rpm(formatNumber(key.rpm_limit)) : null,
    key.tpm_limit > 0 ? t.keys.tpm(formatCompact(key.tpm_limit)) : null,
    key.max_concurrency > 0
      ? t.keys.concurrency(formatNumber(key.max_concurrency))
      : null,
  ].filter(Boolean)
  return parts.length > 0 ? parts.join(" · ") : t.keys.noLimits
}

export function buildKeyColumns(
  actions: KeyActions
): ColumnDef<DataGridFeatures, Key>[] {
  return [
    {
      accessorKey: "name",
      id: "name",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <div className="flex min-w-0 flex-col gap-0.5">
          <Link
            to="/keys/$keyId"
            params={{ keyId: row.original.id }}
            className="text-foreground truncate text-sm font-medium hover:underline"
          >
            {row.original.name}
          </Link>
          <span className="text-muted-foreground truncate font-mono text-xs">
            {row.original.prefix}…
          </span>
        </div>
      ),
      minSize: 180,
      size: 220,
      enableSorting: true,
      enableHiding: false,
      meta: {
        headerTitle: t.keys.columns.name,
        skeleton: (
          <div className="flex flex-col gap-0.5">
            <Skeleton className="h-3.5 w-32" />
            <Skeleton className="h-3 w-20" />
          </div>
        ),
      },
    },
    {
      accessorKey: "status",
      id: "status",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) =>
        isExpired(row.original) ? (
          <Badge variant="warning-light">{t.keys.expired}</Badge>
        ) : (
          <KeyStatusBadge status={row.original.status} />
        ),
      size: 90,
      enableSorting: true,
      meta: {
        headerTitle: t.keys.columns.status,
        skeleton: <Skeleton className="h-5 w-12" />,
      },
    },
    {
      accessorKey: "project_name",
      id: "project_name",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="block truncate text-sm" title={row.original.project_id}>
          {row.original.project_name}
        </span>
      ),
      size: 140,
      enableSorting: true,
      meta: {
        headerTitle: t.keys.columns.project,
        skeleton: <Skeleton className="h-4 w-20" />,
      },
    },
    {
      accessorKey: "group",
      id: "group",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) =>
        row.original.group ? (
          <Badge variant="outline" className="max-w-full truncate" title={row.original.group}>
            {row.original.group}
          </Badge>
        ) : (
          <span className="text-muted-foreground text-sm">—</span>
        ),
      size: 120,
      enableSorting: true,
      meta: {
        headerTitle: t.keys.columns.group,
        skeleton: <Skeleton className="h-5 w-16" />,
      },
    },
    {
      accessorKey: "note",
      id: "note",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span
          className="text-muted-foreground block truncate text-xs"
          title={row.original.note || undefined}
        >
          {row.original.note || "—"}
        </span>
      ),
      size: 180,
      enableSorting: false,
      meta: {
        headerTitle: t.keys.columns.note,
        skeleton: <Skeleton className="h-4 w-28" />,
      },
    },
    {
      id: "models",
      accessorFn: (row) => row.models.length,
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => {
        const models = row.original.models
        if (models.length === 0)
          return <span className="text-muted-foreground text-sm">{t.keys.allModels}</span>
        return (
          <span className="block truncate text-sm" title={models.join(", ")}>
            {models.length <= 2 ? models.join(", ") : t.keys.modelsCount(models.length)}
          </span>
        )
      },
      size: 170,
      enableSorting: false,
      meta: {
        headerTitle: t.keys.columns.models,
        skeleton: <Skeleton className="h-4 w-24" />,
      },
    },
    {
      id: "limits",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="text-muted-foreground block truncate text-xs tabular-nums">
          {limitsText(row.original)}
        </span>
      ),
      size: 200,
      enableSorting: false,
      meta: {
        headerTitle: t.keys.columns.limits,
        skeleton: <Skeleton className="h-4 w-28" />,
      },
    },
    {
      id: "usage",
      accessorFn: (row) => row.tokens_month,
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <div className="flex min-w-0 flex-col gap-1.5">
          <UsageBudget
            used={row.original.tokens_today}
            budget={row.original.daily_token_limit}
            label={t.keys.form.dailyLimit}
          />
          <UsageBudget
            used={row.original.tokens_month}
            budget={row.original.monthly_token_limit}
            label={t.keys.form.monthlyLimit}
          />
        </div>
      ),
      size: 160,
      enableSorting: true,
      meta: {
        headerTitle: t.keys.columns.usage,
        skeleton: <Skeleton className="h-8 w-24" />,
      },
    },
    {
      id: "quota",
      accessorFn: (row) => row.tokens_used,
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => {
        const { token_quota: quota, tokens_used: used } = row.original
        if (quota <= 0) {
          return (
            <span className="text-xs tabular-nums">
              {formatCompact(used)}
              <span className="text-muted-foreground"> / {t.common.unlimited}</span>
            </span>
          )
        }
        return (
          <div className="flex min-w-0 flex-col gap-1">
            <span className="text-xs tabular-nums">
              {formatCompact(used)}
              <span className="text-muted-foreground"> / {formatCompact(quota)}</span>
            </span>
            <Progress
              value={Math.min(100, (used / quota) * 100)}
              aria-label={t.keys.columns.quota}
            />
          </div>
        )
      },
      size: 150,
      enableSorting: true,
      meta: {
        headerTitle: t.keys.columns.quota,
        skeleton: <Skeleton className="h-4 w-24" />,
      },
    },
    {
      accessorKey: "last_used_at",
      id: "last_used_at",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="text-muted-foreground text-xs tabular-nums">
          {formatDateTime(row.original.last_used_at)}
        </span>
      ),
      size: 160,
      enableSorting: true,
      meta: {
        headerTitle: t.keys.columns.lastUsed,
        skeleton: <Skeleton className="h-4 w-28" />,
      },
    },
    {
      accessorKey: "expires_at",
      id: "expires_at",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="text-muted-foreground text-xs tabular-nums">
          {row.original.expires_at ? formatDate(row.original.expires_at) : t.common.never}
        </span>
      ),
      size: 110,
      enableSorting: true,
      meta: {
        headerTitle: t.keys.columns.expiresAt,
        skeleton: <Skeleton className="h-4 w-20" />,
      },
    },
    {
      accessorKey: "created_at",
      id: "created_at",
      header: ({ column }) => <DataGridColumnHeader column={column} visibility />,
      cell: ({ row }) => (
        <span className="text-muted-foreground text-xs tabular-nums">
          {formatDate(row.original.created_at)}
        </span>
      ),
      size: 110,
      enableSorting: true,
      meta: {
        headerTitle: t.keys.columns.createdAt,
        skeleton: <Skeleton className="h-4 w-20" />,
      },
    },
    {
      id: "actions",
      header: "",
      cell: ({ row }) => <ActionsCell row={row.original} actions={actions} />,
      size: 50,
      enableSorting: false,
      enableHiding: false,
      enableResizing: false,
      meta: { skeleton: <Skeleton className="size-7" /> },
    },
  ]
}
