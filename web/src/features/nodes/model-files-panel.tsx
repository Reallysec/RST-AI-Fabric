// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import type { ColumnDef } from "@tanstack/react-table"
import { DownloadIcon, Trash2Icon, XIcon } from "lucide-react"
import { useState } from "react"
import { toast } from "sonner"

import { AdvancedSection } from "@/components/advanced-section"
import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog"
import { SegmentedControl } from "@/components/segmented-control"
import { Badge, type BadgeProps } from "@/components/reui/badge"
import type { DataGridFeatures } from "@/components/reui/data-grid/data-grid"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import {
  api,
  queryKeys,
  type CachedModel,
  type FabricNode,
  type ModelFileSource,
  type ModelFileTask,
  type ModelFileTaskState,
} from "@/lib/api"
import { t } from "@/lib/strings"

import { DetailTable, header, Section } from "../detail/detail-parts"
import { busyModels, formatGB, modelKey, taskFinished, visibleTasks } from "./model-files"

const m = t.nodeDetail.modelFiles

const SOURCES: { value: ModelFileSource; label: string }[] = [
  { value: "huggingface", label: "HuggingFace" },
  { value: "modelscope", label: "ModelScope" },
]
const sourceLabel = (s: ModelFileSource) => SOURCES.find((x) => x.value === s)?.label ?? s

const STATE_VARIANT: Record<ModelFileTaskState, BadgeProps["variant"]> = {
  queued: "secondary",
  downloading: "info-light",
  deleting: "info-light",
  done: "success-light",
  failed: "destructive-light",
  canceled: "secondary",
}

const finished = taskFinished
const key = modelKey


