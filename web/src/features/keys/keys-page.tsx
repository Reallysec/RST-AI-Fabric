// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import {
  useTable,
  type PaginationState,
  type RowSelectionState,
  type SortingState,
} from "@tanstack/react-table"
import {
  CircleDotIcon,
  FilterIcon,
  FolderKanbanIcon,
  FolderTreeIcon,
  FunnelXIcon,
  KeyRoundIcon,
  LayersIcon,
  PlusIcon,
  TypeIcon,
} from "lucide-react"
import { useMemo, useState } from "react"
import { toast } from "sonner"

import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog"
import { useCanWrite } from "@/hooks/use-can-write"
import { PageHeader } from "@/components/page-header"
import { RegionError } from "@/components/region-error"
import { DataGrid, dataGridFeatures } from "@/components/reui/data-grid/data-grid"
import { DataGridPagination } from "@/components/reui/data-grid/data-grid-pagination"
import { DataGridScrollArea } from "@/components/reui/data-grid/data-grid-scroll-area"
import {
  DataGridTable,
  DataGridTableRowSelect,
  DataGridTableRowSelectAll,
} from "@/components/reui/data-grid/data-grid-table"
import { BulkBar } from "@/components/bulk-bar"
import { Filters } from "@/components/reui/filters/filters"
import {
  createFilterQuery,
  createFilterRule,
  flattenFilterConditions,
} from "@/components/reui/filters/filters-query"
import type { FilterField, FilterQuery } from "@/components/reui/filters/filters-types"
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
import { Separator } from "@/components/ui/separator"
import { api, isLicenseRequired, queryKeys, type Key } from "@/lib/api"
import { applyFilters } from "@/lib/filters"
import { dataGridLabels, filterLabels, filterOperatorLabels, projectName, t } from "@/lib/strings"

import { buildKeyColumns } from "./key-columns"
import { KeyFormSheet } from "./key-form-sheet"
import { BulkCreatedDialog, type BulkCreated } from "./bulk-created-dialog"
import { KeyRevealDialog } from "./key-reveal-dialog"
import { KeySecretDialog } from "./key-secret-dialog"

const baseFilterFields: FilterField[] = [
  {
    id: "name",
    label: t.keys.columns.name,
    icon: <TypeIcon className="size-3.5" aria-hidden />,
    type: "text",
    placeholder: t.keys.search,
  },
  {
    id: "status",
    label: t.keys.columns.status,
    icon: <CircleDotIcon className="size-3.5" aria-hidden />,
    type: "select",
    searchable: false,
    options: [
      { value: "active", label: t.keys.status.active },
      { value: "disabled", label: t.keys.status.disabled },
    ],
  },
]

function defaultFilters(): FilterQuery {
  return createFilterQuery([
    createFilterRule({ id: "name-1", path: ["name"], operator: "contains", value: "" }),
  ])
}

const UNGROUPED = "__ungrouped__"

function keyFieldValue(key: Key, field: string): unknown {
  // Name search also matches the visible prefix and the note.
  if (field === "name") return `${key.name} ${key.prefix} ${key.note}`
  // Ungrouped keys need a non-empty value, or the filter treats the pick as unset.
  if (field === "group") return key.group || UNGROUPED
  return key[field as keyof Key]
}

