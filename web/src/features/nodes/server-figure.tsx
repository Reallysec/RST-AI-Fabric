// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

/**
 * The server drawn back to front, adapted from ReUI ai-usage-4: paper fills
 * that hide what sits behind, side faces shaded by the light, thin outlines.
 * Each card's LEDs read how full its memory is; the picked card is lit.
 */
import { memo, useId, type KeyboardEvent } from "react"

import { cn } from "@/lib/utils"

import { HALO, LEDS_PER_CARD, sceneOf, VIEW_BOX, type SceneItem, type Solid } from "./server-scene"

const LINE = {
  hi: "stroke-foreground/80",
  mid: "stroke-foreground/45",
  lo: "stroke-foreground/28",
  faint: "stroke-foreground/14",
} as const

const LED = {
  normal: "fill-foreground/40",
  watch: "fill-warning",
  bad: "fill-destructive",
} as const

/** The kit's four side tones, darkest first, laid over the paper fill. */
const SHADE = [
  "fill-black/[0.12] dark:fill-black/50",
  "fill-black/[0.085] dark:fill-black/40",
  "fill-black/[0.055] dark:fill-black/30",
  "fill-black/[0.03] dark:fill-black/20",
]

const SHADE_LIT = [
  "fill-black/[0.07] dark:fill-black/30",
  "fill-black/[0.05] dark:fill-black/24",
  "fill-black/[0.03] dark:fill-black/18",
  "fill-black/[0.015] dark:fill-black/10",
]

function SolidShape({ solid, lit = false }: { solid: Solid; lit?: boolean }) {
  const { paths, tone } = solid
  return (
    <>
      <path d={paths.fill} className="fill-card" />
      {paths.shades.map((d, shade) =>
        d ? (
          <path
            key={shade}
            d={d}
            className={(lit ? SHADE_LIT : SHADE)[shade]}
          />
        ) : null
      )}
      <path
        d={paths.top}
        className={
          lit
            ? "fill-transparent dark:fill-white/[0.07]"
            : "fill-transparent dark:fill-white/[0.025]"
        }
      />
      {paths.crease ? (
        <path d={paths.crease} className={cn("fill-none", LINE.faint)} />
      ) : null}
      {paths.bevel ? (
        <path
          d={paths.bevel}
          className={cn("fill-none", tone === "hi" ? LINE.lo : LINE.faint)}
        />
      ) : null}
      <path
        d={paths.outline}
        className={cn(
          "fill-none transition-colors duration-150",
          lit ? "stroke-foreground" : LINE[tone],
          !lit && "group-hover/card:stroke-foreground"
        )}
      />
    </>
  )
}

function Details({ part }: { part: SceneItem }) {
  return (
    <>
      {part.marks.map((mark, index) => (
        <path
          key={index}
          d={mark.d}
          className={cn("fill-none", LINE[mark.tone])}
        />
      ))}
      {part.dots.map(([cx, cy], index) => (
        <circle
          key={index}
          cx={Math.round(cx * 10) / 10}
          cy={Math.round(cy * 10) / 10}
          r={1}
          className="fill-foreground/45"
        />
      ))}
    </>
  )
}

const StaticPart = memo(function StaticPart({ part }: { part: SceneItem }) {
  return (
    <g aria-hidden="true">
      {part.solids.map((solid, index) => (
        <SolidShape key={index} solid={solid} />
      ))}
      <Details part={part} />
    </g>
  )
})

export interface CardView {
  label: string
  /** Share of the memory in use, 0 to 1; null when the node is offline. */
  memory: number | null
  tone: keyof typeof LED
  lit: boolean
}

function CardPart({
  part,
  view,
  onPick,
}: {
  part: SceneItem
  view: CardView
  onPick: () => void
}) {
  const handleKeyDown = (event: KeyboardEvent<SVGGElement>) => {
    if (event.key !== "Enter" && event.key !== " ") return
    event.preventDefault()
    onPick()
  }

  return (
    <g
      role="button"
      tabIndex={0}
      aria-label={view.label}
      aria-pressed={view.lit}
      onClick={onPick}
      onKeyDown={handleKeyDown}
      className="group/card cursor-pointer outline-none"
    >
      {part.solids.map((solid, index) => (
        <SolidShape key={index} solid={solid} lit={view.lit} />
      ))}
      <Details part={part} />
      {part.card?.leds.map((d, index) => {
        const used = view.memory !== null && index < Math.ceil(view.memory * LEDS_PER_CARD - 0.25)
        return (
          <path
            key={index}
            d={d}
            className={cn(
              "transition-colors duration-150",
              !used ? "fill-foreground/[0.07]" : view.lit && view.tone === "normal" ? "fill-foreground" : LED[view.tone]
            )}
          />
        )
      })}
      <path
        d={part.solids[0].paths.fill}
        className="stroke-ring/60 fill-none stroke-3 opacity-0 group-focus-visible/card:opacity-100"
      />
    </g>
  )
}

export function ServerFigure({
  label,
  cards,
  onPick,
}: {
  label: string
  cards: CardView[]
  /** Called with the position of the card in `cards`. */
  onPick: (card: number) => void
}) {
  const haloId = useId()

  return (
    <svg
      viewBox={VIEW_BOX}
      role="group"
      aria-label={label}
      strokeWidth={0.7}
      strokeLinejoin="round"
      strokeLinecap="round"
      className="mx-auto block h-auto w-full max-w-120 [&_circle]:[vector-effect:non-scaling-stroke] [&_path]:[vector-effect:non-scaling-stroke]"
    >
      <defs>
        <filter id={haloId} x="-20%" y="-20%" width="140%" height="140%">
          <feGaussianBlur stdDeviation="7" />
        </filter>
      </defs>
      <path
        d={HALO}
        filter={`url(#${haloId})`}
        aria-hidden="true"
        className="fill-black/20 dark:fill-black/70"
      />
      {sceneOf(cards.length).map((part) => {
        const slot = part.card?.slot
        if (slot === undefined) return <StaticPart key={part.id} part={part} />
        return (
          <CardPart
            key={part.id}
            part={part}
            view={cards[slot]}
            onPick={() => onPick(slot)}
          />
        )
      })}
    </svg>
  )
}