/** Download dialog: one model, one or more managed nodes (this one preselected). */
function DownloadDialog({ node, open, onOpenChange }: { node: FabricNode; open: boolean; onOpenChange: (open: boolean) => void }) {
  const queryClient = useQueryClient()
  const [source, setSource] = useState<ModelFileSource>("huggingface")
  const [model, setModel] = useState("")
  const [revision, setRevision] = useState("")
  const [nodeIds, setNodeIds] = useState<string[]>([node.id])
  const [advanced, setAdvanced] = useState(false)
  const [image, setImage] = useState("")
  const [endpoint, setEndpoint] = useState("")
  const [token, setToken] = useState("")
  const nodes = useQuery({ queryKey: queryKeys.nodes, queryFn: api.nodes.list, enabled: open })
  const capable = (nodes.data?.items ?? []).filter((x) => x.info.manage && x.info.model_files && !x.info.cluster)

  const submit = useMutation({
    mutationFn: () =>
      api.modelFiles.download({
        node_ids: nodeIds,
        source,
        model: model.trim(),
        revision: revision.trim() || undefined,
        image: image.trim() || undefined,
        hf_endpoint: endpoint.trim() || undefined,
        hf_token: token.trim() || undefined,
      }),
    onSuccess: (res) => {
      toast.success(m.form.queued(res.tasks.length), res.skipped.length ? { description: m.form.skipped(res.skipped.join(", ")) } : undefined)
      for (const id of nodeIds) queryClient.invalidateQueries({ queryKey: queryKeys.modelFiles(id) })
      setModel("")
      setRevision("")
      setToken("")
      onOpenChange(false)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-testid="model-download-dialog">
        <DialogHeader>
          <DialogTitle>{m.download}</DialogTitle>
        </DialogHeader>
        <form
          id="model-download-form"
          onSubmit={(e) => {
            e.preventDefault()
            if (model.trim() && nodeIds.length) submit.mutate()
          }}
        >
          <FieldGroup>
            <Field>
              <FieldLabel id="model-download-source-label">{m.source}</FieldLabel>
              <SegmentedControl
                value={source}
                onValueChange={setSource}
                options={SOURCES}
                ariaLabelledBy="model-download-source-label"
                testId="model-download-source"
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="model-download-model">{m.model}</FieldLabel>
              <Input
                id="model-download-model"
                value={model}
                required
                autoFocus
                className="font-mono"
                placeholder="Qwen/Qwen2.5-7B-Instruct"
                onChange={(e) => setModel(e.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="model-download-revision">{m.form.revision}</FieldLabel>
              <Input
                id="model-download-revision"
                value={revision}
                className="font-mono"
                placeholder={m.form.revisionPlaceholder}
                onChange={(e) => setRevision(e.target.value)}
              />
            </Field>
            {capable.length > 1 ? (
              <Field>
                <FieldLabel>{m.form.nodes}</FieldLabel>
                <div className="flex max-h-40 flex-col gap-2 overflow-y-auto rounded-md border p-3" data-testid="model-download-nodes">
                  {capable.map((x) => (
                    <Field key={x.id} orientation="horizontal" className="items-center gap-2">
                      <Checkbox
                        id={`model-download-node-${x.id}`}
                        checked={nodeIds.includes(x.id)}
                        onCheckedChange={(c) => setNodeIds((prev) => (c ? [...prev, x.id] : prev.filter((v) => v !== x.id)))}
                      />
                      <FieldLabel htmlFor={`model-download-node-${x.id}`} className="font-normal">
                        {x.name}
                      </FieldLabel>
                    </Field>
                  ))}
                </div>
              </Field>
            ) : null}
            <AdvancedSection open={advanced} onOpenChange={setAdvanced} setCount={[image, endpoint, token].filter((v) => v.trim()).length}>
              <Field>
                <FieldLabel htmlFor="model-download-image">{m.form.image}</FieldLabel>
                <Input
                  id="model-download-image"
                  value={image}
                  className="font-mono"
                  placeholder={m.form.imagePlaceholder}
                  onChange={(e) => setImage(e.target.value)}
                />
              </Field>
              {source === "huggingface" ? (
                <>
                  <Field>
                    <FieldLabel htmlFor="model-download-endpoint">HF_ENDPOINT</FieldLabel>
                    <Input
                      id="model-download-endpoint"
                      value={endpoint}
                      className="font-mono"
                      placeholder="https://hf-mirror.com"
                      onChange={(e) => setEndpoint(e.target.value)}
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="model-download-token">HF_TOKEN</FieldLabel>
                    <Input
                      id="model-download-token"
                      type="password"
                      autoComplete="off"
                      value={token}
                      className="font-mono"
                      onChange={(e) => setToken(e.target.value)}
                    />
                  </Field>
                </>
              ) : null}
            </AdvancedSection>
          </FieldGroup>
        </form>
        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            {t.common.cancel}
          </Button>
          <Button
            type="submit"
            form="model-download-form"
            disabled={submit.isPending || !model.trim() || nodeIds.length === 0}
            data-testid="model-download-submit"
          >
            {submit.isPending ? <Spinner data-icon="inline-start" /> : null}
            {m.form.submit}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

/** The node's cached models and model file tasks (managed Docker nodes only). */
export function ModelFilesSection({ node }: { node: FabricNode }) {
  const queryClient = useQueryClient()
  const [downloading, setDownloading] = useState(false)
  const [removing, setRemoving] = useState<CachedModel | null>(null)
  const q = useQuery({
    queryKey: queryKeys.modelFiles(node.id),
    queryFn: () => api.nodes.modelFiles(node.id),
    refetchInterval: (query) => (query.state.data?.tasks.some((x) => !finished(x.state)) ? 5_000 : 30_000),
  })
  const refresh = () => queryClient.invalidateQueries({ queryKey: queryKeys.modelFiles(node.id) })
  const cancel = useMutation({
    mutationFn: (taskId: string) => api.modelFiles.cancel(taskId),
    onSuccess: () => {
      toast.success(m.canceled)
      refresh()
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })
  const remove = useMutation({
    mutationFn: (x: CachedModel) => api.nodes.deleteModelFile(node.id, x.source, x.model),
    onSuccess: () => {
      toast.success(m.removeQueued)
      setRemoving(null)
      refresh()
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  const tasks = q.data?.tasks ?? []
  const shown = visibleTasks(tasks)
  const busy = busyModels(tasks)


  const taskColumns: ColumnDef<DataGridFeatures, ModelFileTask>[] = [
    {
      id: "model",
      header: header(m.model),
      cell: ({ row }) => (
        <span className="block truncate font-mono text-sm" title={row.original.model}>
          {row.original.model}
        </span>
      ),
      minSize: 160,
      size: 260,
    },
    {
      id: "state",
      header: header(m.state),
      cell: ({ row }) => (
        <Badge variant={STATE_VARIANT[row.original.state]} data-state={row.original.state}>
          {m.states[row.original.state]}
        </Badge>
      ),
      size: 100,
    },
    {
      id: "size",
      header: header(m.size),
      cell: ({ row }) => <span className="text-sm tabular-nums">{row.original.bytes ? formatGB(row.original.bytes) : "-"}</span>,
      size: 100,
    },
    {
      id: "message",
      header: "",
      cell: ({ row }) => (
        <span className="text-muted-foreground block truncate font-mono text-xs" title={row.original.message}>
          {row.original.message.trim().split("\n").pop()}
        </span>
      ),
      minSize: 120,
      size: 260,
    },
    {
      id: "actions",
      header: "",
      cell: ({ row }) =>
        finished(row.original.state) ? null : (
          <Button
            type="button"
            size="icon-sm"
            variant="ghost"
            aria-label={m.cancelTask}
            title={m.cancelTask}
            data-testid="model-task-cancel"
            disabled={cancel.isPending}
            onClick={() => cancel.mutate(row.original.id)}
          >
            <XIcon aria-hidden="true" />
          </Button>
        ),
      size: 56,
    },
  ]

  const cacheColumns: ColumnDef<DataGridFeatures, CachedModel>[] = [
    {
      id: "model",
      header: header(m.model),
      cell: ({ row }) => (
        <span className="block truncate font-mono text-sm font-medium" title={row.original.model}>
          {row.original.model}
        </span>
      ),
      minSize: 160,
      size: 300,
    },
    { id: "source", header: header(m.source), cell: ({ row }) => <span className="text-sm">{sourceLabel(row.original.source)}</span>, size: 120 },
    { id: "size", header: header(m.size), cell: ({ row }) => <span className="text-sm tabular-nums">{formatGB(row.original.bytes)}</span>, size: 100 },
    {
      id: "state",
      header: header(m.state),
      cell: ({ row }) =>
        row.original.complete ? (
          <Badge variant="success-light" data-complete="true">{m.complete}</Badge>
        ) : (
          <Badge variant="warning-light" data-complete="false">{m.partial}</Badge>
        ),
      size: 100,
    },
    {
      id: "actions",
      header: "",
      cell: ({ row }) => (
        <Button
          type="button"
          size="icon-sm"
          variant="ghost"
          aria-label={m.remove}
          title={m.remove}
          data-testid="model-file-delete"
          disabled={busy.has(key(row.original.source, row.original.model))}
          onClick={() => setRemoving(row.original)}
        >
          <Trash2Icon aria-hidden="true" />
        </Button>
      ),
      size: 56,
    },
  ]

  if (q.data && !q.data.supported) {
    return (
      <Section title={m.title} className="w-full min-w-0">
        <p className="text-muted-foreground text-sm" data-testid="model-files-unsupported">{m.unsupported}</p>
      </Section>
    )
  }

  return (
    <Section
      title={m.title}
      flush
      className="w-full min-w-0"
      actions={
        <Button type="button" variant="outline" size="sm" onClick={() => setDownloading(true)} data-testid="model-download-open" disabled={!q.data}>
          <DownloadIcon data-icon="inline-start" aria-hidden="true" />
          {m.download}
        </Button>
      }
    >
      <div className="flex flex-col" data-testid="model-files">
        {shown.length ? (
          <div className="border-b" data-testid="model-tasks">
            <DetailTable columns={taskColumns} rows={shown} getRowId={(x) => x.id} />
          </div>
        ) : null}
        <DetailTable
          columns={cacheColumns}
          rows={q.data ? (q.data.cache?.models ?? []) : undefined}
          getRowId={(x) => key(x.source, x.model)}
          isLoading={q.isPending}
          emptyMessage={m.empty}
        />
      </div>
      <DownloadDialog node={node} open={downloading} onOpenChange={setDownloading} />
      <ConfirmDeleteDialog
        open={removing !== null}
        title={removing ? m.removeTitle(removing.model) : ""}
        description={m.removeDescription}
        pending={remove.isPending}
        onConfirm={() => removing && remove.mutate(removing)}
        onOpenChange={(open) => !open && setRemoving(null)}
      />
    </Section>
  )
}
