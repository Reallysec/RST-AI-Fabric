// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { ArrowRightIcon, PiggyBankIcon } from "lucide-react"
import { useState } from "react"

import { Alert, AlertDescription } from "@/components/reui/alert"
import { Button } from "@/components/ui/button"
import { api, queryKeys } from "@/lib/api"
import { formatCost, toDateParam } from "@/lib/format"
import { t } from "@/lib/strings"

/** This month's estimated savings; hidden until reference prices are set. */
export function ValueBanner() {
  const [params] = useState(() => {
    const now = new Date()
    return { from: toDateParam(new Date(now.getFullYear(), now.getMonth(), 1)), to: toDateParam(now) }
  })
  const q = useQuery({
    queryKey: queryKeys.usageValue(params),
    queryFn: () => api.usage.value(params),
    staleTime: 5 * 60_000,
  })
  const d = q.data
  if (!d || d.priced_tokens === 0 || d.equivalent_cost <= 0) return null
  const withLocal = d.operating?.configured && d.net_savings !== null
  return (
    <Alert variant="success" className="flex items-center gap-3">
      <PiggyBankIcon aria-hidden="true" />
      <AlertDescription className="text-foreground flex flex-1 flex-wrap items-center justify-between gap-3 text-sm">
        <span>
          {withLocal
            ? t.value.overviewBanner(formatCost(d.net_savings ?? 0), formatCost(d.equivalent_cost))
            : t.value.overviewBannerCloud(formatCost(d.equivalent_cost))}
        </span>
        <Button variant="outline" size="sm" nativeButton={false} render={<Link to="/usage/report" search={params} />}>
          {t.value.viewReport}
          <ArrowRightIcon data-icon="inline-end" aria-hidden="true" />
        </Button>
      </AlertDescription>
    </Alert>
  )
}
