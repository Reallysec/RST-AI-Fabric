// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import type { ColumnDef } from "@tanstack/react-table"
import { ActivityIcon, BoxesIcon, CpuIcon, ServerIcon } from "lucide-react"

import { Badge } from "@/components/reui/badge"
import type { DataGridFeatures } from "@/components/reui/data-grid/data-grid"
import type { ClusterGpuPool, FabricNode, NodeDetail } from "@/lib/api"
import { formatMiB, formatMs, formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

import { DetailTable, Fact, header, numberCell, Section } from "../detail/detail-parts"
import type { Metric } from "../overview/metric-cards"
import { AgentVersion } from "./agent-version"

const c = t.nodes.cluster

/** One line per kind of GPU, for the node card. */
export function ClusterGpus({ pools }: { pools: ClusterGpuPool[] }) {
  if (pools.length === 0) return <p className="text-muted-foreground text-sm">{c.noGpus}</p>
  return (
    <ul className="flex flex-col gap-2">
      {pools.map((p) => (
        <li key={p.type} className="flex items-center justify-between gap-3 text-sm">
          <span className="min-w-0 truncate font-medium">{p.type || c.unknownGpu}</span>
          <span className="text-muted-foreground shrink-0 tabular-nums">
            {[p.memory_mib ? formatMiB(p.memory_mib) : "", c.machines(p.nodes), c.gpus(p.count)].filter(Boolean).join(" · ")}
          </span>
        </li>
      ))}
    </ul>
  )
}

export function clusterMetrics(n: FabricNode, detail: NodeDetail): Metric[] {
  const pools = n.online ? (n.info.cluster?.gpus ?? []) : []
  const sum = (key: "count" | "nodes") => pools.reduce((s, p) => s + p[key], 0)
  const running = detail.deployments.filter((d) => d.status === "running")
  return [
    {
      title: c.gpuTotal,
      value: pools.length ? formatNumber(sum("count")) : "-",
      description: c.gpuUsed(formatNumber(running.reduce((s, d) => s + (d.gpu_count ?? 0), 0))),
      icon: <CpuIcon aria-hidden="true" />,
    },
    { title: c.gpuMachines, value: pools.length ? formatNumber(sum("nodes")) : "-", icon: <ServerIcon aria-hidden="true" /> },
    {
      title: t.nodeDetail.deployments.title,
      value: `${formatNumber(running.length)} / ${formatNumber(detail.deployments.length)}`,
      description: t.deployments.status.running,
      icon: <BoxesIcon aria-hidden="true" />,
    },
    {
      title: t.nodeDetail.cards.traffic,
      value: formatNumber(detail.traffic.requests),
      description: t.nodeDetail.cards.trafficHint(
        formatNumber(detail.traffic.errors),
        detail.traffic.requests ? formatMs(detail.traffic.avg_latency_ms) : "-"
      ),
      icon: <ActivityIcon aria-hidden="true" />,
    },
  ]
}

const columns: ColumnDef<DataGridFeatures, ClusterGpuPool>[] = [
  { id: "type", header: header(c.gpuType), cell: ({ row }) => <span className="truncate text-sm font-medium">{row.original.type || c.unknownGpu}</span>, minSize: 160, size: 240 },
  { id: "memory", header: header(t.nodes.gpuMem), cell: ({ row }) => <span className="text-sm tabular-nums">{row.original.memory_mib ? formatMiB(row.original.memory_mib) : "-"}</span>, size: 90 },
  { id: "nodes", header: header(c.gpuMachines), cell: ({ row }) => numberCell(row.original.nodes), size: 90 },
  { id: "count", header: header(c.gpuTotal), cell: ({ row }) => numberCell(row.original.count), size: 90 },
]

/** The detail page of a cluster, in place of the GPU and host sections of a single machine. */
export function ClusterSections({ n }: { n: FabricNode }) {
  const cluster = n.info.cluster!
  const images = n.info.allowed_images ?? []
  return (
    <div className="grid items-stretch gap-6 @4xl:grid-cols-2">
      <Section title={t.nodeDetail.gpuTable.title} flush className="min-w-0">
        <DetailTable columns={columns} rows={n.online ? cluster.gpus : []} getRowId={(p) => p.type} isLoading={false} emptyMessage={c.noGpus} />
      </Section>
      <Section title={t.nodeDetail.runtime.title}>
        <dl className="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <Fact label="Kubernetes">{cluster.version || "-"}</Fact>
          <Fact label={c.namespace}>
            <span className="font-mono">{cluster.namespace}</span>
          </Fact>
          <Fact label={t.nodeDetail.runtime.agent}>
            <AgentVersion version={n.info.agent_version} hint={c.upgradeHint} />
          </Fact>
          <Fact label={c.access}>
            {cluster.node_port ? <span className="font-mono">{`NodePort · ${n.address}`}</span> : "ClusterIP"}
          </Fact>
          <Fact label={c.cache}>
            {cluster.cache === "none" ? (
              <Badge variant="warning-light" title={c.cacheNoneHint}>
                {c.cacheKind.none}
              </Badge>
            ) : (
              c.cacheKind[cluster.cache]
            )}
          </Fact>
          <Fact label={t.nodeDetail.runtime.images}>
            <span className="flex flex-wrap gap-1">
              {images.map((img) => (
                <Badge key={img} variant="outline" className="font-mono">
                  {img}
                </Badge>
              ))}
            </span>
          </Fact>
        </dl>
      </Section>
    </div>
  )
}
