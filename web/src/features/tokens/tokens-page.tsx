// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useTable, type ColumnDef, type SortingState } from "@tanstack/react-table"
import {
  CalendarIcon,
  KeySquareIcon,
  PlusIcon,
  Trash2Icon,
  TriangleAlertIcon,
  XIcon,
} from "lucide-react"
import { useEffect, useMemo, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog"
import { PageHeader } from "@/components/page-header"
import { RegionError } from "@/components/region-error"
import { Alert, AlertDescription } from "@/components/reui/alert"
import { Badge } from "@/components/reui/badge"
import {
  CodeBlock,
  CodeBlockCopyButton,
  CodeBlockHeader,
  CodeBlockTitle,
} from "@/components/reui/code-block/code-block"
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
import { Calendar } from "@/components/ui/calendar"
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty"
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { useAssignableRoles } from "@/hooks/use-assignable-roles"
import { api, queryKeys, type ApiToken, type ApiTokenInput, type Role } from "@/lib/api"
import { formatDate, formatDateTime } from "@/lib/format"
import { dataGridLabels, t } from "@/lib/strings"

const copyLabels = { copy: t.common.copy, copied: t.common.copied }
const ROLE_OPTIONS: { value: Role; label: string }[] = [
  { value: "viewer", label: t.user.role.viewer },
  { value: "auditor", label: t.user.role.auditor },
  { value: "admin", label: t.user.role.admin },
]

function isExpired(token: ApiToken) {
  return token.expires_at !== null && new Date(token.expires_at).getTime() < Date.now()
}

function buildColumns(onDelete: (t: ApiToken) => void): ColumnDef<DataGridFeatures, ApiToken>[] {
  return [
    {
      accessorKey: "name",
      id: "name",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="truncate text-sm font-medium">{row.original.name}</span>
      ),
      minSize: 160,
      size: 200,
      enableSorting: true,
      meta: { headerTitle: t.tokens.columns.name, skeleton: <Skeleton className="h-4 w-28" /> },
    },
    {
      accessorKey: "prefix",
      id: "prefix",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="text-muted-foreground font-mono text-xs">{row.original.prefix}…</span>
      ),
      size: 140,
      enableSorting: false,
      meta: { headerTitle: t.tokens.columns.prefix, skeleton: <Skeleton className="h-4 w-20" /> },
    },
    {
      accessorKey: "role",
      id: "role",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <div className="flex items-center gap-1">
          <Badge variant={row.original.role === "admin" ? "info-light" : "secondary"}>
            {t.user.role[row.original.role]}
          </Badge>
          {row.original.active ? null : (
            <Badge variant="destructive-light" title={t.tokens.inactiveHint}>
              {t.tokens.inactive}
            </Badge>
          )}
        </div>
      ),
      size: 140,
      enableSorting: true,
      meta: { headerTitle: t.tokens.columns.role, skeleton: <Skeleton className="h-5 w-12" /> },
    },
    {
      accessorKey: "created_by",
      id: "created_by",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => <span className="text-sm">{row.original.created_by || "-"}</span>,
      size: 120,
      enableSorting: true,
      meta: { headerTitle: t.tokens.columns.createdBy, skeleton: <Skeleton className="h-4 w-16" /> },
    },
    {
      accessorKey: "last_used_at",
      id: "last_used_at",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="text-muted-foreground text-xs tabular-nums">
          {formatDateTime(row.original.last_used_at)}
        </span>
      ),
      size: 170,
      enableSorting: true,
      meta: { headerTitle: t.tokens.columns.lastUsed, skeleton: <Skeleton className="h-4 w-28" /> },
    },
    {
      accessorKey: "expires_at",
      id: "expires_at",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) =>
        isExpired(row.original) ? (
          <Badge variant="warning-light">{t.keys.expired}</Badge>
        ) : (
          <span className="text-muted-foreground text-xs tabular-nums">
            {row.original.expires_at ? formatDate(row.original.expires_at) : t.common.never}
          </span>
        ),
      size: 110,
      enableSorting: true,
      meta: { headerTitle: t.tokens.columns.expiresAt, skeleton: <Skeleton className="h-4 w-20" /> },
    },
    {
      id: "actions",
      header: "",
      cell: ({ row }) => (
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          aria-label={t.common.delete}
          onClick={() => onDelete(row.original)}
        >
          <Trash2Icon aria-hidden="true" />
        </Button>
      ),
      size: 50,
      enableSorting: false,
      enableResizing: false,
      meta: { skeleton: <Skeleton className="size-7" /> },
    },
  ]
}

