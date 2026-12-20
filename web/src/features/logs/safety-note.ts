// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { t } from "@/lib/strings"

/**
 * Turns a request log's safety_note into one readable line per finding. The
 * gateway writes `; `-separated findings: `injection:<rule>,<rule>`,
 * `moderation_failed:<input|output>` or `unscreened:token_ids`. Unknown shapes
 * are shown as written.
 */
export function describeSafety(note: string): string[] {
  return note.split("; ").map((finding) => {
    const i = finding.indexOf(":")
    const kind = finding.slice(0, i)
    const detail = finding.slice(i + 1)
    if (kind === "injection") {
      const labels: Record<string, string> = t.logs.safetyRules
      return t.logs.safetyInjection(detail.split(",").map((r) => labels[r] ?? r).join(t.logs.safetyRuleSeparator))
    }
    if (finding === "unscreened:token_ids") return t.logs.safetyTokenIds
    const failed: Record<string, string> = t.logs.safetyModerationFailed
    return (kind === "moderation_failed" && failed[detail]) || finding
  })
}
