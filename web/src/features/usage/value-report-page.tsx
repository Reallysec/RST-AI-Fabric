// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQuery } from "@tanstack/react-query"
import { useSearch } from "@tanstack/react-router"
import { PrinterIcon } from "lucide-react"
import { useState } from "react"

import { RegionError } from "@/components/region-error"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { useCanWrite } from "@/hooks/use-can-write"
import { api, queryKeys } from "@/lib/api"
import { useBranding } from "@/lib/branding"
import { formatCompact, formatDateTime, formatNumber, toDateParam } from "@/lib/format"
import { projectName, t } from "@/lib/strings"

import { Section } from "../detail/detail-parts"
import { ValueChart, ValueNotes, ValueStats, ValueTable } from "./usage-value"

const DATE_RE = /^\d{4}-\d{2}-\d{2}$/
const v = t.value

function monthStart() {
  const d = new Date()
  return toDateParam(new Date(d.getFullYear(), d.getMonth(), 1))
}

/** Printable summary of the value of local models for management. */
export function ValueReportPage() {
  const search = useSearch({ strict: false }) as { from?: string; to?: string; project_id?: string }
  const [now] = useState(() => new Date())
  const from = DATE_RE.test(search.from ?? "") ? (search.from as string) : monthStart()
  const to = DATE_RE.test(search.to ?? "") ? (search.to as string) : toDateParam(now)
  const projectId = search.project_id || undefined
  const { product_name: product } = useBranding()
  const { canWrite } = useCanWrite()

  const params = { from, to, project_id: projectId }
  const q = useQuery({
    queryKey: queryKeys.usageValue(params),
    queryFn: () => api.usage.value(params),
  })
  const projects = useQuery({
    queryKey: queryKeys.projects,
    queryFn: api.projects.list,
    enabled: projectId !== undefined,
  })
  const projectLabel = projectId
    ? (projectName(projectId, projects.data?.items.find((p) => p.id === projectId)?.name ?? "") || projectId)
    : null
  const d = q.data
  const requests = d?.items.reduce((s, i) => s + i.requests, 0) ?? 0
  const tokens = d?.items.reduce((s, i) => s + i.prompt_tokens + i.completion_tokens, 0) ?? 0
  const models = d?.items.filter((i) => i.prompt_tokens + i.completion_tokens > 0).length ?? 0

  return (
    <div className="flex w-full flex-col gap-6">
      <div className="flex flex-wrap items-center justify-end gap-3 print:hidden">
        <Button type="button" size="sm" onClick={() => window.print()} disabled={!d}>
          <PrinterIcon data-icon="inline-start" aria-hidden="true" />
          {v.print}
        </Button>
      </div>

      <header className="flex flex-col gap-1">
        <h1 className="text-xl font-semibold tracking-tight">{v.reportTitle(product)}</h1>
        <p className="text-muted-foreground text-sm">{v.reportPeriod(from, to)}</p>
        {projectLabel ? (
          <p className="text-muted-foreground text-sm">{v.reportProject(projectLabel)}</p>
        ) : null}
        <p className="text-muted-foreground text-xs">{v.reportGenerated(formatDateTime(now.toISOString()))}</p>
      </header>

      {q.isError ? (
        <RegionError error={q.error} onRetry={() => q.refetch()} />
      ) : !d ? (
        <div className="flex flex-col gap-4">
          <Skeleton className="h-28 w-full" />
          <Skeleton className="h-64 w-full" />
        </div>
      ) : (
        <>
          <Section title={v.title} className="w-full min-w-0 break-inside-avoid">
            {d.priced_tokens === 0 ? (
              <p className="text-muted-foreground text-sm">{d.unpriced_tokens > 0 ? v.emptyTitle : t.usage.emptyTitle}</p>
            ) : (
              <div className="flex flex-col gap-6">
                <ValueStats data={d} />
                <ValueChart data={d} height={240} />
              </div>
            )}
          </Section>

          <Section title={v.reportUsage} className="w-full min-w-0 break-inside-avoid">
            <dl className="grid grid-cols-1 gap-4 sm:grid-cols-3">
              {[
                { label: v.requests, value: formatNumber(requests) },
                { label: v.tokens, value: formatCompact(tokens) },
                { label: v.activeModels, value: formatNumber(models) },
              ].map((it) => (
                <div key={it.label} className="flex flex-col gap-1">
                  <dt className="text-muted-foreground text-xs">{it.label}</dt>
                  <dd className="text-xl font-semibold tabular-nums">{it.value}</dd>
                </div>
              ))}
            </dl>
          </Section>

          <Section title={v.reportByModel} flush className="w-full min-w-0 break-inside-avoid">
            <ValueTable data={d} />
          </Section>

          <Section title={v.reportMethod} className="w-full min-w-0 break-inside-avoid">
            <ValueNotes data={d} canEditModels={canWrite} />
          </Section>
        </>
      )}
    </div>
  )
}
