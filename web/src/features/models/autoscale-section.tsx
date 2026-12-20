// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Scaling of a model's deployments: current state, replicas, history.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import type { ColumnDef } from "@tanstack/react-table"
import { Settings2Icon } from "lucide-react"
import { useState } from "react"
import { toast } from "sonner"

import { RegionError } from "@/components/region-error"
import { Badge, type BadgeProps } from "@/components/reui/badge"
import type { DataGridFeatures } from "@/components/reui/data-grid/data-grid"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import {
  api,
  queryKeys,
  type Autoscale,
  type AutoscaleReplica,
  type Model,
} from "@/lib/api"
import { formatDateTime, formatMs, formatNumber, formatRelative } from "@/lib/format"
import { t } from "@/lib/strings"

import { DetailTable, Fact, header, Section } from "../detail/detail-parts"
import { AutoscaleHistory } from "./autoscale-history"
import { AutoscaleSheet } from "./autoscale-sheet"

const s = t.models.autoscale

const STATE_VARIANT: Record<Exclude<AutoscaleReplica["state"], "">, BadgeProps["variant"]> = {
  active: "success-light",
  starting: "info-light",
  draining: "warning-light",
  stopped: "secondary",
}

const replicaColumns: ColumnDef<DataGridFeatures, AutoscaleReplica>[] = [
  {
    id: "deployment",
    header: header(s.deployment),
    cell: ({ row }) => (
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="truncate font-mono text-sm">{row.original.name}</span>
        <span className="text-muted-foreground truncate text-xs">{row.original.node_name}</span>
      </div>
    ),
    minSize: 140,
    size: 200,
    meta: { skeleton: <Skeleton className="h-8 w-28" /> },
  },
  {
    id: "state",
    header: header(t.detail.columns.status),
    cell: ({ row }) => {
      const r = row.original
      return (
        <div className="flex flex-wrap items-center gap-1.5">
          {r.state ? (
            <Badge variant={STATE_VARIANT[r.state]}>{s.state[r.state]}</Badge>
          ) : (
            <Badge variant="secondary">{t.deployments.status[r.status] ?? r.status}</Badge>
          )}
          {r.manual ? <Badge variant="outline">{s.manual}</Badge> : null}
          {r.shared ? <Badge variant="outline">{s.shared}</Badge> : null}
        </div>
      )
    },
    size: 180,
    meta: { skeleton: <Skeleton className="h-5 w-16" /> },
  },
  {
    id: "note",
    header: header(t.deployments.columns.message),
    cell: ({ row }) => {
      const r = row.original
      const text = r.note
        ? [s.reason[r.note] ?? r.note, r.retry_at ? s.retryAt(formatDateTime(r.retry_at)) : ""].filter(Boolean).join(" · ")
        : r.state === "starting"
          ? r.status_message
          : ""
      return (
        <span className="text-muted-foreground block truncate text-xs" title={text}>
          {text || "-"}
        </span>
      )
    },
    minSize: 160,
    size: 280,
    meta: { skeleton: <Skeleton className="h-4 w-32" /> },
  },
  {
    id: "since",
    header: header(t.deployments.columns.updated),
    cell: ({ row }) => (
      <span className="text-muted-foreground text-xs">{formatRelative(row.original.state_since)}</span>
    ),
    size: 110,
    meta: { skeleton: <Skeleton className="h-4 w-16" /> },
  },
]

const isRunning = (r: AutoscaleReplica) =>
  r.state ? r.state === "active" || r.state === "starting" : r.status === "running" || r.status === "starting"

