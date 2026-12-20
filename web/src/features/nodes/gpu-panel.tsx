// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { ChevronDownIcon } from "lucide-react"
import { useState, type ReactNode } from "react"

import { Meter } from "@/components/meter"
import { Badge } from "@/components/reui/badge"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import type { GPU } from "@/lib/api"
import { formatMiB, formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

import { Fact } from "../detail/detail-parts"
import { ServerFigure } from "./server-figure"
import { MAX_CARDS } from "./server-scene"

const d = t.nodeDetail

/** "8 × H20", or each kind with its count when they differ. */
export function gpuNames(gpus: GPU[]) {
  const counts = new Map<string, number>()
  for (const gpu of gpus) {
    const name = gpu.name.replace(/^NVIDIA /, "")
    counts.set(name, (counts.get(name) ?? 0) + 1)
  }
  return [...counts].map(([name, count]) => `${count} × ${name}`).join(" · ")
}

export function formatWatts(w: number) {
  return `${Math.round(w)} W`
}

/** Heat and memory errors need attention; a full or busy card does not. */
function gpuTone(gpu: GPU) {
  if (gpu.temperature_c >= 90 || (gpu.ecc_errors ?? 0) > 0) return "bad" as const
  return gpu.temperature_c >= 80 ? ("watch" as const) : ("normal" as const)
}

function Usage({ label, value, text, total }: { label: string; value: number; text: string; total?: string }) {
  return (
    <span className="flex min-w-0 flex-1 flex-col gap-1">
      <span className="flex items-baseline justify-between gap-2 text-xs">
        <span className="text-muted-foreground whitespace-nowrap">{label}</span>
        <span className="truncate tabular-nums">
          {text}
          {total ? <span className="hidden @sm:inline"> / {total}</span> : null}
        </span>
      </span>
      <Meter neutral value={value} label={label} />
    </span>
  )
}

function Temperature({ celsius }: { celsius: number }) {
  const text = `${Math.round(celsius)}°C`
  if (celsius < 80) return <span className="text-muted-foreground text-xs tabular-nums">{text}</span>
  return (
    <Badge variant={celsius >= 90 ? "destructive-light" : "warning-light"} className="tabular-nums">
      {text}
    </Badge>
  )
}

/**
 * One card on one line. An offline node only has the figures it last sent, so
 * they are left out: shown as bars they would read as live.
 */
export function GpuLine({ gpu, online, showName }: { gpu: GPU; online: boolean; showName?: boolean }) {
  return (
    <span className="flex w-full min-w-0 flex-wrap items-center gap-x-4 gap-y-2">
      <span className={cn("min-w-0 truncate text-sm", showName ? "w-full @md:w-28" : "w-6")} title={gpu.name}>
        <span className="text-muted-foreground font-mono text-xs">#{gpu.index}</span>
        {showName ? <> {gpu.name.replace(/^NVIDIA /, "")}</> : null}
      </span>
      {online ? (
        <>
          <Usage label={t.nodes.gpuUtil} value={gpu.utilization / 100} text={`${Math.round(gpu.utilization)}%`} />
          <Usage
            label={t.nodes.gpuMem}
            value={gpu.memory_total_mib > 0 ? gpu.memory_used_mib / gpu.memory_total_mib : 0}
            text={formatMiB(gpu.memory_used_mib)}
            total={formatMiB(gpu.memory_total_mib)}
          />
          <span className="flex w-11 justify-end">
            <Temperature celsius={gpu.temperature_c} />
          </span>
        </>
      ) : (
        <span className="text-muted-foreground text-xs tabular-nums">{formatMiB(gpu.memory_total_mib)}</span>
      )}
    </span>
  )
}

function GpuFacts({ gpu, online }: { gpu: GPU; online: boolean }) {
  const facts: [string, ReactNode][] = []
  if (online) {
    facts.unshift([
      d.gpuTable.power,
      [formatWatts(gpu.power_w), gpu.power_limit_w ? formatWatts(gpu.power_limit_w) : ""].filter(Boolean).join(" / "),
    ])
    if (gpu.sm_clock_mhz)
      facts.unshift([
        d.gpuTable.clock,
        `${[gpu.sm_clock_mhz, gpu.sm_clock_max_mhz].filter((v) => v != null).map((v) => formatNumber(v)).join(" / ")} MHz`,
      ])
    if (gpu.fan_pct != null) facts.unshift([d.gpuTable.fan, `${Math.round(gpu.fan_pct)}%`])
    if (gpu.pstate || gpu.pcie) facts.unshift([d.gpuTable.state, [gpu.pstate, gpu.pcie].filter(Boolean).join(" · ")])
  }
  if (gpu.ecc_errors != null)
    facts.unshift([
      d.gpuTable.ecc,
      gpu.ecc_errors > 0 ? (
        <Badge variant="destructive-light">{formatNumber(gpu.ecc_errors)}</Badge>
      ) : (
        formatNumber(gpu.ecc_errors)
      ),
    ])
  if (gpu.mig?.length)
    facts.push([
      "MIG",
      <span key="mig" className="font-mono text-xs">{gpu.mig.map((m) => `#${m.id} ${m.profile}`).join(" · ")}</span>,
    ])
  const processes = online ? (gpu.processes ?? []) : []
  return (
    <div className="flex flex-col gap-4 pt-1 pb-4 tabular-nums">
      <dl className="grid grid-cols-2 gap-x-4 gap-y-3">
        {facts.map(([label, value]) => (
          <Fact key={label} label={label}>
            {value}
          </Fact>
        ))}
        <Fact label="UUID" className="col-span-2">
          <span className="font-mono text-xs break-all">{gpu.uuid}</span>
        </Fact>
      </dl>
      {processes.length > 0 ? (
        <ul aria-label={d.processes.title} className="flex flex-col gap-1.5 text-xs">
          {processes.map((process) => (
            <li key={process.pid} className="flex items-baseline gap-3">
              <span className="text-muted-foreground w-14 shrink-0 font-mono">{process.pid}</span>
              <span className="min-w-0 flex-1 truncate font-mono" title={process.name}>
                {process.name}
              </span>
              <span>{formatMiB(process.memory_mib)}</span>
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  )
}

/** The server with its cards, and a line per card that opens its details. */
export function GpuPanel({ gpus, online }: { gpus: GPU[]; online: boolean }) {
  const [picked, setPicked] = useState<number | null>(null)
  if (gpus.length === 0) return <p className="text-muted-foreground py-8 text-center text-sm">{t.nodes.noGpus}</p>
  const sameName = new Set(gpus.map((gpu) => gpu.name)).size === 1
  const pick = (index: number) => setPicked((now) => (now === index ? null : index))
  return (
    <div className="@container">
      <div className="grid items-start gap-x-8 gap-y-4 @3xl:grid-cols-2">
        {gpus.length <= MAX_CARDS ? (
          <ServerFigure
            label={gpuNames(gpus)}
            cards={gpus.map((gpu) => ({
              label: d.card(
                gpu.index,
                online
                  ? `${formatMiB(gpu.memory_used_mib)} / ${formatMiB(gpu.memory_total_mib)}`
                  : formatMiB(gpu.memory_total_mib)
              ),
              memory: online && gpu.memory_total_mib > 0 ? gpu.memory_used_mib / gpu.memory_total_mib : null,
              tone: online ? gpuTone(gpu) : "normal",
              lit: gpu.index === picked,
            }))}
            onPick={(card) => pick(gpus[card].index)}
          />
        ) : null}
        <div className={cn("flex min-w-0 flex-col divide-y", gpus.length > MAX_CARDS && "@3xl:col-span-2")}>
          {gpus.map((gpu) => (
            <Collapsible key={gpu.uuid || gpu.index} open={gpu.index === picked} onOpenChange={() => pick(gpu.index)}>
              <CollapsibleTrigger
                data-testid="gpu-row"
                className="group focus-visible:ring-ring/50 @container flex w-full items-center gap-3 rounded-sm py-2.5 text-start outline-none focus-visible:ring-[3px]"
              >
                <GpuLine gpu={gpu} online={online} showName={!sameName} />
                <ChevronDownIcon
                  aria-hidden="true"
                  className="text-muted-foreground size-4 shrink-0 transition-transform group-data-[panel-open]:rotate-180"
                />
              </CollapsibleTrigger>
              <CollapsibleContent>
                <GpuFacts gpu={gpu} online={online} />
              </CollapsibleContent>
            </Collapsible>
          ))}
        </div>
      </div>
    </div>
  )
}
