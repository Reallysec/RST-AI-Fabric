// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

/**
 * A GPU server, adapted from ReUI ai-usage-4: a 4U chassis with its lid and
 * near side panel off, one to eight GPU cards on risers, two CPUs in their
 * memory, a fan wall, a drive cage and two power supplies.
 */
import * as k from "./iso-kit"

export type Tone = k.Tone

export interface Bounds {
  x0: number
  x1: number
  y0: number
  y1: number
  z0: number
  z1: number
}

export interface Solid {
  paths: k.SolidPaths
  tone: Tone
}

export interface Mark {
  d: string
  tone: Tone
}

export interface SceneItem {
  id: string
  bounds: Bounds
  solids: Solid[]
  marks: Mark[]
  dots: k.Flat[]
  /** Set on a GPU card: its slot and its eight memory LEDs, rear first. */
  card?: { slot: number; leds: string[] }
}

/** Each memory LED stands for an eighth of the card's memory. */
export const LEDS_PER_CARD = 8
/** A server with more cards than this is not drawn. */
export const MAX_CARDS = 8

/** World units of about 5 mm: 88 wide, 140 deep, 35 tall, ears outside. */
const WALL = 35
const WIDTH = 600

const P = k.fitProjection(
  k.boxCorners({ x: -5, y: 0, w: 98, d: 142.4, r: 0 }, -2, WALL),
  WIDTH,
  420,
  { pad: 16, azimuth: 45, elevation: 30 }
)

interface Part {
  plan: k.Plan
  z: number
  h: number
  tone: Tone
  bevel?: number
}

/** A sheet-metal box: a 0.6 corner radius unless the part is thinner. */
const box = (
  x: number,
  y: number,
  z: number,
  w: number,
  d: number,
  h: number,
  tone: Tone,
  bevel = 0
): Part => ({
  plan: { x, y, w, d, r: Math.min(0.6, w / 3, d / 3) },
  z,
  h,
  tone,
  bevel,
})

function item(
  id: string,
  parts: Part[],
  marks: Mark[] = [],
  dots: k.Point3[] = []
): SceneItem {
  return {
    id,
    bounds: {
      x0: Math.min(...parts.map((part) => part.plan.x)),
      x1: Math.max(...parts.map((part) => part.plan.x + part.plan.w)),
      y0: Math.min(...parts.map((part) => part.plan.y)),
      y1: Math.max(...parts.map((part) => part.plan.y + part.plan.d)),
      z0: Math.min(...parts.map((part) => part.z)),
      z1: Math.max(...parts.map((part) => part.z + part.h)),
    },
    solids: parts.map((part) => ({
      paths: k.slabOf(part.plan, part.z, part.h, P, 3, part.bevel),
      tone: part.tone,
    })),
    marks,
    dots: k.pointsAt(dots, P),
  }
}

const onFace = (points: k.Point3[], closed = true) =>
  k.pathOf(
    points.map((point) => k.iso(point, P)),
    closed
  )

/** Closed outlines in a +x face, a +y face and a top face. */
const rectX = (x: number, y0: number, z0: number, y1: number, z1: number) =>
  onFace([
    [x, y0, z0],
    [x, y1, z0],
    [x, y1, z1],
    [x, y0, z1],
  ])

const rectY = (y: number, x0: number, z0: number, x1: number, z1: number) =>
  onFace([
    [x0, y, z0],
    [x1, y, z0],
    [x1, y, z1],
    [x0, y, z1],
  ])

const rectTop = (x: number, y: number, w: number, d: number, z: number) =>
  k.planOutline({ x, y, w, d, r: Math.min(0.4, w / 3, d / 3) }, z, P, 2)

const seam = (part: Part, z: number) => k.sideSeam(part.plan, z, P, 3)

const range = (count: number) => Array.from({ length: count }, (_, i) => i)

const leftWall = box(0, 0, 0, 1.5, 138.5, WALL, "mid")
const frontWall = box(0, 138.5, 0, 88, 1.5, WALL, "mid", 0.4)

