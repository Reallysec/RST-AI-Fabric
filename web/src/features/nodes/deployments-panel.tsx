// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useNavigate } from "@tanstack/react-router"
import { useTable, type ColumnDef } from "@tanstack/react-table"
import {
  BoxesIcon,
  DownloadIcon,
  FileTextIcon,
  HistoryIcon,
  LibraryIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlayIcon,
  PlugIcon,
  PlusIcon,
  SquareIcon,
  CopyIcon,
  Trash2Icon,
  UploadIcon,
} from "lucide-react"
import { useEffect, useMemo, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog"
import { RegionError } from "@/components/region-error"
import { Badge, type BadgeProps } from "@/components/reui/badge"
import { CodeBlock } from "@/components/reui/code-block/code-block"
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
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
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
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import {
  api,
  queryKeys,
  type Deployment,
  type DeploymentStatus,
  type FabricNode,
} from "@/lib/api"
import { formatRelative } from "@/lib/format"
import { dataGridLabels, t } from "@/lib/strings"

import { gpuText } from "./deployment-args"
import { DeploymentFormSheet } from "./deployment-form-sheet"
import { HistorySheet } from "./deployment-history"
import { ImportDialog } from "./deployment-import-dialog"
import { ModelCatalogDialog } from "./model-catalog-dialog"

const STATUS_VARIANT: Record<DeploymentStatus, BadgeProps["variant"]> = {
  pending: "secondary",
  starting: "info-light",
  running: "success-light",
  stopped: "secondary",
  error: "destructive-light",
}

type Actions = {
  onToggle: (d: Deployment) => void
  onEdit: (d: Deployment) => void
  onDelete: (d: Deployment) => void
  onLogs: (d: Deployment) => void
  onRegister: (d: Deployment) => void
  onHistory: (d: Deployment) => void
  /** Absent for deployments that cannot have replicas (on a Kubernetes cluster). */
  onReplicas?: (d: Deployment) => void
}

/** The replica group of d: its own id unless it is a replica. */
function groupOf(d: Deployment): string {
  return d.placement?.group || d.id
}

function buildColumns(a: Actions, groupSize: (d: Deployment) => number): ColumnDef<DataGridFeatures, Deployment>[] {
  return [
    {
      accessorKey: "name",
      id: "name",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="truncate font-mono text-sm font-medium">{row.original.name}</span>
          <span className="text-muted-foreground truncate text-xs">{row.original.node_name}</span>
        </div>
      ),
      minSize: 140,
      size: 170,
      meta: { headerTitle: t.deployments.columns.name, skeleton: <Skeleton className="h-8 w-24" /> },
    },
    {
      accessorKey: "model",
      id: "model",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="truncate font-mono text-xs" title={row.original.model}>
            {row.original.model}
          </span>
          <span className="text-muted-foreground truncate font-mono text-xs">
            {row.original.engine === "vllm" ? null : `${t.deployments.engines[row.original.engine]} · `}
            {row.original.served_model_name}
          </span>
        </div>
      ),
      minSize: 180,
      size: 240,
      meta: { headerTitle: t.deployments.columns.model, skeleton: <Skeleton className="h-8 w-32" /> },
    },
    {
      accessorKey: "port",
      id: "port",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <div className="flex flex-col gap-0.5 font-mono text-xs tabular-nums">
          <span>:{row.original.port}</span>
          <span className="text-muted-foreground" title={gpuText(row.original)}>
            GPU {row.original.gpu_count || row.original.gpus || "all"}
          </span>
        </div>
      ),
      size: 100,
      meta: { headerTitle: t.deployments.columns.port, skeleton: <Skeleton className="h-8 w-12" /> },
    },
    {
      accessorKey: "status",
      id: "status",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => {
        const d = row.original
        return (
          <div className="flex min-w-0 flex-col gap-1">
            <div className="flex items-center gap-1.5">
              <Badge variant={STATUS_VARIANT[d.status] ?? "secondary"}>
                {t.deployments.status[d.status] ?? d.status}
              </Badge>
              {d.status === "pending" || d.status === "starting" ? <Spinner className="size-3" /> : null}
            </div>
            {d.status_message ? (
              <span
                className="text-muted-foreground block truncate text-xs"
                title={d.status_message}
              >
                {d.status_message}
              </span>
            ) : null}
          </div>
        )
      },
      minSize: 160,
      size: 240,
      meta: { headerTitle: t.deployments.columns.status, skeleton: <Skeleton className="h-5 w-16" /> },
    },
    {
      accessorKey: "status_at",
      id: "status_at",
      header: ({ column }) => <DataGridColumnHeader column={column} />,
      cell: ({ row }) => (
        <span className="text-muted-foreground text-xs">{formatRelative(row.original.status_at)}</span>
      ),
      size: 110,
      meta: { headerTitle: t.deployments.columns.updated, skeleton: <Skeleton className="h-4 w-16" /> },
    },
    {
      id: "actions",
      header: "",
      cell: ({ row }) => {
        const d = row.original
        const running = d.desired_state === "running"
        return (
          <div className="flex items-center justify-end gap-1">
            <Button type="button" variant="ghost" size="sm" onClick={() => a.onToggle(d)}>
              {running ? (
                <SquareIcon data-icon="inline-start" aria-hidden="true" />
              ) : (
                <PlayIcon data-icon="inline-start" aria-hidden="true" />
              )}
              {running ? t.deployments.stop : t.deployments.start}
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
              <DropdownMenuContent side="bottom" align="end" className="min-w-44">
                <DropdownMenuGroup>
                  <DropdownMenuItem onClick={() => a.onLogs(d)}>
                    <FileTextIcon aria-hidden="true" />
                    {t.deployments.logs}
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={() => a.onRegister(d)}>
                    <PlugIcon aria-hidden="true" />
                    {t.deployments.register}
                  </DropdownMenuItem>
                  {a.onReplicas && !d.gpu_count ? (
                    <DropdownMenuItem onClick={() => a.onReplicas?.(d)}>
                      <CopyIcon aria-hidden="true" />
                      {t.deployments.replicas}
                      {groupSize(d) > 1 ? <Badge variant="secondary" className="ms-auto">{groupSize(d)}</Badge> : null}
                    </DropdownMenuItem>
                  ) : null}
                  <DropdownMenuItem onClick={() => a.onEdit(d)}>
                    <PencilIcon aria-hidden="true" />
                    {t.common.edit}
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={() => a.onHistory(d)}>
                    <HistoryIcon aria-hidden="true" />
                    {t.deployments.history.menu}
                  </DropdownMenuItem>
                  <DropdownMenuItem render={<a href={api.deployments.exportUrl(d.id)} download />}>
                    <DownloadIcon aria-hidden="true" />
                    {t.deployments.export}
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem variant="destructive" onClick={() => a.onDelete(d)}>
                    <Trash2Icon aria-hidden="true" />
                    {t.common.delete}
                  </DropdownMenuItem>
                </DropdownMenuGroup>
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
        )
      },
      size: 140,
      enableResizing: false,
      meta: { skeleton: <Skeleton className="h-6 w-20" /> },
    },
  ]
}

