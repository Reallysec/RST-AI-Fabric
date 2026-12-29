// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Release notes of one or more versions. Plain text on purpose: they come from
// the signed manifest or package and are never rendered as HTML.
import { TriangleAlertIcon } from "lucide-react"

import { Alert, AlertDescription, AlertTitle } from "@/components/reui/alert"
import type { ReleaseNotes } from "@/lib/api"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

/** "升级前请注意" of all the versions together; nothing when there is none. */
export function UpgradeAttention({ versions = [], className }: { versions?: ReleaseNotes[]; className?: string }) {
  const items = versions.filter((v) => v.attention)
  if (items.length === 0) return null
  return (
    <Alert variant="warning" className={className} data-testid="upgrade-attention">
      <TriangleAlertIcon aria-hidden="true" />
      <AlertTitle>{t.update.attention}</AlertTitle>
      <AlertDescription className="flex flex-col gap-2">
        {items.map((v) => (
          <div key={v.version}>
            {versions.length > 1 ? <p className="font-medium tabular-nums">{v.version}</p> : null}
            <p className="break-words whitespace-pre-wrap">{v.attention}</p>
          </div>
        ))}
      </AlertDescription>
    </Alert>
  )
}

/** The notes version by version, newest first. */
export function ReleaseNotesList({
  versions = [],
  withAttention,
  className,
}: {
  versions?: ReleaseNotes[]
  /** Keep "升级前请注意" with its version instead of leaving it to UpgradeAttention. */
  withAttention?: boolean
  className?: string
}) {
  return (
    <div
      className={cn("bg-muted/50 flex flex-col gap-4 overflow-y-auto rounded-md p-3 text-sm", className)}
      // Scrollable text has to be reachable with the keyboard.
      tabIndex={0}
      role="region"
      aria-label={t.update.notes}
      data-testid="release-notes"
    >
      {versions.length === 0 ? <p className="text-muted-foreground">{t.update.noNotes}</p> : null}
      {versions.map((v) => (
        <section key={v.version} className="flex flex-col gap-1">
          <h4 className="font-medium tabular-nums">{v.version}</h4>
          {withAttention && v.attention ? (
            <p className="break-words whitespace-pre-wrap">{`${t.update.attention}\n${v.attention}`}</p>
          ) : null}
          {v.notes || !v.attention ? (
            <p className="text-muted-foreground break-words whitespace-pre-wrap">{v.notes || t.update.noNotes}</p>
          ) : null}
        </section>
      ))}
    </div>
  )
}
