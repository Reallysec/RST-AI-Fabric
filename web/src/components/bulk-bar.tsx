// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useState, type ReactNode } from "react"
import { CirclePauseIcon, CirclePlayIcon, Trash2Icon, XIcon } from "lucide-react"
import { toast } from "sonner"

import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog"
import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import type { BatchAction, BatchResult } from "@/lib/api"
import { formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

/**
 * Action bar shown above a table while rows are selected. Runs a batch call
 * and reports per-item failures; the caller refreshes its data in onDone.
 */
export function BulkBar({
  count,
  run,
  onDone,
  onClear,
  deleteTitle,
  deleteDescription,
  canEnable = true,
  extra,
}: {
  count: number
  run: (action: BatchAction) => Promise<BatchResult>
  onDone: () => void
  onClear: () => void
  deleteTitle: string
  deleteDescription: string
  canEnable?: boolean
  extra?: ReactNode
}) {
  const [pending, setPending] = useState<BatchAction | null>(null)
  const [confirming, setConfirming] = useState(false)

  async function execute(action: BatchAction) {
    setPending(action)
    try {
      const res = await run(action)
      const ok = formatNumber(res.succeeded.length)
      if (res.failed.length === 0) {
        toast.success(t.bulk.done(ok))
      } else {
        // Group identical reasons so 200 "not found" rows don't flood the toast.
        const reasons = [...new Set(res.failed.map((f) => f.error))].slice(0, 3).join("; ")
        toast.warning(t.bulk.partial(ok, formatNumber(res.failed.length)), { description: reasons })
      }
      onDone()
    } catch (error) {
      toast.error(t.common.requestFailed, { description: (error as Error).message })
    } finally {
      setPending(null)
      setConfirming(false)
    }
  }

  if (count === 0) return null
  return (
    <div
      role="region"
      aria-label={t.bulk.selected(formatNumber(count))}
      data-testid="bulk-bar"
      className="bg-muted/50 flex flex-wrap items-center gap-2 rounded-lg border px-3 py-2"
    >
      <span className="text-sm font-medium" aria-live="polite">{t.bulk.selected(formatNumber(count))}</span>
      <div className="ms-auto flex flex-wrap items-center gap-2">
        {extra}
        {canEnable ? (
          <Button size="sm" variant="outline" disabled={pending !== null} onClick={() => execute("enable")} data-testid="bulk-enable">
            {pending === "enable" ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <CirclePlayIcon data-icon="inline-start" aria-hidden="true" />
            )}
            {t.bulk.enable}
          </Button>
        ) : null}
        <Button size="sm" variant="outline" disabled={pending !== null} onClick={() => execute("disable")} data-testid="bulk-disable">
          {pending === "disable" ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <CirclePauseIcon data-icon="inline-start" aria-hidden="true" />
          )}
          {t.bulk.disable}
        </Button>
        <Button size="sm" variant="destructive" disabled={pending !== null} onClick={() => setConfirming(true)} data-testid="bulk-delete">
          <Trash2Icon data-icon="inline-start" aria-hidden="true" />
          {t.bulk.delete}
        </Button>
        <Button size="sm" variant="ghost" onClick={onClear} disabled={pending !== null} data-testid="bulk-clear">
          <XIcon data-icon="inline-start" aria-hidden="true" />
          {t.bulk.clear}
        </Button>
      </div>
      <ConfirmDeleteDialog
        open={confirming}
        title={deleteTitle}
        description={deleteDescription}
        pending={pending === "delete"}
        onConfirm={() => execute("delete")}
        onOpenChange={(open) => !open && setConfirming(false)}
      />
    </div>
  )
}