export function KeysPage() {
  const queryClient = useQueryClient()
  const keys = useQuery({ queryKey: queryKeys.keys, queryFn: () => api.keys.list() })
  const models = useQuery({ queryKey: queryKeys.models, queryFn: api.models.list })
  const projects = useQuery({ queryKey: queryKeys.projects, queryFn: api.projects.list })
  const projectList = useMemo(() => projects.data?.items ?? [], [projects.data])

  const groupOptions = useMemo(
    () =>
      Array.from(new Set((keys.data?.items ?? []).map((k) => k.group).filter(Boolean))).sort(
        (a, b) => a.localeCompare(b, "zh-CN")
      ),
    [keys.data]
  )

  const filterFields = useMemo<FilterField[]>(
    () => [
      ...baseFilterFields,
      {
        id: "project_id",
        label: t.keys.fieldProject,
        icon: <FolderKanbanIcon className="size-3.5" aria-hidden />,
        type: "select",
        searchable: true,
        options: projectList.map((p) => ({ value: p.id, label: projectName(p.id, p.name) })),
      },
      {
        id: "group",
        label: t.keys.columns.group,
        icon: <FolderTreeIcon className="size-3.5" aria-hidden />,
        type: "select",
        searchable: true,
        options: [
          ...groupOptions.map((g) => ({ value: g, label: g })),
          { value: UNGROUPED, label: t.keys.ungrouped },
        ],
      },
    ],
    [projectList, groupOptions]
  )
  const { canWriteKeys, canManageKey, isMember, isAdmin, user } = useCanWrite()

  const [sheetOpen, setSheetOpen] = useState(false)
  const [editing, setEditing] = useState<Key | null>(null)
  const [rowSelection, setRowSelection] = useState<RowSelectionState>({})
  const [bulkOpen, setBulkOpen] = useState(false)
  const [bulkResult, setBulkResult] = useState<BulkCreated | null>(null)
  const [deleting, setDeleting] = useState<Key | null>(null)
  const [secret, setSecret] = useState<{
    value: string
    model: string
    mode: "created" | "revealed"
    revealable: boolean
  } | null>(null)
  const [revealing, setRevealing] = useState<Key | null>(null)
  const [regenerating, setRegenerating] = useState<Key | null>(null)

  const [filterQuery, setFilterQuery] = useState<FilterQuery>(defaultFilters)
  const [pagination, setPagination] = useState<PaginationState>({ pageIndex: 0, pageSize: 25 })
  const [sorting, setSorting] = useState<SortingState>([{ id: "created_at", desc: true }])

  const allKeys = useMemo(() => keys.data?.items ?? [], [keys.data])
  const filters = useMemo(() => flattenFilterConditions(filterQuery), [filterQuery])
  const rows = useMemo(
    () => applyFilters(allKeys, filters, keyFieldValue),
    [allKeys, filters]
  )
  const modelOptions = useMemo(
    () => (models.data?.items ?? []).filter((m) => m.enabled).map((m) => m.name),
    [models.data]
  )

  const toggle = useMutation({
    mutationFn: (key: Key) =>
      api.keys.update(key.id, { status: key.status === "active" ? "disabled" : "active" }),
    onSuccess: ({ key }) => {
      queryClient.invalidateQueries({ queryKey: queryKeys.keys })
      toast.success(key.status === "active" ? t.keys.enabledToast : t.keys.disabledToast)
    },
    // e.g. 403 admin_only (only an admin can re-enable the key); the server message says why.
    onError: (error) => {
      if (!isLicenseRequired(error))
        toast.error(t.common.requestFailed, { description: error.message })
    },
  })

  const remove = useMutation({
    mutationFn: (key: Key) => api.keys.remove(key.id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.keys })
      setDeleting(null)
      toast.success(t.common.deleted)
    },
    onError: (error) => {
      if (!isLicenseRequired(error))
        toast.error(t.common.requestFailed, { description: error.message })
    },
  })

  const regenerate = useMutation({
    mutationFn: (key: Key) => api.keys.regenerate(key.id),
    onSuccess: ({ key, secret: value }) => {
      queryClient.invalidateQueries({ queryKey: queryKeys.keys })
      setRegenerating(null)
      setSecret({
        value,
        model: key.models[0] ?? modelOptions[0] ?? "your-model",
        mode: "created",
        revealable: key.revealable,
      })
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  const columns = useMemo(() => {
    const base = buildKeyColumns({
      canManage: canManageKey,
      canEnable: !isMember,
      onEdit: (key) => {
        setEditing(key)
        setSheetOpen(true)
      },
      onToggle: (key) => toggle.mutate(key),
      onDelete: (key) => setDeleting(key),
      // The server additionally requires that the creator can still manage the key.
      canReveal: (key) => isAdmin || (canManageKey(key) && key.created_by === user?.id),
      onReveal: (key) => setRevealing(key),
      onRegenerate: (key) => setRegenerating(key),
    })
    // Bulk disable/delete needs no license (only creating keys does).
    if (!isAdmin && !isMember) return base
    return [
      {
        id: "select",
        header: () => <DataGridTableRowSelectAll />,
        // Rows the user may not change (own account, keys outside their reach) get no checkbox.
        cell: ({ row }) => (row.getCanSelect() ? <DataGridTableRowSelect row={row} /> : null),
        size: 40,
        enableSorting: false,
        enableResizing: false,
        enableHiding: false,
      },
      ...base,
    ] satisfies typeof base
  }, [toggle.mutate, canManageKey, isAdmin, isMember, user?.id])

  const table = useTable({
    features: dataGridFeatures,
    columns,
    data: rows,
    getRowId: (row) => row.id,
    initialState: {
      columnPinning: { start: ["select", "name"], end: ["actions"] },
      // Optional metadata stays one click away in the column menu.
      columnVisibility: { note: false, created_at: false, expires_at: false },
    },
    state: { pagination, sorting, rowSelection },
    onPaginationChange: setPagination,
    onSortingChange: setSorting,
    onRowSelectionChange: setRowSelection,
    // Only keys the user may change can be selected for bulk actions.
    enableRowSelection: (row) => canManageKey(row.original),
  })
  // Drop selections that are no longer visible (filtered out or deleted).
  const selectedIds = useMemo(() => {
    const visible = new Set(rows.map((r) => r.id))
    return Object.keys(rowSelection).filter((id) => rowSelection[id] && visible.has(id))
  }, [rowSelection, rows])

  // Members can only create keys inside a project they belong to.
  const canCreate = canWriteKeys && (!isMember || projectList.length > 0)

  function openCreate() {
    setEditing(null)
    setSheetOpen(true)
  }

  const createButton = (
    <Button
      type="button"
      size="sm"
      onClick={openCreate}
      disabled={!canCreate}
    >
      <PlusIcon data-icon="inline-start" aria-hidden="true" />
      {t.keys.create}
    </Button>
  )

  const showEmpty = keys.isSuccess && allKeys.length === 0
  const hasFilters = filters.some((f) => f.values.some((v) => String(v ?? "").trim() !== ""))

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader
        title={t.keys.title}
        count={keys.isSuccess ? allKeys.length : undefined}
        actions={
          isAdmin || isMember ? (
            <>
              <Button type="button" size="sm" variant="outline" onClick={() => setBulkOpen(true)} disabled={!canCreate}>
                <LayersIcon data-icon="inline-start" aria-hidden="true" />
                {t.bulk.createButton}
              </Button>
              {/* One primary action: an empty list offers it in place. */}
              {showEmpty && canCreate ? null : createButton}
            </>
          ) : undefined
        }
      />

      <BulkBar
        count={selectedIds.length}
        run={(action) => api.keys.batch(action, selectedIds)}
        onDone={() => {
          setRowSelection({})
          queryClient.invalidateQueries({ queryKey: queryKeys.keys })
          queryClient.invalidateQueries({ queryKey: queryKeys.projects })
        }}
        onClear={() => setRowSelection({})}
        canEnable={!isMember}
        deleteTitle={t.bulk.confirmDeleteKeys(String(selectedIds.length))}
        deleteDescription={t.bulk.confirmDeleteKeysDescription}
      />

      {keys.isError ? (
        <RegionError error={keys.error} onRetry={() => keys.refetch()} />
      ) : showEmpty ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <KeyRoundIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.keys.emptyTitle}</EmptyTitle>
            <EmptyDescription>
              {t.keys.emptyDescription}
            </EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            {canCreate ? createButton : null}
          </EmptyContent>
        </Empty>
      ) : (
        <DataGrid
          table={table}
          isLoading={keys.isPending}
          loadingMode="skeleton"
          recordCount={rows.length}
          emptyMessage={t.keys.emptyFiltered}
          i18n={{ labels: dataGridLabels }}
          tableLayout={{
            columnsResizable: true,
            columnsPinnable: true,
            columnsVisibility: true,
            headerSticky: true,
            dense: true,
          }}
        >
          <Frame variant="default" spacing="sm" className="w-full">
            <FramePanel className="p-0! shadow-none!">
              <div className="flex flex-wrap items-center justify-between gap-2 px-(--frame-panel-header-px) py-2.5">
                <Filters
                  query={filterQuery}
                  fields={filterFields}
                  onQueryChange={(q) => {
                    setFilterQuery(q)
                    setPagination((p) => ({ ...p, pageIndex: 0 }))
                  }}
                  labels={filterLabels}
                  operatorLabels={filterOperatorLabels}
                  size="sm"
                  trigger={
                    <Button type="button" variant="outline" size="sm">
                      <FilterIcon data-icon="inline-start" aria-hidden />
                      {t.logs.filters}
                    </Button>
                  }
                />
                {hasFilters ? (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => setFilterQuery(defaultFilters())}
                  >
                    <FunnelXIcon data-icon="inline-start" aria-hidden />
                    {t.logs.clear}
                  </Button>
                ) : null}
              </div>
              <Separator />
              <DataGridScrollArea>
                <DataGridTable />
              </DataGridScrollArea>
            </FramePanel>
            <FrameFooter>
              <DataGridPagination />
            </FrameFooter>
          </Frame>
        </DataGrid>
      )}

      <KeyFormSheet
        open={sheetOpen}
        onOpenChange={setSheetOpen}
        editing={editing}
        modelOptions={modelOptions}
        groupOptions={groupOptions}
        projects={projectList}
        isMember={isMember}
        defaultProjectId={isMember ? (projectList[0]?.id ?? "") : undefined}
        onCreated={(value, key) =>
          setSecret({
            value,
            model: key.models[0] ?? modelOptions[0] ?? "your-model",
            mode: "created",
            revealable: key.revealable,
          })
        }
      />

      <KeyFormSheet
        bulk
        open={bulkOpen}
        onOpenChange={setBulkOpen}
        editing={null}
        modelOptions={modelOptions}
        groupOptions={groupOptions}
        projects={projectList}
        isMember={isMember}
        defaultProjectId={isMember ? (projectList[0]?.id ?? "") : undefined}
        onCreated={() => {}}
        onBulkCreated={(items, error) => setBulkResult({ items, error })}
      />

      <BulkCreatedDialog result={bulkResult} onClose={() => setBulkResult(null)} />

      <KeySecretDialog
        secret={secret?.value ?? null}
        model={secret?.model ?? ""}
        mode={secret?.mode}
        revealable={secret?.revealable}
        onClose={() => setSecret(null)}
      />

      <KeyRevealDialog
        keyItem={revealing}
        user={user}
        onClose={() => setRevealing(null)}
        onRevealed={(value, key) => {
          setRevealing(null)
          setSecret({
            value,
            model: key.models[0] ?? modelOptions[0] ?? "your-model",
            mode: "revealed",
            revealable: true,
          })
        }}
      />

      <ConfirmDeleteDialog
        open={regenerating !== null}
        title={regenerating ? t.keys.regenerate.title(regenerating.name) : ""}
        description={t.keys.regenerate.description}
        confirmLabel={t.keys.regenerate.confirm}
        pending={regenerate.isPending}
        onConfirm={() => regenerating && regenerate.mutate(regenerating)}
        onOpenChange={(open) => {
          if (!open) setRegenerating(null)
        }}
      />

      <ConfirmDeleteDialog
        open={deleting !== null}
        title={deleting ? t.keys.deleteTitle(deleting.name) : ""}
        description={t.keys.deleteDescription}
        pending={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting)}
        onOpenChange={(open) => {
          if (!open) setDeleting(null)
        }}
      />
    </div>
  )
}
