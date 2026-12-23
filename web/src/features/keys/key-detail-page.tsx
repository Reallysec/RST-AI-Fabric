// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQuery } from "@tanstack/react-query"
import { useParams } from "@tanstack/react-router"
import type { ColumnDef } from "@tanstack/react-table"
import { PencilIcon } from "lucide-react"
import { useMemo, useState } from "react"

import { PageHeader } from "@/components/page-header"
import { RegionError } from "@/components/region-error"
import { Badge } from "@/components/reui/badge"
import type { DataGridFeatures } from "@/components/reui/data-grid/data-grid"
import { Button } from "@/components/ui/button"
import { Separator } from "@/components/ui/separator"
import { Skeleton } from "@/components/ui/skeleton"
import { UsageBudget } from "@/components/usage-budget"
import { useCanWrite } from "@/hooks/use-can-write"
import { ApiError, api, queryKeys, type Key, type KeyStats, type StatsRange } from "@/lib/api"
import { formatCompact, formatDate, formatDateTime, formatNumber } from "@/lib/format"
import { projectName, t } from "@/lib/strings"

import {
  compactCell,
  costCell,
  DetailMetrics,
  DetailTable,
  Fact,
  header,
  numberCell,
  RangeActions,
  RecentRequests,
  Section,
} from "../detail/detail-parts"
import { isExpired, KeyStatusBadge } from "./key-columns"
import { KeyFormSheet } from "./key-form-sheet"

type TopModel = KeyStats["top_models"][number]