export function AutoscaleSection({ model }: { model: Model }) {
  const queryClient = useQueryClient()
  const [editing, setEditing] = useState(false)
  const key = queryKeys.modelAutoscale(model.id)
  const view = useQuery({ queryKey: key, queryFn: () => api.models.autoscale(model.id), refetchInterval: 10_000 })
  const resume = useMutation({
    mutationFn: () => api.models.resumeAutoscale(model.id),
    onSuccess: (data) => {
      queryClient.setQueryData(key, data)
      toast.success(s.resumed)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  const data = view.data
  const enabled = data?.config.enabled ?? false
  const scalable = data?.replicas.filter((r) => !r.shared) ?? []
  const held = data?.replicas.some((r) => r.manual || r.retry_at) ?? false

  return (
    <Section
      title={s.title}
      flush
      className="w-full min-w-0"
      actions={
        data ? (
          <div className="flex shrink-0 items-center gap-2">
            <Badge variant={enabled ? "success-light" : "secondary"}>
              {enabled ? t.common.enabled : t.common.disabled}
            </Badge>
            {enabled && held ? (
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={resume.isPending}
                onClick={() => resume.mutate()}
                data-testid="autoscale-resume"
              >
                {s.resume}
              </Button>
            ) : null}
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() => setEditing(true)}
              data-testid="autoscale-edit"
            >
              <Settings2Icon data-icon="inline-start" aria-hidden="true" />
              {s.edit}
            </Button>
          </div>
        ) : null
      }
    >
      {view.isError ? (
        <RegionError error={view.error} onRetry={() => view.refetch()} />
      ) : (
        <>
          {data && enabled ? <AutoscaleFacts data={data} /> : null}
          <DetailTable
            columns={replicaColumns}
            rows={data?.replicas}
            getRowId={(r) => r.deployment_id}
            isLoading={view.isPending}
            emptyMessage={s.noReplicas}
          />
          {data ? <AutoscaleHistory modelId={model.id} live={enabled} /> : null}
        </>
      )}
      {data ? (
        <AutoscaleSheet
          model={model}
          data={data}
          replicas={scalable.length}
          running={scalable.filter(isRunning).length}
          open={editing}
          onOpenChange={setEditing}
        />
      ) : null}
    </Section>
  )
}

const round1 = (v: number) => formatNumber(Math.round(v * 10) / 10)

/** Why no replica is started although one is needed, or what it is waiting for. */
function statusText({ config, status, replicas }: Autoscale) {
  if (!status) return ""
  if (status.note === "no_replica") {
    const blocked = status.blocked.map((b) => {
      const r = replicas.find((x) => x.deployment_id === b.deployment_id)
      const why = s.reason[b.reason] ?? b.reason
      return t.common.withDetail(
        r?.name ?? b.deployment_id,
        b.reason === "start_failed" && r?.retry_at ? [why, s.retryAt(formatDateTime(r.retry_at))].join(" · ") : why
      )
    })
    return [s.note.no_replica, ...blocked].join("\n")
  }
  if (status.note) return s.note[status.note] ?? status.note
  if (status.busy && status.starting === 0)
    return s.busy(s.reason[status.busy] ?? status.busy, status.busy_seconds, config.scale_up_seconds)
  return ""
}

function AutoscaleFacts({ data }: { data: Autoscale }) {
  const { config, status } = data
  const text = statusText(data)
  return (
    <div className="flex flex-col gap-3 border-b px-4 py-3">
      <dl className="grid grid-cols-2 gap-4 @2xl:grid-cols-5">
        <Fact label={s.running}>
          <span className="tabular-nums">
            {status ? formatNumber(status.serving) : "-"}
            <span className="text-muted-foreground">
              {" / "}
              {s.range(status?.min_replicas || config.min_replicas, config.max_replicas)}
            </span>
          </span>
          {status?.scheduled ? (
            <Badge variant="outline" className="ml-1.5">
              {s.scheduled}
            </Badge>
          ) : null}
        </Fact>
        <Fact label={s.load}>
          <span className="tabular-nums">
            {status ? round1(status.load_per_replica) : "-"}
            <span className="text-muted-foreground"> / {formatNumber(config.scale_up_load)}</span>
          </span>
        </Fact>
        <Fact label={s.queued}>
          <span className="tabular-nums">{status ? formatNumber(status.queued) : "-"}</span>
        </Fact>
        {config.scale_up_queue_ms > 0 ? (
          <Fact label={s.queueWait}>
            <span className="tabular-nums">
              {formatMs(status?.queue_ms)}
              <span className="text-muted-foreground"> / {formatMs(config.scale_up_queue_ms)}</span>
            </span>
          </Fact>
        ) : null}
        {config.scale_up_ttft_ms > 0 ? (
          <Fact label={s.ttft}>
            <span className="tabular-nums">
              {formatMs(status?.ttft_ms)}
              <span className="text-muted-foreground"> / {formatMs(config.scale_up_ttft_ms)}</span>
            </span>
          </Fact>
        ) : null}
      </dl>
      {text ? (
        <p
          role="status"
          className="text-warning-foreground dark:text-warning text-xs whitespace-pre-line"
          data-testid="autoscale-status"
        >
          {text}
        </p>
      ) : null}
    </div>
  )
}