const chassis: SceneItem[] = [
  item("floor", [box(0, 0, -2, 88, 140, 2, "lo")]),
  item(
    "left-wall",
    [leftWall],
    [
      { d: seam(leftWall, 31), tone: "faint" },
      ...range(6).map((i) => ({
        d: rectX(1.5, 118 + i * 3, 9, 119.4 + i * 3, 25),
        tone: "lo" as const,
      })),
    ]
  ),
  item(
    "rear-wall",
    [box(1.5, 0, 0, 86.5, 1.5, WALL, "mid")],
    range(7).map((i) => ({
      d: rectY(1.5, 3.4 + i * 2.4, 18, 4.6 + i * 2.4, 27),
      tone: "lo" as const,
    }))
  ),
  item("right-lip", [box(86.5, 1.5, 0, 1.5, 137, 4, "mid")]),
  item(
    "front-wall",
    [frontWall],
    [
      { d: seam(frontWall, 31), tone: "faint" },
      {
        d: onFace(
          [
            [72, 140, 0],
            [72, 140, 31],
          ],
          false
        ),
        tone: "faint",
      },
      // Eight drive sleds with latches: the model weights load from here.
      ...range(8).flatMap((i) => {
        const x0 = 4.2 + i * 8.4
        return [
          { d: rectY(140, x0, 5, x0 + 7.4, 27), tone: "lo" as const },
          { d: rectY(140, x0 + 1.6, 6.6, x0 + 5.8, 9), tone: "lo" as const },
        ]
      }),
      { d: k.sideRing([78.5, 140, 23], 1.9, "y", P, 24), tone: "mid" },
      { d: k.sideRing([78.5, 140, 23], 0.9, "y", P, 16), tone: "lo" },
      { d: rectY(140, 74.5, 6, 82.5, 12), tone: "faint" },
    ],
    [
      ...range(8).map((i): k.Point3 => [7.9 + i * 8.4, 140, 24.6]),
      [76.4, 140, 17.5],
      [80.6, 140, 17.5],
    ]
  ),
  ...[-5, 88].flatMap((x, i) => [
    item(
      `ear-${i}`,
      [box(x, 137, 0, 5, 3, WALL, "mid", 0.3)],
      [],
      [
        [x + 2.5, 140, 5],
        [x + 2.5, 140, 30],
      ]
    ),
    item(`handle-${i}`, [box(x + 1, 140, 10, 3, 2.4, 15, "mid", 0.3)]),
  ]),
]

const power: SceneItem[] = [2, 12].map((x, i) => {
  const psu = box(x, 1.5, 0, 9, 40, 14, "mid", 0.4)
  return item(
    `psu-${i}`,
    [psu],
    [
      { d: rectTop(x + 1.5, 8, 6, 14, 14), tone: "faint" },
      { d: seam(psu, 11), tone: "faint" },
      { d: k.sideRing([x + 4.5, 41.5, 6.6], 3.2, "y", P, 28), tone: "lo" },
      { d: k.sideRing([x + 4.5, 41.5, 6.6], 1, "y", P, 12), tone: "lo" },
    ],
    [
      [x + 1, 39.5, 14],
      [x + 8, 39.5, 14],
    ]
  )
})

const board: SceneItem[] = [
  item(
    "motherboard",
    [box(22.5, 1.5, 0, 63.5, 102.5, 1.2, "lo")],
    [],
    [
      [24, 102, 1.2],
      [84.5, 102, 1.2],
      [52, 102, 1.2],
    ]
  ),
  item(
    "io-board",
    [box(4, 56, 0, 16, 34, 1.2, "lo")],
    [],
    [
      [5.5, 57.5, 1.2],
      [18.5, 88.5, 1.2],
    ]
  ),
  item("bmc", [box(6.5, 74, 1.2, 8, 8, 1.4, "mid", 0.3)]),
  ...[6.5, 11.5].map((x, i) =>
    item(
      `nvme-${i}`,
      [box(x, 58.5, 1.2, 3.4, 12, 0.8, "mid")],
      [],
      [[x + 1.7, 59.6, 2]]
    )
  ),
  item("chipset", [box(40, 64, 1.2, 8, 6, 1.6, "mid", 0.3)]),
  // Power stages beside each socket, with their capacitors.
  ...[30, 64].flatMap((x, i) => [
    item(`vrm-${i}`, [box(x, 66, 1.2, 14, 4, 3.2, "mid", 0.3)]),
    ...range(5).map((c) =>
      item(`cap-${i}-${c}`, [
        box(x + 1 + c * 2.8, 62.6, 1.2, 1.4, 1.4, 2.4, "lo"),
      ])
    ),
  ]),
]

