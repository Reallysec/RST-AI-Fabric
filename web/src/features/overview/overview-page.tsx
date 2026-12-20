// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { ActivityIcon, RefreshCwIcon } from "lucide-react"
import { useMemo, useState } from "react"

import { PageHeader } from "@/components/page-header"
import { UpdateNotice } from "@/components/update-notice"
import { RegionError } from "@/components/region-error"
import { Button } from "@/components/ui/button"
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { DateRangePicker, presetRange, type DateRange } from "@/features/usage/date-range-picker"
import { useCanWrite } from "@/hooks/use-can-write"
import { api, queryKeys, type Overview, type OverviewPeriod, type StatsRange } from "@/lib/api"
import { displayKeyName, formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

import { GpuSummary } from "./gpu-summary"
import { MetricTrend, trafficMetrics, type TrendMetric } from "./metric-trend"
import { RankingPanel } from "./ranking-panel"
import { ValueBanner } from "./value-banner"

function overviewMetrics(data: Overview): TrendMetric[] {
  return [
    ...trafficMetrics(data, data.previous, (point) => point.t),
    {
      key: "keys",
      label: t.overview.activeKeys,
      headline: formatNumber,
      value: data.totals.active_keys,
      previous: data.previous?.totals.active_keys,
      points: data.series.map((point) => ({ t: point.t, value: point.active_keys })),
      previousPoints: data.previous?.series.map((point) => ({ t: point.t, value: point.active_keys })),
    },
  ]
}

type RangeChoice = StatsRange | "custom"

const RANGE_OPTIONS: { value: RangeChoice; label: string }[] = [
  { value: "24h", label: t.overview.range["24h"] },
  { value: "7d", label: t.overview.range["7d"] },
  { value: "30d", label: t.overview.range["30d"] },
  { value: "custom", label: t.overview.range.custom },
]

export function OverviewPage() {
  const { canWriteKeys, isAdmin } = useCanWrite()
  const [range, setRange] = useState<RangeChoice>("24h")
  const [custom, setCustom] = useState<DateRange>(() => presetRange("month"))
  const period: OverviewPeriod = range === "custom" ? custom : { range }
  // A single custom day is charted by hour, like the last 24 hours.
  const hourly = range === "24h" || (range === "custom" && custom.from === custom.to)
  const overview = useQuery({
    queryKey: queryKeys.overview(period),
    queryFn: () => api.stats.overview(period),
    refetchInterval: 60_000,
  })
  // README order: add a model, then a key, then call.
  const models = useQuery({
    queryKey: queryKeys.models,
    queryFn: api.models.list,
    enabled: isAdmin,
  })
  const keys = useQuery({
    queryKey: queryKeys.keys,
    queryFn: () => api.keys.list(),
    enabled: canWriteKeys,
  })

  const data = overview.data
  const metrics = useMemo(() => data && overviewMetrics(data), [data])
  // A quiet range after a busy one still shows its figures: the drop is news.
  const isEmpty = data !== undefined && data.totals.requests === 0 && !data.previous?.totals.requests
  const nextStep = ((): "models" | "keys" | "docs" | null => {
    const modelCount = isAdmin ? models.data?.items.length : undefined
    const keyCount = canWriteKeys ? keys.data?.items.length : undefined
    if (modelCount === undefined && isAdmin) return null
    if (modelCount === 0) return "models"
    if (keyCount === undefined && canWriteKeys) return null
    if (keyCount === 0) return "keys"
    return "docs"
  })()

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader
        title={t.overview.title}
        actions={
          <>
            <Select
              value={range}
              onValueChange={(value) => setRange(value as RangeChoice)}
              items={RANGE_OPTIONS}
            >
              <SelectTrigger size="sm" className="w-fit min-w-[140px]" aria-label={t.usage.range} data-testid="range-select">
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false} align="end">
                {RANGE_OPTIONS.map((option) => (
                  <SelectItem key={option.value} value={option.value}>
                    {option.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            {range === "custom" ? <DateRangePicker value={custom} onChange={setCustom} /> : null}
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => overview.refetch()}
              disabled={overview.isFetching}
            >
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
              {t.common.refresh}
            </Button>
          </>
        }
      />

      {data?.data_since ? (
        <p className="text-muted-foreground -mt-4 text-sm">{t.overview.dataSince(data.data_since)}</p>
      ) : null}

      <UpdateNotice />

      {overview.isError ? (
        <RegionError error={overview.error} onRetry={() => overview.refetch()} />
      ) : null}

      {isEmpty || overview.isError ? null : <MetricTrend metrics={metrics} hourly={hourly} />}

      <ValueBanner />

      <GpuSummary />

      {isEmpty ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ActivityIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.overview.emptyTitle}</EmptyTitle>
            <EmptyDescription>
              {nextStep === "models"
                  ? t.overview.emptyModel
                  : nextStep === "keys"
                    ? t.overview.emptyDescription
                    : t.overview.emptyReadOnly}
            </EmptyDescription>
          </EmptyHeader>
          {nextStep ? (
            <EmptyContent>
              <Button
                size="sm"
                nativeButton={false}
                render={
                  <Link
                    to={
                      nextStep === "models"
                          ? "/models"
                          : nextStep === "keys"
                            ? "/keys"
                            : "/integration"
                    }
                    data-testid="overview-empty-action"
                  />
                }
              >
                {nextStep === "models"
                    ? t.models.create
                    : nextStep === "keys"
                      ? t.overview.emptyAction
                      : t.logs.emptyAction}
              </Button>
            </EmptyContent>
          ) : null}
        </Empty>
      ) : (
        <div className="grid items-stretch gap-6 @4xl:grid-cols-2">
          <RankingPanel
            title={t.overview.topModels}
            isLoading={overview.isPending}
            rows={data?.top_models.map((m) => ({
              id: m.model,
              label: m.model,
              requests: m.requests,
              tokens: m.tokens,
            }))}
          />
          <RankingPanel
            title={t.overview.topKeys}
            isLoading={overview.isPending}
            rows={data?.top_keys.map((k) => ({
              id: k.key_id,
              label: displayKeyName(k.key_id, k.key_name),
              requests: k.requests,
              tokens: k.tokens,
            }))}
          />
        </div>
      )}
    </div>
  )
}
