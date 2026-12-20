// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Value of local usage: what it would have cost at reference (public cloud)
// prices, the local operating cost, and the net savings. Shared by the usage
// page panel and the printable value report.
import { Link } from "@tanstack/react-router"
import type { ColumnDef } from "@tanstack/react-table"
import { FileTextIcon, PiggyBankIcon } from "lucide-react"
import { useMemo } from "react"
import { Area, AreaChart, CartesianGrid, XAxis, YAxis } from "recharts"

import { Badge } from "@/components/reui/badge"
import type { DataGridFeatures } from "@/components/reui/data-grid/data-grid"
import { Button } from "@/components/ui/button"
import { ChartContainer, ChartTooltip, type ChartConfig } from "@/components/ui/chart"
import { Skeleton } from "@/components/ui/skeleton"
import type { UsageValue } from "@/lib/api"
import { formatCompact, formatCost, fromDateParam } from "@/lib/format"
import { t } from "@/lib/strings"

import { DetailTable, header, Section } from "../detail/detail-parts"

const v = t.value

const chartConfig = {
  cloud: { label: v.chart.cloud, color: "var(--color-blue-600)" },
  local: { label: v.chart.local, color: "var(--color-emerald-500)" },
} satisfies ChartConfig

function dayTick(day: string) {
  const d = fromDateParam(day)
  return `${d.getMonth() + 1}/${d.getDate()}`
}

/** Big headline numbers: cloud-equivalent, local cost, net savings, ratio. */
export function ValueStats({ data }: { data: UsageValue }) {
  const op = data.operating
  const showLocal = op !== null && op.configured
  const ratio = showLocal && op.total > 0 ? data.equivalent_cost / op.total : null
  const items: { label: string; value: string; hint?: string; tone?: string }[] = [
    { label: v.equivalent, value: formatCost(data.equivalent_cost), hint: v.equivalentHint },
  ]
  if (showLocal) {
    items.push(
      {
        label: v.localCost,
        value: formatCost(op.total),
        hint: v.localCostHint(formatCost(op.monthly_fixed_cost)),
      },
      {
        label: v.netSavings,
        value: formatCost(data.net_savings ?? 0),
        tone: (data.net_savings ?? 0) >= 0 ? "text-success" : "text-destructive",
        hint: (data.net_savings ?? 0) >= 0 ? v.netSavingsHint : v.netLossHint,
      },
      {
        label: v.ratio,
        value: ratio !== null ? `${ratio.toFixed(1)}×` : "-",
        hint: v.ratioHint,
      }
    )
  }
  return (
    <dl className="grid grid-cols-1 gap-4 sm:grid-cols-2 @4xl:grid-cols-4">
      {items.map((it) => (
        <div key={it.label} className="flex min-w-0 flex-col gap-1">
          <dt className="text-muted-foreground text-xs">{it.label}</dt>
          <dd className={`text-2xl font-semibold tabular-nums ${it.tone ?? ""}`}>{it.value}</dd>
          {it.hint ? <dd className="text-muted-foreground text-xs">{it.hint}</dd> : null}
        </div>
      ))}
    </dl>
  )
}