/** End of the picked local day, as RFC3339. */
function endOfDayIso(date: Date) {
  const d = new Date(date)
  d.setHours(23, 59, 59, 0)
  return d.toISOString()
}

function TokenFormSheet({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  onCreated: (secret: string) => void
}) {
  const queryClient = useQueryClient()
  const [form, setForm] = useState<ApiTokenInput>({ name: "", role: "viewer", expires_at: null })
  const roles = useAssignableRoles(ROLE_OPTIONS)
  const [touched, setTouched] = useState(false)
  const [dateOpen, setDateOpen] = useState(false)

  useEffect(() => {
    if (open) {
      setForm({ name: "", role: "viewer", expires_at: null })
      setTouched(false)
    }
  }, [open])

  const create = useMutation({
    mutationFn: (input: ApiTokenInput) => api.tokens.create(input),
    onSuccess: ({ secret }) => {
      queryClient.invalidateQueries({ queryKey: queryKeys.tokens })
      onOpenChange(false)
      toast.success(t.tokens.form.created)
      onCreated(secret)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  const nameError = touched && !form.name.trim() ? t.tokens.form.nameRequired : null
  const today = new Date()
  today.setHours(0, 0, 0, 0)

  function handleSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    setTouched(true)
    if (!form.name.trim()) return
    create.mutate({ ...form, name: form.name.trim() })
  }

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="w-full gap-0 sm:max-w-md">
        <form onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col">
          <SheetHeader>
            <SheetTitle>{t.tokens.form.title}</SheetTitle>
            <SheetDescription>{t.tokens.form.description}</SheetDescription>
          </SheetHeader>
          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-2">
            <FieldGroup className="gap-5">
              <Field className="gap-2" data-invalid={nameError ? true : undefined}>
                <FieldLabel htmlFor="token-name">{t.tokens.form.name}</FieldLabel>
                <Input
                  id="token-name"
                  value={form.name}
                  placeholder={t.tokens.form.namePlaceholder}
                  onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))}
                  aria-invalid={nameError ? true : undefined}
                  maxLength={64}
                  autoFocus
                />
                {nameError ? <FieldError>{nameError}</FieldError> : null}
              </Field>
              <Field className="gap-2">
                <FieldLabel htmlFor="token-role">{t.tokens.form.role}</FieldLabel>
                <Select
                  value={form.role}
                  onValueChange={(v) => setForm((f) => ({ ...f, role: v as Role }))}
                  items={roles}
                >
                  <SelectTrigger id="token-role" size="sm" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {roles.map((o) => (
                      <SelectItem key={o.value} value={o.value}>
                        {o.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
              <Field className="gap-2">
                <FieldLabel htmlFor="token-expires">{t.tokens.form.expiresAt}</FieldLabel>
                <div className="flex items-center gap-2">
                  <Popover open={dateOpen} onOpenChange={setDateOpen}>
                    <PopoverTrigger
                      render={
                        <Button
                          id="token-expires"
                          type="button"
                          variant="outline"
                          size="sm"
                          className="justify-start font-normal"
                        />
                      }
                    >
                      <CalendarIcon data-icon="inline-start" aria-hidden="true" />
                      {form.expires_at ? formatDate(form.expires_at) : t.keys.form.expiresNever}
                    </PopoverTrigger>
                    <PopoverContent className="w-auto p-0" align="start">
                      <Calendar
                        mode="single"
                        selected={form.expires_at ? new Date(form.expires_at) : undefined}
                        disabled={{ before: today }}
                        onSelect={(date) => {
                          setForm((f) => ({ ...f, expires_at: date ? endOfDayIso(date) : null }))
                          setDateOpen(false)
                        }}
                      />
                    </PopoverContent>
                  </Popover>
                  {form.expires_at ? (
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      onClick={() => setForm((f) => ({ ...f, expires_at: null }))}
                    >
                      <XIcon data-icon="inline-start" aria-hidden="true" />
                      {t.keys.form.clearDate}
                    </Button>
                  ) : null}
                </div>
              </Field>
            </FieldGroup>
          </div>
          <SheetFooter className="flex-row justify-end gap-2 border-t">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              {t.common.cancel}
            </Button>
            <Button type="submit" disabled={create.isPending}>
              {create.isPending ? <Spinner data-icon="inline-start" /> : null}
              {t.common.create}
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}

function TokenSecretDialog({ secret, onClose }: { secret: string | null; onClose: () => void }) {
  const example = secret
    ? `curl -H "Authorization: Bearer ${secret}" \\\n  "${window.location.origin}/api/usage?group=project"`
    : ""
  return (
    <Dialog open={secret !== null} onOpenChange={(open) => !open && onClose()} disablePointerDismissal>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t.tokens.secret.title}</DialogTitle>
        </DialogHeader>
        {secret ? (
          <div className="flex min-w-0 flex-col gap-4">
            <CodeBlock code={secret} language="text" highlight={false} wrap>
              <CodeBlockHeader>
                <CodeBlockTitle>{t.tokens.secret.label}</CodeBlockTitle>
                <CodeBlockCopyButton className="ml-auto" labels={copyLabels} />
              </CodeBlockHeader>
            </CodeBlock>
            <Alert variant="warning">
              <TriangleAlertIcon aria-hidden="true" />
              <AlertDescription>{t.tokens.secret.description}</AlertDescription>
            </Alert>
            <div className="flex min-w-0 flex-col gap-2">
              <span className="text-sm font-medium">{t.tokens.secret.example}</span>
              <CodeBlock code={example} language="bash">
                <CodeBlockCopyButton labels={copyLabels} />
              </CodeBlock>
            </div>
          </div>
        ) : null}
        <DialogFooter>
          <Button type="button" onClick={onClose}>
            {t.tokens.secret.done}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

export function TokensPage() {
  const queryClient = useQueryClient()
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const isAdmin = me.data?.user.role === "admin"
  const tokens = useQuery({ queryKey: queryKeys.tokens, queryFn: api.tokens.list, enabled: isAdmin })

  const [sheetOpen, setSheetOpen] = useState(false)
  const [secret, setSecret] = useState<string | null>(null)
  const [deleting, setDeleting] = useState<ApiToken | null>(null)
  const [sorting, setSorting] = useState<SortingState>([{ id: "name", desc: false }])

  const remove = useMutation({
    mutationFn: (tk: ApiToken) => api.tokens.remove(tk.id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.tokens })
      setDeleting(null)
      toast.success(t.common.deleted)
    },
    onError: (error) => {
      toast.error(t.common.requestFailed, { description: error.message })
      setDeleting(null)
    },
  })

  const columns = useMemo(() => buildColumns(setDeleting), [])
  const rows = useMemo(() => tokens.data?.items ?? [], [tokens.data])
  const table = useTable({
    features: dataGridFeatures,
    columns,
    data: rows,
    getRowId: (r) => r.id,
    state: { sorting },
    onSortingChange: setSorting,
  })

  if (me.isSuccess && !isAdmin) {
    return (
      <Empty className="min-h-[60svh]">
        <EmptyHeader>
          <EmptyTitle>{t.errors.notFoundTitle}</EmptyTitle>
          <EmptyDescription>{t.errors.notFoundDescription}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  }

  const createButton = (
    <Button type="button" size="sm" onClick={() => setSheetOpen(true)}>
      <PlusIcon data-icon="inline-start" aria-hidden="true" />
      {t.tokens.create}
    </Button>
  )

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader title={t.tokens.title} count={tokens.isSuccess ? rows.length : undefined} actions={rows.length > 0 ? createButton : undefined} />

      {tokens.isError ? (
        <RegionError error={tokens.error} onRetry={() => tokens.refetch()} />
      ) : tokens.isSuccess && rows.length === 0 ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <KeySquareIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.tokens.emptyTitle}</EmptyTitle>
            <EmptyDescription>{t.tokens.emptyDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>{createButton}</EmptyContent>
        </Empty>
      ) : (
        <DataGrid
          table={table}
          isLoading={tokens.isPending}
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

      <TokenFormSheet open={sheetOpen} onOpenChange={setSheetOpen} onCreated={setSecret} />
      <TokenSecretDialog secret={secret} onClose={() => setSecret(null)} />
      <ConfirmDeleteDialog
        open={deleting !== null}
        title={deleting ? t.tokens.deleteTitle(deleting.name) : ""}
        description={t.tokens.deleteDescription}
        pending={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting)}
        onOpenChange={(open) => !open && setDeleting(null)}
      />
    </div>
  )
}