const topModelColumns: ColumnDef<DataGridFeatures, TopModel>[] = [
  {
    id: "model",
    header: header(t.detail.columns.model),
    cell: ({ row }) => (
      <span className="block truncate font-mono text-sm">{row.original.model}</span>
    ),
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

function limitValue(n: number, format: (n: number) => string = formatNumber) {
  return n > 0 ? format(n) : t.common.unlimited
}

function KeyConfig({ k }: { k: Key }) {
  return (
    <div className="flex flex-col gap-4">
      <dl className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Fact label={t.keys.form.project}>{projectName(k.project_id, k.project_name) || k.project_id}</Fact>
        <Fact label={t.keys.form.group}>
          {k.group || <span className="text-muted-foreground">{t.keys.ungrouped}</span>}
        </Fact>
        <Fact label={t.keys.form.priority}>{t.keys.priority[k.priority]}</Fact>
        <Fact label={t.keys.form.models}>
          {k.models.length === 0 ? (
            <span className="text-muted-foreground">{t.keys.allModels}</span>
          ) : (
            <span className="flex flex-wrap gap-1">
              {k.models.map((m) => (
                <Badge key={m} variant="outline" className="font-mono">
                  {m}
                </Badge>
              ))}
            </span>
          )}
        </Fact>
        <Fact label={t.keys.form.ipAllowlist}>
          {k.ip_allowlist.length === 0 ? (
            <span className="text-muted-foreground">{t.detail.ipAny}</span>
          ) : (
            <span className="font-mono text-xs">{k.ip_allowlist.join(", ")}</span>
          )}
        </Fact>
        <Fact label={t.keys.columns.expiresAt}>
          {k.expires_at ? formatDate(k.expires_at) : t.common.never}
        </Fact>
        <Fact label={t.keys.columns.lastUsed}>
          <span className="tabular-nums">{formatDateTime(k.last_used_at)}</span>
        </Fact>
        {k.note ? (
          <Fact label={t.keys.form.note} className="sm:col-span-2">
            <span className="whitespace-pre-wrap break-words">{k.note}</span>
          </Fact>
        ) : null}
      </dl>
      <Separator />
      <dl className="grid grid-cols-2 gap-4 sm:grid-cols-4">
        <Fact label={t.keys.form.rpm}>{limitValue(k.rpm_limit)}</Fact>
        <Fact label={t.keys.form.tpm}>{limitValue(k.tpm_limit, formatCompact)}</Fact>
        <Fact label={t.keys.form.concurrency}>{limitValue(k.max_concurrency)}</Fact>
        <Fact label={t.keys.form.maxTokensCap}>{limitValue(k.max_tokens_cap)}</Fact>
      </dl>
      <Separator />
      <dl className="grid grid-cols-1 gap-4 sm:grid-cols-3">
        <Fact label={t.keys.form.dailyLimit}>
          <UsageBudget used={k.tokens_today} budget={k.daily_token_limit} label={t.keys.form.dailyLimit} />
        </Fact>
        <Fact label={t.keys.form.monthlyLimit}>
          <UsageBudget used={k.tokens_month} budget={k.monthly_token_limit} label={t.keys.form.monthlyLimit} />
        </Fact>
        <Fact label={t.keys.form.quota}>
          <UsageBudget used={k.tokens_used} budget={k.token_quota} label={t.keys.form.quota} />
        </Fact>
      </dl>
    </div>
  )
}

export function KeyDetailPage() {
  const { keyId } = useParams({ strict: false }) as { keyId: string }
  const [range, setRange] = useState<StatsRange>("24h")
  const [editOpen, setEditOpen] = useState(false)
  const { canManageKey, isMember } = useCanWrite()

  const stats = useQuery({
    queryKey: queryKeys.keyStats(keyId, range),
    queryFn: () => api.keys.stats(keyId, range),
    refetchInterval: 60_000,
    retry: (count, error) => !(error instanceof ApiError && error.status === 404) && count < 2,
  })
  // For the edit sheet (cached from the keys page in the usual flow).
  const models = useQuery({ queryKey: queryKeys.models, queryFn: api.models.list })
  const projects = useQuery({ queryKey: queryKeys.projects, queryFn: api.projects.list })
  const modelOptions = useMemo(
    () => (models.data?.items ?? []).filter((m) => m.enabled).map((m) => m.name),
    [models.data]
  )

  const data = stats.data
  const k = data?.key
  const notFound = stats.error instanceof ApiError && stats.error.status === 404


  if (notFound) {
    return (
      <div className="flex w-full flex-col gap-6">
        <RegionError error={new Error(t.detail.keyNotFound)} />
      </div>
    )
  }

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader
        title={k?.name ?? ""}
        badge={
          k ? (
            isExpired(k) ? (
              <Badge variant="warning-light">{t.keys.expired}</Badge>
            ) : (
              <KeyStatusBadge status={k.status} />
            )
          ) : (
            <Skeleton className="h-5 w-32" />
          )
        }
        description={k ? <span className="font-mono">{k.prefix}…</span> : undefined}
        actions={
          <>
            <RangeActions
              range={range}
              onRangeChange={setRange}
              onRefresh={() => stats.refetch()}
              refreshing={stats.isFetching}
            />
            {k && canManageKey(k) ? (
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

      <div className="grid items-stretch gap-6 @4xl:grid-cols-2">
        <Section title={t.detail.config}>
          {k ? (
            <KeyConfig k={k} />
          ) : (
            <div className="flex flex-col gap-3">
              <Skeleton className="h-16 w-full" />
              <Skeleton className="h-10 w-full" />
              <Skeleton className="h-10 w-full" />
            </div>
          )}
        </Section>
        <Section title={t.detail.topModels} flush>
          <DetailTable
            columns={topModelColumns}
            rows={data?.top_models}
            getRowId={(m) => m.model}
            isLoading={stats.isPending}
          />
        </Section>
      </div>

      <RecentRequests filter={{ key_id: keyId }} range={range} show="model" />

      {k ? (
        <KeyFormSheet
          open={editOpen}
          onOpenChange={setEditOpen}
          editing={k}
          modelOptions={modelOptions}
          projects={projects.data?.items ?? []}
          isMember={isMember}
          onCreated={() => {}}
        />
      ) : null}
    </div>
  )
}
