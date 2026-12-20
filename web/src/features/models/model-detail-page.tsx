// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQuery } from "@tanstack/react-query"
import { useParams } from "@tanstack/react-router"
import type { ColumnDef } from "@tanstack/react-table"
import { PencilIcon } from "lucide-react"
import { useMemo, useState } from "react"

import { EngineStats } from "@/components/engine-stats"
import { PageHeader } from "@/components/page-header"
import { RegionError } from "@/components/region-error"
import { Badge } from "@/components/reui/badge"
import type { DataGridFeatures } from "@/components/reui/data-grid/data-grid"
import { Button } from "@/components/ui/button"
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty"
import { Skeleton } from "@/components/ui/skeleton"
import { useCanWrite } from "@/hooks/use-can-write"
import {
  ApiError,
  api,
  queryKeys,
  type Model,
  type ModelStats,
  type StatsRange,
  type Upstream,
} from "@/lib/api"
import { formatMs, formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

import {
  compactCell,
  costCell,
  DetailMetrics,
  DetailTable,
  Fact,
  header,
  KeyLink,
  numberCell,
  RangeActions,
  RecentRequests,
  Section,
} from "../detail/detail-parts"
import { AutoscaleSection } from "./autoscale-section"
import { BenchmarkSection } from "./benchmark-section"
import { ModelFormSheet } from "./model-form-sheet"
import { UpstreamStatus } from "./models-page"
import { providerLabel } from "./providers"

type Traffic = ModelStats["upstreams"][number]
type TopKey = ModelStats["top_keys"][number]

/** One configured upstream with its traffic, or traffic from a host no longer configured. */
type UpstreamRow = { id: string; host: string; upstream: Upstream | null; traffic: Traffic | null }

function price(value: number) {
  return value.toFixed(value % 1 === 0 ? 0 : 2)
}

/** Request logs record the upstream as host:port (Go url.Host). */
function hostOf(url: string) {
  try {
    return new URL(url).host
  } catch {
    return url
  }
}

function upstreamRows(model: Model, traffic: Traffic[]): UpstreamRow[] {
  const byHost = new Map(traffic.map((tr) => [tr.upstream, tr]))
  const rows: UpstreamRow[] = model.upstreams.map((u) => {
    const host = hostOf(u.url)
    return { id: u.id, host, upstream: u, traffic: byHost.get(host) ?? null }
  })
  const configured = new Set(rows.map((r) => r.host))
  for (const tr of traffic) {
    if (!configured.has(tr.upstream)) {
      rows.push({ id: `removed:${tr.upstream}`, host: tr.upstream, upstream: null, traffic: tr })
    }
  }
  return rows
}

const upstreamColumns: ColumnDef<DataGridFeatures, UpstreamRow>[] = [
  {
    id: "upstream",
    header: header(t.detail.columns.upstream),
    cell: ({ row }) => {
      const { upstream, host } = row.original
      return (
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="truncate font-mono text-xs" title={upstream?.url ?? host}>
            {upstream?.url ?? host}
          </span>
          <span className="text-muted-foreground truncate font-mono text-xs">
            {upstream
              ? `${upstream.upstream_model} · ${providerLabel(upstream.provider, upstream.url)}`
              : t.detail.removedUpstream}
          </span>
        </div>
      )
    },
    minSize: 200,
    size: 300,
    meta: { skeleton: <Skeleton className="h-8 w-48" /> },
  },
  {
    id: "status",
    header: header(t.detail.columns.status),
    cell: ({ row }) => {
      const u = row.original.upstream
      if (!u) return <Badge variant="secondary">{t.detail.removedUpstream}</Badge>
      return (
        <div className="flex flex-wrap items-center gap-1.5">
          <UpstreamStatus upstream={u} />
          {u.inflight > 0 ? (
            <Badge variant="info-light" className="tabular-nums">
              {t.models.inflight(formatNumber(u.inflight))}
            </Badge>
          ) : null}
        </div>
      )
    },
    size: 150,
    meta: { skeleton: <Skeleton className="h-5 w-16" /> },
  },
  {
    id: "load",
    header: header(t.detail.columns.load),
    cell: ({ row }) => {
      const u = row.original.upstream
      return u?.enabled && !u.auto_state ? <EngineStats engine={u.engine} /> : <span className="text-muted-foreground text-xs">-</span>
    },
    size: 260,
    meta: { skeleton: <Skeleton className="h-4 w-40" /> },
  },
  {
    id: "requests",
    header: header(t.detail.columns.requests),
    cell: ({ row }) => numberCell(row.original.traffic?.requests ?? 0),
    size: 100,
    meta: { skeleton: <Skeleton className="h-4 w-12" /> },
  },
  {
    id: "errors",
    header: header(t.detail.columns.errors),
    cell: ({ row }) => {
      const errors = row.original.traffic?.errors ?? 0
      return (
        <span className={`text-sm tabular-nums ${errors > 0 ? "text-destructive" : ""}`}>
          {formatNumber(errors)}
        </span>
      )
    },
    size: 90,
    meta: { skeleton: <Skeleton className="h-4 w-10" /> },
  },
  {
    id: "latency",
    header: header(t.detail.columns.avgLatency),
    cell: ({ row }) => (
      <span className="text-sm tabular-nums">
        {row.original.traffic?.requests ? formatMs(row.original.traffic.avg_latency_ms) : "-"}
      </span>
    ),
    size: 110,
    meta: { skeleton: <Skeleton className="h-4 w-14" /> },
  },
]

const topKeyColumns: ColumnDef<DataGridFeatures, TopKey>[] = [
  {
    id: "key",
    header: header(t.detail.columns.key),
    cell: ({ row }) => <KeyLink keyId={row.original.key_id} name={row.original.key_name} />,
    minSize: 140,
    size: 220,
    meta: { skeleton: <Skeleton className="h-4 w-28" /> },
  },
  {
    id: "requests",
    header: header(t.detail.columns.requests),
    cell: ({ row }) => numberCell(row.original.requests),
    size: 100,
    meta: { skeleton: <Skeleton className="h-4 w-12" /> },
  },
  {
    id: "tokens",
    header: header(t.detail.columns.tokens),
    cell: ({ row }) => compactCell(row.original.tokens),
    size: 100,
    meta: { skeleton: <Skeleton className="h-4 w-12" /> },
  },
  {
    id: "cost",
    header: header(t.detail.columns.cost),
    cell: ({ row }) => costCell(row.original.cost),
    size: 100,
    meta: { skeleton: <Skeleton className="h-4 w-12" /> },
  },
]

function ModelConfig({ m }: { m: Model }) {
  return (
    <dl className="grid grid-cols-1 gap-4 sm:grid-cols-2">
      <Fact label={t.models.columns.price}>
        <span className="tabular-nums">{t.models.priceValue(price(m.input_price), price(m.output_price))}</span>
      </Fact>
      {m.request_price > 0 ? (
        <Fact label={t.models.form.requestPrice}>
          <span className="tabular-nums">{m.request_price}</span>
        </Fact>
      ) : null}
      <Fact label={t.models.columns.concurrency}>
        <span className="flex flex-wrap items-center gap-1.5 tabular-nums">
          {m.max_concurrency > 0 ? formatNumber(m.max_concurrency) : t.common.unlimited}
          {m.priority_scheduling ? (
            <Badge variant="primary-light">{t.models.priorityScheduling}</Badge>
          ) : null}
        </span>
      </Fact>
      <Fact label={t.models.form.aliases}>
        {m.aliases.length === 0 ? (
          <span className="text-muted-foreground">{t.common.none}</span>
        ) : (
          <span className="flex flex-wrap gap-1">
            {m.aliases.map((a) => (
              <Badge key={a} variant="outline" className="font-mono">
                {a}
              </Badge>
            ))}
          </span>
        )}
      </Fact>
      <Fact label={t.models.form.fallback}>
        {m.fallback_models?.length ? (
          <span className="font-mono">{m.fallback_models.join(" → ")}</span>
        ) : (
          <span className="text-muted-foreground">{t.models.form.fallbackNone}</span>
        )}
      </Fact>
      {m.context_window > 0 || m.long_context_model ? (
        <Fact label={t.models.form.contextWindow}>
          <span className="tabular-nums">
            {m.context_window > 0 ? formatNumber(m.context_window) : "-"}
            {m.long_context_model ? (
              <span className="text-muted-foreground">
                {" · "}
                {t.models.form.longContext} <span className="font-mono">{m.long_context_model}</span>
              </span>
            ) : null}
          </span>
        </Fact>
      ) : null}
      {m.thinking || m.max_tokens_cap > 0 || m.block_image || m.block_audio ? (
        <Fact label={t.models.form.requestGroup}>
          <span className="flex flex-wrap gap-1">
            {m.thinking ? (
              <Badge variant="outline">
                {t.models.form.thinking} · {t.models.form.thinkingMode[m.thinking]}
              </Badge>
            ) : null}
            {m.max_tokens_cap > 0 ? (
              <Badge variant="outline" className="tabular-nums">
                max_tokens ≤ {formatNumber(m.max_tokens_cap)}
              </Badge>
            ) : null}
            {m.block_image ? <Badge variant="outline">{t.models.noImageInput}</Badge> : null}
            {m.block_audio ? <Badge variant="outline">{t.models.noAudioInput}</Badge> : null}
          </span>
        </Fact>
      ) : null}
      {m.cache_mode ? (
        <Fact label={t.models.cache.title}>
          <span className="tabular-nums">
            {t.models.cache.modes[m.cache_mode]} · {formatNumber(Math.round(m.cache_ttl / 60))} {t.models.cache.minutes}
          </span>
        </Fact>
      ) : null}
    </dl>
  )
}

export function ModelDetailPage() {
  const { modelId } = useParams({ strict: false }) as { modelId: string }
  const [range, setRange] = useState<StatsRange>("24h")
  const [editOpen, setEditOpen] = useState(false)
  const { canWrite, hidesModels } = useCanWrite()

  const stats = useQuery({
    queryKey: queryKeys.modelStats(modelId, range),
    queryFn: () => api.models.stats(modelId, range),
    refetchInterval: 15_000, // live upstream health, like the models page's engine stats
    retry: (count, error) => !(error instanceof ApiError && error.status === 404) && count < 2,
    enabled: !hidesModels,
  })
  // The edit sheet needs every model for the fallback choice.
  const models = useQuery({ queryKey: queryKeys.models, queryFn: api.models.list, enabled: canWrite })

  const data = stats.data
  const m = data?.model
  const rows = useMemo(() => (data ? upstreamRows(data.model, data.upstreams) : undefined), [data])
  const notFound = stats.error instanceof ApiError && stats.error.status === 404

  // Same as the models page: model configuration is not shown to project members and auditors.
  if (hidesModels) {
    return (
      <Empty className="min-h-[60svh]">
        <EmptyHeader>
          <EmptyTitle>{t.errors.notFoundTitle}</EmptyTitle>
          <EmptyDescription>{t.errors.notFoundDescription}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  }


  if (notFound) {
    return (
      <div className="flex w-full flex-col gap-6">
        <RegionError error={new Error(t.detail.modelNotFound)} />
      </div>
    )
  }

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader
        title={m?.name ?? ""}
        badge={
          m ? (
            m.enabled ? (
              <Badge variant="success-light">{t.common.enabled}</Badge>
            ) : (
              <Badge variant="secondary">{t.common.disabled}</Badge>
            )
          ) : (
            <Skeleton className="h-5 w-32" />
          )
        }
        actions={
          <>
            <RangeActions
              range={range}
              onRangeChange={setRange}
              onRefresh={() => stats.refetch()}
              refreshing={stats.isFetching}
            />
            {m && canWrite ? (
              <Button type="button" size="sm" onClick={() => setEditOpen(true)}>
                <PencilIcon data-icon="inline-start" aria-hidden="true" />
                {t.common.edit}
              </Button>
            ) : null}
          </>
        }
      />

      {stats.isError ? (
        <RegionError error={stats.error} onRetry={() => stats.refetch()} />
      ) : null}

      {stats.isError ? null : <DetailMetrics stats={data} hourly={range === "24h"} />}

      <Section
        title={t.detail.upstreams}
        flush
        className="w-full min-w-0"
      >
        <DetailTable
          columns={upstreamColumns}
          rows={rows}
          getRowId={(r) => r.id}
          isLoading={stats.isPending}
        />
      </Section>

      {m && canWrite ? <AutoscaleSection model={m} /> : null}
      {m && canWrite ? <BenchmarkSection model={m} /> : null}

      <div className="grid items-stretch gap-6 @4xl:grid-cols-2">
        <Section title={t.detail.config}>
          {m ? <ModelConfig m={m} /> : <Skeleton className="h-24 w-full" />}
        </Section>
        <Section title={t.detail.topKeys} flush>
          <DetailTable
            columns={topKeyColumns}
            rows={data?.top_keys}
            getRowId={(k) => k.key_id}
            isLoading={stats.isPending}
          />
        </Section>
      </div>

      {m ? <RecentRequests filter={{ model: m.name, model_id: m.id }} range={range} show="key" /> : null}

      {m ? (
        <ModelFormSheet
          open={editOpen}
          onOpenChange={setEditOpen}
          editing={m}
          models={models.data?.items ?? []}
        />
      ) : null}
    </div>
  )
}