/** Up to four double-width cards, else eight slimmer ones. */
const cardsOf = (count: number): SceneItem[] => {
  const [first, pitch, width] = count > 4 ? [23.5, 7.9, 6.4] : [25, 15, 9]
  return range(count).flatMap((slot) => cardAt(slot, first + slot * pitch, width))
}

function cardAt(gpu: number, x: number, width: number): SceneItem[] {
  const right = x + width
  const shroud = box(x, 2.7, 4, width, 52, 22, "hi", 0.6)
  const card: SceneItem = {
    ...item(
      `gpu-${gpu}`,
      [shroud],
      [
        // The LED window on the top edge, closed so no line ends loose.
        { d: rectTop(x + width * 0.2, 8.2, width * 0.6, 42.7, 26), tone: "faint" },
        { d: seam(shroud, 23.5), tone: "faint" },
        { d: rectX(right, 8, 9, 24, 18), tone: "faint" },
        ...range(7).map((i) => ({
          d: rectX(right, 38 + i * 2.1, 7, 39 + i * 2.1, 19),
          tone: "lo" as const,
        })),
        ...range(3).map((i) => ({
          d: rectY(54.7, x + 1.2, 8 + i * 4, right - 1.2, 10 + i * 4),
          tone: "lo" as const,
        })),
      ],
      [
        [right, 4.6, 6],
        [right, 52.8, 6],
        [right, 4.6, 21.6],
        [right, 52.8, 21.6],
      ]
    ),
    card: {
      slot: gpu,
      leds: range(LEDS_PER_CARD).map((i) =>
        rectTop(x + width * 0.29, 9 + i * 5.2, width * 0.42, 4, 26)
      ),
    },
  }
  return [
    item(`riser-${gpu}`, [box(x + width / 2 - 1.5, 6, 1.2, 3, 44, 2.8, "lo")]),
    item(
      `bracket-${gpu}`,
      [box(x, 1.5, 3, width, 1.2, 28, "mid")],
      [],
      [[x + width / 2, 2.1, 31]]
    ),
    card,
    item(`socket-${gpu}`, [box(x + width * 0.28, 51.4, 26, width * 0.44, 2.6, 1.4, "mid", 0.3)]),
  ]
}

const compute: SceneItem[] = [
  ...[30, 64].map((x, i) =>
    item(
      `heatsink-${i}`,
      [box(x, 75, 1.2, 14, 22, 13.8, "mid")],
      range(9).flatMap((f) => {
        const fin = x + 1.4 * (f + 1)
        return [
          {
            d: onFace(
              [
                [fin, 75, 15],
                [fin, 97, 15],
              ],
              false
            ),
            tone: "lo" as const,
          },
          {
            d: onFace(
              [
                [fin, 97, 1.2],
                [fin, 97, 15],
              ],
              false
            ),
            tone: "lo" as const,
          },
        ]
      })
    )
  ),
  ...[23.6, 25.6, 27.6, 46, 48, 50, 57.6, 59.6, 61.6, 80, 82, 84].map((x, i) =>
    item(
      `dimm-${i}`,
      [box(x, 72, 1.2, 1.2, 28, 9, "mid")],
      [],
      [
        [x + 0.6, 73, 10.2],
        [x + 0.6, 99, 10.2],
      ]
    )
  ),
]

const cooling: SceneItem[] = [
  ...range(5).flatMap((i) => {
    const x = 2 + i * 16.8
    const cx = x + 8
    const spokes = [45, 135, 225, 315].map((angle) => {
      const turn = (angle * Math.PI) / 180
      const [dx, dz] = [Math.cos(turn), Math.sin(turn)]
      return {
        d: onFace(
          [
            [cx + dx * 1.8, 114, 15 + dz * 1.8],
            [cx + dx * 6.6, 114, 15 + dz * 6.6],
          ],
          false
        ),
        tone: "lo" as const,
      }
    })
    return [
      item(
        `fan-${i}`,
        [box(x, 106, 0, 16, 8, 30, "mid", 0.4)],
        [
          { d: k.sideRing([cx, 114, 15], 6.6, "y", P, 48), tone: "lo" },
          { d: k.sideRing([cx, 114, 15], 1.8, "y", P, 20), tone: "mid" },
          ...spokes,
        ],
        [
          [x + 1.6, 114, 1.8],
          [x + 14.4, 114, 1.8],
          [x + 1.6, 114, 28.2],
          [x + 14.4, 114, 28.2],
        ]
      ),
      item(`fan-handle-${i}`, [box(x + 5, 107.5, 30, 6, 5, 1.5, "mid", 0.3)]),
    ]
  }),
  item(
    "drive-cage",
    [box(2, 118, 0, 84.5, 20.5, 14, "mid")],
    range(7).map((i) => {
      const x = 12.2 + i * 8.4
      return {
        d: onFace(
          [
            [x, 118, 14],
            [x, 138.5, 14],
          ],
          false
        ),
        tone: "lo" as const,
      }
    })
  ),
]