function LogsSheet({ deployment, onClose }: { deployment: Deployment | null; onClose: () => void }) {
  return (
    <Sheet open={deployment !== null} onOpenChange={(open) => !open && onClose()}>
      <SheetContent className="w-full gap-0 sm:max-w-3xl">
        <SheetHeader>
          <SheetTitle>{deployment ? t.deployments.logsTitle(deployment.name) : ""}</SheetTitle>
        </SheetHeader>
        <div className="min-h-0 flex-1 overflow-y-auto px-4 py-2">
          {deployment?.logs_tail ? (
            <CodeBlock code={deployment.logs_tail} language="text" highlight={false} />
          ) : (
            <p className="text-muted-foreground text-sm">{t.deployments.noLogs}</p>
          )}
        </div>
      </SheetContent>
    </Sheet>
  )
}

function RegisterDialog({ deployment, inCluster, onClose }: { deployment: Deployment | null; inCluster: boolean; onClose: () => void }) {
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const [modelName, setModelName] = useState("")
  const [host, setHost] = useState("")
  /** "" = the base model. */
  const [lora, setLora] = useState("")

  useEffect(() => {
    if (deployment) {
      setLora("")
      setModelName(deployment.served_model_name)
      setHost("")
    }
  }, [deployment])

  const register = useMutation({
    mutationFn: () =>
      api.deployments.register(deployment!.id, {
        model_name: modelName.trim() || undefined,
        host: host.trim() || undefined,
        lora: lora || undefined,
      }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.models })
      toast.success(t.deployments.registered, {
        // Not a <Link>: toasts render outside the router.
        action: { label: t.deployments.goModels, onClick: () => navigate({ to: "/models" }) },
      })
      onClose()
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  const served = [
    { value: "", label: deployment?.served_model_name ?? "" },
    ...(deployment?.loras ?? []).map((l) => ({ value: l.name, label: l.name })),
  ]

  function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    register.mutate()
  }

  return (
    <Dialog open={deployment !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-md">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>{deployment ? t.deployments.registerTitle(deployment.name) : ""}</DialogTitle>
            {inCluster ? null : <DialogDescription>{t.deployments.registerDescription}</DialogDescription>}
          </DialogHeader>
          <FieldGroup className="gap-4">
            {served.length > 1 ? (
              <Field className="gap-2">
                <FieldLabel htmlFor="reg-served">{t.deployments.registerServed}</FieldLabel>
                <Select
                  value={lora}
                  items={served}
                  onValueChange={(v) => {
                    setLora(v ?? "")
                    setModelName(v || (deployment?.served_model_name ?? ""))
                  }}
                >
                  <SelectTrigger id="reg-served" size="sm" className="w-full font-mono">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {served.map((o) => (
                      <SelectItem key={o.value} value={o.value} className="font-mono">
                        {o.label}
                        {o.value === "" ? null : <Badge variant="secondary">LoRA</Badge>}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
            ) : null}
            <Field className="gap-2">
              <FieldLabel htmlFor="reg-model">{t.deployments.registerModel}</FieldLabel>
              <Input
                id="reg-model"
                value={modelName}
                className="font-mono"
                onChange={(e) => setModelName(e.target.value)}
              />
            </Field>
            <Field className="gap-2">
              <FieldLabel htmlFor="reg-host">{t.deployments.registerHost}</FieldLabel>
              <Input
                id="reg-host"
                value={host}
                placeholder="10.0.0.5"
                className="font-mono"
                onChange={(e) => setHost(e.target.value)}
              />
              <FieldDescription>{inCluster ? t.deployments.registerHostCluster : t.deployments.registerHostHint}</FieldDescription>
            </Field>
          </FieldGroup>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>
              {t.common.cancel}
            </Button>
            <Button type="submit" disabled={register.isPending}>
              {register.isPending ? <Spinner data-icon="inline-start" /> : null}
              {t.common.save}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function ReplicasDialog({ deployment, current, onClose }: { deployment: Deployment | null; current: number; onClose: () => void }) {
  const queryClient = useQueryClient()
  const [count, setCount] = useState("1")
  useEffect(() => {
    if (deployment) setCount(String(current))
  }, [deployment, current])
  const n = Number(count)
  const valid = Number.isInteger(n) && n >= 1 && n <= 8
  const save = useMutation({
    mutationFn: () => api.deployments.setReplicas(deployment!.id, n),
    onSuccess: ({ registered }) => {
      queryClient.invalidateQueries({ queryKey: queryKeys.deployments })
      queryClient.invalidateQueries({ queryKey: queryKeys.models })
      if (registered === 0) toast.warning(t.deployments.replicasSaved(n), { description: t.deployments.replicasUnregistered })
      else toast.success(t.deployments.replicasSaved(n))
      onClose()
    },
    onError: (error) => {
      // Some replicas may have been added before the error.
      queryClient.invalidateQueries({ queryKey: queryKeys.deployments })
      toast.error(t.common.requestFailed, { description: error.message })
    },
  })
  function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (valid) save.mutate()
  }
  return (
    <Dialog open={deployment !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-sm">
        <form onSubmit={submit} className="flex flex-col gap-4">
          <DialogHeader>
            <DialogTitle>{deployment ? t.deployments.replicasTitle(deployment.name) : ""}</DialogTitle>
            <DialogDescription>{t.deployments.replicasDescription}</DialogDescription>
          </DialogHeader>
          <Field className="gap-2">
            <FieldLabel htmlFor="replicas-count">{t.deployments.replicas}</FieldLabel>
            <Input
              id="replicas-count"
              type="number"
              min={1}
              max={8}
              step={1}
              value={count}
              aria-invalid={!valid}
              className="w-24 font-mono tabular-nums"
              onChange={(e) => setCount(e.target.value)}
            />
          </Field>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>
              {t.common.cancel}
            </Button>
            <Button type="submit" disabled={!valid || n === current || save.isPending}>
              {save.isPending ? <Spinner data-icon="inline-start" /> : null}
              {t.common.save}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

export function DeploymentsPanel({ nodes }: { nodes: FabricNode[] }) {
  const queryClient = useQueryClient()
  const deployments = useQuery({
    queryKey: queryKeys.deployments,
    queryFn: () => api.deployments.list(),
    // Poll fast only while something is coming up.
    refetchInterval: (q) =>
      (q.state.data?.items ?? []).some((d) => d.status === "pending" || d.status === "starting")
        ? 5_000
        : 15_000,
  })

  const [sheetOpen, setSheetOpen] = useState(false)
  const [editing, setEditing] = useState<Deployment | null>(null)
  const [deleting, setDeleting] = useState<Deployment | null>(null)
  const [logsOf, setLogsOf] = useState<Deployment | null>(null)
  const [registering, setRegistering] = useState<Deployment | null>(null)
  const [historyOf, setHistoryOf] = useState<Deployment | null>(null)
  const [replicasOf, setReplicasOf] = useState<Deployment | null>(null)
  const [importOpen, setImportOpen] = useState(false)
  const [catalogOpen, setCatalogOpen] = useState(false)

  const invalidate = () => queryClient.invalidateQueries({ queryKey: queryKeys.deployments })
  const toggle = useMutation({
    mutationFn: (d: Deployment) =>
      api.deployments.update(d.id, {
        desired_state: d.desired_state === "running" ? "stopped" : "running",
      }),
    onSuccess: ({ deployment }) => {
      invalidate()
      toast.success(deployment.desired_state === "running" ? t.deployments.started : t.deployments.stopped)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })
  const remove = useMutation({
    mutationFn: (d: Deployment) => api.deployments.remove(d.id),
    onSuccess: () => {
      invalidate()
      setDeleting(null)
      toast.success(t.common.deleted)
    },
    onError: (error) => {
      toast.error(t.common.requestFailed, { description: error.message })
      setDeleting(null)
    },
  })

  const rows = useMemo(() => deployments.data?.items ?? [], [deployments.data])
  const groupSizes = useMemo(() => {
    const m = new Map<string, number>()
    for (const d of rows) m.set(groupOf(d), (m.get(groupOf(d)) ?? 0) + 1)
    return m
  }, [rows])
  const columns = useMemo(
    () =>
      buildColumns({
        onToggle: (d) => toggle.mutate(d),
        onEdit: (d) => {
          setEditing(d)
          setSheetOpen(true)
        },
        onDelete: setDeleting,
        onLogs: setLogsOf,
        onRegister: setRegistering,
        onHistory: setHistoryOf,
        onReplicas: setReplicasOf,
      }, (d) => groupSizes.get(groupOf(d)) ?? 1),
    [toggle.mutate, groupSizes]
  )
  // Keep the logs sheet showing fresh logs_tail as polling updates the list.
  const liveLogs = logsOf ? (rows.find((d) => d.id === logsOf.id) ?? logsOf) : null
  const table = useTable({
    features: dataGridFeatures,
    columns,
    data: rows,
    getRowId: (r) => r.id,
  })

  const hasManaged = nodes.some((n) => n.info?.manage)
  const createButton = (
    <Button
      type="button"
      size="sm"
      disabled={!hasManaged}
      onClick={() => {
        setEditing(null)
        setSheetOpen(true)
      }}
    >
      <PlusIcon data-icon="inline-start" aria-hidden="true" />
      {t.deployments.create}
    </Button>
  )

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        {/* Without a managed node nothing can be deployed: say why, once. */}
        {hasManaged || rows.length === 0 ? <span /> : (
          <p className="text-muted-foreground text-xs">{t.deployments.noManagedNodes}</p>
        )}
        {hasManaged && rows.length === 0 ? null : (
          <div className="flex items-center gap-2">
            <DropdownMenu>
              <DropdownMenuTrigger
                render={
                  <Button type="button" size="icon-sm" variant="outline" aria-label={t.common.actionsFor(t.deployments.title)} data-testid="deployments-more" />
                }
              >
                <MoreHorizontalIcon aria-hidden="true" />
              </DropdownMenuTrigger>
              <DropdownMenuContent side="bottom" align="end" className="min-w-44">
                <DropdownMenuGroup>
                  <DropdownMenuItem onClick={() => setImportOpen(true)}>
                    <UploadIcon aria-hidden="true" />
                    {t.deployments.import.title}
                  </DropdownMenuItem>
                  <DropdownMenuItem disabled={rows.length === 0} render={<a href={api.deployments.exportUrl()} download />}>
                    <DownloadIcon aria-hidden="true" />
                    {t.deployments.exportAll}
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={() => setCatalogOpen(true)}>
                    <LibraryIcon aria-hidden="true" />
                    {t.deployments.modelCatalog.title}
                  </DropdownMenuItem>
                </DropdownMenuGroup>
              </DropdownMenuContent>
            </DropdownMenu>
            {createButton}
          </div>
        )}
      </div>

      {deployments.isError ? (
        <RegionError error={deployments.error} onRetry={() => deployments.refetch()} />
      ) : deployments.isSuccess && rows.length === 0 ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <BoxesIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.deployments.emptyTitle}</EmptyTitle>
            <EmptyDescription>
              {hasManaged ? t.deployments.emptyDescription : t.deployments.noManagedNodes}
            </EmptyDescription>
          </EmptyHeader>
          {hasManaged ? (
            <EmptyContent className="flex-row justify-center">
              {createButton}
              <Button type="button" size="sm" variant="outline" onClick={() => setImportOpen(true)}>
                {t.deployments.import.title}
              </Button>
            </EmptyContent>
          ) : null}
        </Empty>
      ) : (
        <DataGrid
          table={table}
          isLoading={deployments.isPending}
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

      <DeploymentFormSheet
        open={sheetOpen}
        onOpenChange={setSheetOpen}
        editing={editing}
        nodes={nodes}
      />
      <LogsSheet deployment={liveLogs} onClose={() => setLogsOf(null)} />
      <HistorySheet deployment={historyOf} onClose={() => setHistoryOf(null)} />
      <ReplicasDialog
        deployment={replicasOf}
        current={replicasOf ? (groupSizes.get(groupOf(replicasOf)) ?? 1) : 1}
        onClose={() => setReplicasOf(null)}
      />
      <ModelCatalogDialog open={catalogOpen} onOpenChange={setCatalogOpen} />
      <ImportDialog open={importOpen} onOpenChange={setImportOpen} />
      <RegisterDialog
        deployment={registering}
        inCluster={nodes.some((n) => n.id === registering?.node_id && n.info?.cluster && !n.info.cluster.node_port)}
        onClose={() => setRegistering(null)} />
      <ConfirmDeleteDialog
        open={deleting !== null}
        title={deleting ? t.deployments.deleteTitle(deleting.name) : ""}
        description={t.deployments.deleteDescription}
        pending={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting)}
        onOpenChange={(open) => !open && setDeleting(null)}
      />
    </div>
  )
}