/** Cumulative cloud-equivalent vs local cost over the period. */
export function ValueChart({ data, height = 220 }: { data: UsageValue; height?: number }) {
  const withLocal = data.operating?.configured ?? false
  const rows = useMemo(
    () =>
      data.series.reduce<{ day: string; cloud: number; local: number | null }[]>((acc, p) => {
        const prev = acc[acc.length - 1]
        acc.push({
          day: p.day,
          cloud: (prev?.cloud ?? 0) + p.equivalent_cost,
          local: withLocal ? (prev?.local ?? 0) + (p.operating_cost ?? 0) : null,
        })
        return acc
      }, []),
    [data, withLocal]
  )
  return (
    <div className="flex flex-col gap-3">
      <ChartContainer config={chartConfig} className="-ms-4 w-full" style={{ height }}>
        <AreaChart data={rows} margin={{ top: 5, right: 5, left: 5, bottom: 5 }}>
          <defs>
            <linearGradient id="value-cloud" x1="0" y1="0" x2="0" y2="1">
              <stop offset="5%" stopColor={chartConfig.cloud.color} stopOpacity={0.25} />
              <stop offset="95%" stopColor={chartConfig.cloud.color} stopOpacity={0} />
            </linearGradient>
          </defs>
          <CartesianGrid strokeDasharray="4 8" vertical={false} stroke="var(--border)" />
          <XAxis dataKey="day" axisLine={false} tickLine={false} tick={{ fontSize: 12 }} tickMargin={8} minTickGap={24} tickFormatter={dayTick} />
          <YAxis axisLine={false} tickLine={false} tick={{ fontSize: 12 }} width={64} tickFormatter={(n: number) => `¥${formatCompact(n)}`} />
          <ChartTooltip
            content={({ active, payload, label }) => {
              const items = (payload ?? []).filter((p) => p.value != null)
              if (!active || !items.length) return null
              return (
                <div className="bg-popover text-popover-foreground flex min-w-[170px] flex-col gap-1.5 border p-3 shadow-lg">
                  <div className="text-muted-foreground text-xs">{label}</div>
                  {items.map((p) => (
                    <div key={String(p.dataKey)} className="flex items-center justify-between gap-4">
                      <span className="text-muted-foreground text-xs">
                        {chartConfig[p.dataKey as keyof typeof chartConfig].label}
                      </span>
                      <span className="text-sm font-semibold tabular-nums">{formatCost(Number(p.value))}</span>
                    </div>
                  ))}
                </div>
              )
            }}
          />
          <Area dataKey="cloud" type="monotone" stroke={chartConfig.cloud.color} strokeWidth={2} fill="url(#value-cloud)" isAnimationActive={false} />
          {withLocal ? (
            <Area dataKey="local" type="monotone" stroke={chartConfig.local.color} strokeWidth={2} fill="transparent" isAnimationActive={false} />
          ) : null}
        </AreaChart>
      </ChartContainer>
      <div className="flex flex-wrap items-center justify-center gap-6">
        {(withLocal ? (["cloud", "local"] as const) : (["cloud"] as const)).map((k) => (
          <span key={k} className="text-muted-foreground flex items-center gap-2 text-xs font-medium">
            <span className="size-2 rounded-full" style={{ backgroundColor: chartConfig[k].color }} />
            {chartConfig[k].label}
          </span>
        ))}
      </div>
    </div>
  )
}

type Item = UsageValue["items"][number]

function price(n: number) {
  return n.toFixed(n % 1 === 0 ? 0 : 2)
}

const columns: ColumnDef<DataGridFeatures, Item>[] = [
  {
    id: "model",
    header: header(v.columns.model),
    cell: ({ row }) =>
      row.original.model_id ? (
        <Link to="/models/$modelId" params={{ modelId: row.original.model_id }} className="block truncate font-mono text-sm font-medium hover:underline">
          {row.original.model}
        </Link>
      ) : (
        <span className="block truncate font-mono text-sm">{row.original.model || "-"}</span>
      ),
    minSize: 140,
    size: 200,
  },
  {
    id: "ref",
    header: header(v.columns.reference),
    cell: ({ row }) =>
      row.original.priced ? (
        <span className="block truncate text-sm">{row.original.ref_label || "-"}</span>
      ) : (
        <Badge variant="secondary">{v.unpriced}</Badge>
      ),
    size: 170,
  },
  {
    id: "tokens",
    header: header(v.columns.tokens),
    cell: ({ row }) => (
      <span className="text-xs tabular-nums">
        {formatCompact(row.original.prompt_tokens)} → {formatCompact(row.original.completion_tokens)}
      </span>
    ),
    size: 140,
  },
  {
    id: "price",
    header: header(v.columns.price),
    cell: ({ row }) =>
      row.original.priced ? (
        <span className="text-xs tabular-nums">
          {price(row.original.ref_input_price)} / {price(row.original.ref_output_price)}
        </span>
      ) : (
        <span className="text-muted-foreground text-xs">-</span>
      ),
    size: 130,
  },
  {
    id: "cost",
    header: header(v.columns.equivalent),
    cell: ({ row }) => <span className="text-sm font-medium tabular-nums">{row.original.priced ? formatCost(row.original.equivalent_cost) : "-"}</span>,
    size: 130,
  },
]

