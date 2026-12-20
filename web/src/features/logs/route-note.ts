// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { t } from "@/lib/strings"

const HOP_RE = /^(fallback|long_context)(?::([a-z0-9_]+))? from (.+)$/

/**
 * Turns a request log's route_note into one readable line per hop. The
 * gateway writes `; `-separated hops: `fallback:<code> from <model>`,
 * `long_context from <model>` or `long_context:context_length from <model>`.
 * Unknown shapes are shown as written.
 */
export function describeRoute(note: string): string[] {
  return note.split("; ").map((hop) => {
    const m = HOP_RE.exec(hop)
    if (!m) return hop
    const [, kind, code, from] = m
    if (kind === "long_context" && !code) return t.logs.routeLongContext(from)
    return t.logs.routeFallback(from, t.logs.routeReasons[code ?? ""] ?? code ?? kind)
  })
}
