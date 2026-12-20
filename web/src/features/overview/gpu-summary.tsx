// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { CpuIcon } from "lucide-react"

import { Meter } from "@/components/meter"
import {
  Frame,
  FrameHeader,
  FramePanel,
  FrameTitle,
} from "@/components/reui/frame"
import { Badge } from "@/components/reui/badge"
import { api, queryKeys } from "@/lib/api"
import { formatMiB, formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

/** Compact GPU fleet summary for admins; renders nothing without nodes. */
export function GpuSummary() {
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const isAdmin = me.data?.user.role === "admin"
  const nodes = useQuery({
    queryKey: queryKeys.nodes,
    queryFn: api.nodes.list,
    enabled: isAdmin,
    refetchInterval: 15_000,
  })
  const items = nodes.data?.items ?? []
  if (!isAdmin || items.length === 0) return null

  const online = items.filter((n) => n.online)
  // Only online nodes report current GPU numbers.
  const gpus = online.flatMap((n) => n.info?.gpus ?? [])
  const avgUtil = gpus.length ? gpus.reduce((s, g) => s + g.utilization, 0) / gpus.length : 0
  const memUsed = gpus.reduce((s, g) => s + g.memory_used_mib, 0)
  const memTotal = gpus.reduce((s, g) => s + g.memory_total_mib, 0)

  return (
    <Frame dense className="w-full">
      <FrameHeader className="flex-row items-center justify-between gap-3">
        <FrameTitle className="text-muted-foreground text-sm font-medium">
          {t.nodes.summaryTitle}
        </FrameTitle>
        <div className="flex items-center gap-2">
          <Badge variant={online.length === items.length ? "success-light" : "warning-light"}>
            {t.nodes.summaryNodes(formatNumber(online.length), formatNumber(items.length))}
          </Badge>
          <Link to="/nodes" aria-label={t.nav.nodes} className="[&_svg]:text-muted-foreground">
            <CpuIcon className="size-4" aria-hidden="true" />
          </Link>
        </div>
      </FrameHeader>
      <FramePanel className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <div className="flex flex-col gap-1.5">
          <div className="flex items-center justify-between text-xs">
            <span className="text-muted-foreground">{t.nodes.summaryUtil}</span>
            <span className="tabular-nums">{Math.round(avgUtil)}%</span>
          </div>
          <Meter neutral value={avgUtil / 100} label={t.nodes.summaryUtil} />
        </div>
        <div className="flex flex-col gap-1.5">
          <div className="flex items-center justify-between text-xs">
            <span className="text-muted-foreground">{t.nodes.summaryMem}</span>
            <span className="tabular-nums">
              {formatMiB(memUsed)} / {formatMiB(memTotal)}
            </span>
          </div>
          <Meter neutral value={memTotal ? memUsed / memTotal : 0} label={t.nodes.summaryMem} />
        </div>
      </FramePanel>
    </Frame>
  )
}