export function ValueTable({ data }: { data: UsageValue }) {
  const rows = data.items.filter((i) => i.prompt_tokens + i.completion_tokens > 0)
  return <DetailTable columns={columns} rows={rows} getRowId={(i) => i.model_id || `log:${i.model}`} />
}

/**
 * Footnotes shown under the numbers: what's excluded, and the estimation method.
 * The method is reference text, collapsed on the usage page; the printed report keeps it open.
 */
export function ValueNotes({
  data,
  canEditModels,
  collapseMethod = false,
}: {
  data: UsageValue
  canEditModels: boolean
  collapseMethod?: boolean
}) {
  const notes: React.ReactNode[] = collapseMethod ? [] : [t.common.withDetail(v.methodTitle, v.method)]
  if (data.unpriced_tokens > 0) {
    notes.push(
      <>
        {v.unpricedNote(formatCompact(data.unpriced_tokens))}
        {canEditModels ? (
          <>
            {" "}
            <Link to="/models" className="text-foreground underline underline-offset-2 print:hidden">
              {v.setPrices}
            </Link>
          </>
        ) : null}
      </>
    )
  }
  if (data.operating === null) notes.push(v.noLocalCost)
  else if (!data.operating.configured)
    notes.push(
      <>
        {v.localNotConfigured}{" "}
        <Link to="/settings" className="text-foreground underline underline-offset-2 print:hidden">
          {v.configure}
        </Link>
      </>
    )
  return (
    <div className="text-muted-foreground flex flex-col gap-2 text-xs">
      {notes.length > 0 ? (
        <ul className="flex list-disc flex-col gap-1 ps-4">
          {notes.map((n, i) => (
            <li key={i}>{n}</li>
          ))}
        </ul>
      ) : null}
      {collapseMethod ? (
        <details className="group" data-testid="value-method">
          <summary className="hover:text-foreground w-fit cursor-pointer rounded-sm transition-colors focus-visible:ring-ring/50 focus-visible:outline-none focus-visible:ring-[3px]">
            {v.methodTitle}
          </summary>
          <p className="mt-1 ps-4">{v.method}</p>
        </details>
      ) : null}
    </div>
  )
}

/** Usage page panel. */
export function ValuePanel({
  data,
  isLoading,
  canEditModels,
  reportSearch,
}: {
  data: UsageValue | undefined
  isLoading: boolean
  canEditModels: boolean
  reportSearch: { from: string; to: string; project_id?: string }
}) {
  if (isLoading) return <Skeleton className="h-64 w-full" />
  if (!data) return null
  if (data.priced_tokens === 0) {
    // Nobody but a model editor can act on this, and it is only an offer.
    if (!canEditModels) return null
    return (
      <p className="text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
        <PiggyBankIcon className="size-4" aria-hidden="true" />
        {v.emptyTitle}
        <Link to="/models" className="text-foreground underline underline-offset-2">
          {v.setPrices}
        </Link>
      </p>
    )
  }
  return (
    <Section
      title={v.title}
      className="w-full min-w-0"
      actions={
        <Button variant="outline" size="sm" nativeButton={false} render={<Link to="/usage/report" search={reportSearch} />}>
          <FileTextIcon data-icon="inline-start" aria-hidden="true" />
          {v.report}
        </Button>
      }
    >
      <div className="flex flex-col gap-6">
        <ValueStats data={data} />
        <ValueChart data={data} />
        <ValueTable data={data} />
        <ValueNotes data={data} canEditModels={canEditModels} collapseMethod />
      </div>
    </Section>
  )
}
