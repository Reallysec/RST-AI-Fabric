// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

/**
 * Adapted from ReUI ai-usage-2. The period's total fans out to projects, models
 * and keys, and the chosen split fans out to its items, joined by curves drawn
 * from the nodes' layout boxes. In a narrow space the same nodes stack and the
 * curves hide.
 */
import { BoxIcon, FolderIcon, KeyRoundIcon, type LucideIcon } from "lucide-react"
import { motion, MotionConfig } from "motion/react"
import { useLayoutEffect, useRef, useState, type CSSProperties } from "react"

import { Item } from "@/components/ui/item"
import type { UsageTrendGroup } from "@/lib/api"
import { formatPercent } from "@/lib/format"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

import { formatMetric, metricValue, MAX_LEAVES, type Leaf, type SpendMetric } from "./spend"

export type Split = { group: UsageTrendGroup; leaves: Leaf[]; count: number }

const ICONS: Record<UsageTrendGroup, LucideIcon> = { project: FolderIcon, model: BoxIcon, key: KeyRoundIcon }

/** Room between a node's edge and the dot its curve ends on. */
const GAP = 6
/** How far the middle item sits right of the first and last. */
const ARC = 24
const EASE_OUT = [0.22, 1, 0.36, 1] as const
/** Items trading ranks when the metric changes. */
const REORDER = { type: "spring", duration: 0.3, bounce: 0 } as const
const SELECTED = "border-primary/30 bg-primary/5 dark:bg-primary/10"

type Anchor = { left: number; right: number; mid: number }
type Geometry = { width: number; height: number; root: Anchor; splits: Anchor[]; leaves: Anchor[] }

const anchorOf = (el: HTMLElement): Anchor => ({
  left: el.offsetLeft,
  right: el.offsetLeft + el.offsetWidth,
  mid: el.offsetTop + el.offsetHeight / 2,
})

function curve(x1: number, y1: number, x2: number, y2: number) {
  const pull = (x2 - x1) / 2
  return `M ${x1} ${y1} C ${x1 + pull} ${y1}, ${x2 - pull} ${y2}, ${x2} ${y2}`
}

function arcOffset(index: number, count: number) {
  const at = (index - (count - 1) / 2) / ((MAX_LEAVES - 1) / 2)
  return (1 - at * at) * ARC
}

/** Each item's share of the split; the one being read is solid. */
function SplitBar({ leaves, metric, focusId }: { leaves: Leaf[]; metric: SpendMetric; focusId?: string }) {
  return (
    <span aria-hidden="true" className="flex h-1.5 gap-0.5">
      {leaves.map((leaf) => (
        <span
          key={leaf.id}
          className={cn("h-full min-w-1 rounded-full", leaf.id === focusId ? "bg-primary" : "bg-muted-foreground/30")}
          style={{ flexGrow: metricValue(leaf, metric) }}
        />
      ))}
    </span>
  )
}