const EPSILON = 0.01

/** -1 when a plane puts a behind b, 1 when in front, 0 when none does. */
function sideOf(a: Bounds, b: Bounds) {
  if (a.x1 <= b.x0 + EPSILON || a.y1 <= b.y0 + EPSILON) return -1
  if (a.z1 <= b.z0 + EPSILON) return -1
  if (b.x1 <= a.x0 + EPSILON || b.y1 <= a.y0 + EPSILON) return 1
  if (b.z1 <= a.z0 + EPSILON) return 1
  return 0
}

function screenRect({ x0, x1, y0, y1, z0, z1 }: Bounds) {
  const points = [x0, x1].flatMap((x) =>
    [y0, y1].flatMap((y) => [z0, z1].map((z) => k.iso([x, y, z], P)))
  )
  return {
    left: Math.min(...points.map(([x]) => x)),
    right: Math.max(...points.map(([x]) => x)),
    top: Math.min(...points.map(([, y]) => y)),
    bottom: Math.max(...points.map(([, y]) => y)),
  }
}

/**
 * Back to front: where two parts overlap on screen, the one behind a
 * separating plane paints first; ties fall back to the kit's depthOf.
 */
function paintOrder(items: SceneItem[]) {
  const rects = items.map((part) => screenRect(part.bounds))
  const depth = items.map(({ bounds: b }) =>
    k.depthOf([(b.x0 + b.x1) / 2, (b.y0 + b.y1) / 2, (b.z0 + b.z1) / 2], P)
  )
  const next: number[][] = items.map(() => [])
  const waiting = items.map(() => 0)
  for (let a = 0; a < items.length; a++) {
    for (let b = a + 1; b < items.length; b++) {
      const [ra, rb] = [rects[a], rects[b]]
      if (
        ra.left >= rb.right ||
        rb.left >= ra.right ||
        ra.top >= rb.bottom ||
        rb.top >= ra.bottom
      )
        continue
      const side = sideOf(items[a].bounds, items[b].bounds)
      const behind = side === 0 ? depth[a] <= depth[b] : side < 0
      const [first, last] = behind ? [a, b] : [b, a]
      next[first].push(last)
      waiting[last]++
    }
  }
  const order: SceneItem[] = []
  const done = items.map(() => false)
  for (let step = 0; step < items.length; step++) {
    let pick = -1
    for (let i = 0; i < items.length; i++) {
      if (done[i] || waiting[i] > 0) continue
      if (pick < 0 || depth[i] < depth[pick]) pick = i
    }
    // Disjoint boxes never form a cycle; nearest-last keeps it drawable.
    if (pick < 0)
      for (let i = 0; i < items.length; i++)
        if (!done[i] && (pick < 0 || depth[i] < depth[pick])) pick = i
    done[pick] = true
    order.push(items[pick])
    for (const after of next[pick]) waiting[after]--
  }
  return order
}

const scenes = new Map<number, SceneItem[]>()

/** The server with this many cards, back to front. */
export function sceneOf(count: number): SceneItem[] {
  let scene = scenes.get(count)
  if (!scene) {
    scene = paintOrder([...chassis, ...power, ...board, ...cardsOf(count), ...compute, ...cooling])
    scenes.set(count, scene)
  }
  return scene
}

/** The soft shadow under the chassis, drawn before everything. */
export const HALO = k.haloOf({ x: -6, y: -1, w: 100, d: 145, r: 6 }, -2.5, 0, P)

const frame = chassis.map((part) => screenRect(part.bounds))
const PAD = 14
const left = Math.min(...frame.map((rect) => rect.left)) - PAD
const top = Math.min(...frame.map((rect) => rect.top)) - PAD
export const VIEW_BOX = [
  left,
  top,
  Math.max(...frame.map((rect) => rect.right)) + PAD - left,
  Math.max(...frame.map((rect) => rect.bottom)) + PAD - top,
]
  .map((value) => Math.round(value))
  .join(" ")
