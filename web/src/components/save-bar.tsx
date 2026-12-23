// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { t } from "@/lib/strings"

/** Shown inside a form while it has unsaved changes; Save submits the form. */
export function SaveBar({
  pending,
  problem,
  onDiscard,
  testId,
}: {
  pending: boolean
  /** What has to be corrected before saving. */
  problem?: string
  onDiscard: () => void
  testId: string
}) {
  return (
    <div
      data-testid={testId}
      className="bg-background sticky bottom-4 z-10 flex items-center justify-between gap-3 rounded-lg border px-4 py-3 shadow-lg"
    >
      <span role="status" className="text-sm">
        {problem ?? t.common.unsaved}
      </span>
      <div className="flex items-center gap-2">
        <Button type="button" variant="ghost" size="sm" disabled={pending} onClick={onDiscard}>
          {t.common.discard}
        </Button>
        <Button type="submit" size="sm" disabled={pending || problem !== undefined}>
          {pending ? <Spinner data-icon="inline-start" /> : null}
          {t.common.save}
        </Button>
      </div>
    </div>
  )
}