export function SpendMap({
  total,
  splits,
  group,
  leafId,
  metric,
  onGroupChange,
  onLeafChange,
}: {
  total: Leaf
  splits: Split[]
  group: UsageTrendGroup
  /** The item being read; null reads the total. */
  leafId: string | null
  metric: SpendMetric
  onGroupChange: (group: UsageTrendGroup) => void
  onLeafChange: (id: string | null) => void
}) {
  const at = splits.findIndex((split) => split.group === group)
  const { leaves } = splits[at]
  const all = metricValue(total, metric)
  const picked = leaves.findIndex((leaf) => leaf.id === leafId)
  // The first paint is complete; only a switch of split draws its fan in.
  const [switched, setSwitched] = useState(false)

  const canvas = useRef<HTMLDivElement>(null)
  const root = useRef<HTMLButtonElement>(null)
  const splitNodes = useRef<(HTMLElement | null)[]>([])
  const leafNodes = useRef<(HTMLElement | null)[]>([])
  const [geometry, setGeometry] = useState<Geometry | null>(null)

  useLayoutEffect(() => {
    const box = canvas.current
    if (!box) return
    const measure = () => {
      if (!root.current) return
      const found = (nodes: (HTMLElement | null)[], count: number) =>
        nodes.slice(0, count).flatMap((node) => (node ? [anchorOf(node)] : []))
      setGeometry({
        width: box.offsetWidth,
        height: box.offsetHeight,
        root: anchorOf(root.current),
        splits: found(splitNodes.current, splits.length),
        leaves: found(leafNodes.current, leaves.length),
      })
    }
    measure()
    const observer = new ResizeObserver(measure)
    observer.observe(box)
    return () => observer.disconnect()
  }, [group, metric, leaves.length, splits.length])

  const from = geometry?.splits[at]
  const line = (on: boolean) => cn("transition-colors", on ? "stroke-primary" : "stroke-muted-foreground/30")

  return (
    <MotionConfig reducedMotion="user">
      <div
        ref={canvas}
        data-testid="spend-map"
        className="relative grid w-full gap-4 @2xl:grid-cols-[8.5rem_11rem_minmax(0,1fr)] @2xl:items-center @2xl:gap-x-11"
      >
        {geometry && from ? (
          <svg
            aria-hidden="true"
            viewBox={`0 0 ${geometry.width} ${geometry.height}`}
            className="pointer-events-none absolute inset-0 hidden size-full overflow-visible @2xl:block"
            fill="none"
          >
            {geometry.splits.map((split, index) => (
              <path
                key={splits[index].group}
                d={curve(geometry.root.right + GAP, geometry.root.mid, split.left - GAP, split.mid)}
                className={line(index === at)}
              />
            ))}
            <g key={group}>
              {geometry.leaves.map((leaf, index) => (
                <g key={index} className={line(index === picked)}>
                  <motion.path
                    d={curve(from.right + GAP, from.mid, leaf.left - GAP, leaf.mid)}
                    initial={switched ? { pathLength: 0 } : false}
                    animate={{ pathLength: 1 }}
                    transition={{ duration: 0.22, ease: EASE_OUT }}
                  />
                </g>
              ))}
            </g>
          </svg>
        ) : null}

        <Item
          variant="outline"
          render={<button type="button" ref={root} />}
          aria-pressed={leafId === null}
          onClick={() => onLeafChange(null)}
          className={cn(
            "bg-card flex-col flex-nowrap items-start gap-1 text-start",
            leafId === null ? SELECTED : "hover:bg-muted/50"
          )}
        >
          <span className="text-muted-foreground text-xs">{total.label}</span>
          <span className="max-w-full truncate text-lg font-semibold tracking-tight tabular-nums">
            {formatMetric(all, metric, true)}
          </span>
        </Item>

        <div role="group" aria-label={t.usage.dimensionLabel} className="grid grid-cols-3 gap-2 @2xl:grid-cols-1 @2xl:gap-3">
          {splits.map((split, index) => {
            const Icon = ICONS[split.group]
            const on = index === at
            return (
              <Item
                key={split.group}
                variant="outline"
                render={
                  <button
                    type="button"
                    ref={(el) => {
                      splitNodes.current[index] = el
                    }}
                  />
                }
                aria-pressed={on}
                onClick={() => {
                  if (on) return
                  setSwitched(true)
                  onGroupChange(split.group)
                }}
                className={cn(
                  "bg-card min-w-0 flex-col flex-nowrap items-stretch gap-2.5 text-start",
                  on ? SELECTED : "hover:bg-muted/50"
                )}
              >
                <span className="flex items-center gap-2">
                  <Icon aria-hidden="true" className="text-muted-foreground size-4 shrink-0 max-sm:hidden" />
                  <span className="min-w-0 flex-1 truncate font-medium">{t.usage.split[split.group]}</span>
                  <span className="text-muted-foreground text-xs tabular-nums">{split.count}</span>
                </span>
                <SplitBar leaves={split.leaves} metric={metric} focusId={on ? (leafId ?? undefined) : undefined} />
              </Item>
            )
          })}
        </div>

        <div role="group" aria-label={t.usage.split[group]} className="flex flex-col justify-center gap-2 @2xl:min-h-88">
          {leaves.map((leaf, index) => {
            const value = metricValue(leaf, metric)
            return (
              <motion.div
                key={`${group}:${leaf.id}`}
                ref={(el: HTMLDivElement | null) => {
                  leafNodes.current[index] = el
                }}
                layout="position"
                initial={switched ? { opacity: 0 } : false}
                animate={{ opacity: 1 }}
                transition={{ layout: REORDER, duration: 0.2, ease: EASE_OUT }}
                className="min-w-0 @2xl:ms-(--arc) @2xl:me-[calc(24px-var(--arc))]"
                style={{ "--arc": `${arcOffset(index, leaves.length)}px` } as CSSProperties}
              >
                <Item
                  variant="outline"
                  size="xs"
                  render={<button type="button" />}
                  data-testid="spend-leaf"
                  aria-pressed={leaf.id === leafId}
                  onClick={() => onLeafChange(leaf.id === leafId ? null : leaf.id)}
                  className={cn(
                    "bg-card min-h-12 flex-nowrap justify-between gap-3 text-start",
                    leaf.id === leafId ? SELECTED : "hover:bg-muted/50"
                  )}
                >
                  <span
                    className={cn("min-w-0 truncate font-medium", group === "model" && "font-mono text-xs")}
                    title={leaf.label}
                  >
                    {leaf.label}
                  </span>
                  <span className="text-muted-foreground shrink-0 text-xs tabular-nums">
                    <span className="text-foreground font-medium">{formatMetric(value, metric, true)}</span>
                    {" · "}
                    {formatPercent(all > 0 ? value / all : 0)}
                  </span>
                </Item>
              </motion.div>
            )
          })}
        </div>
      </div>
    </MotionConfig>
  )
}
