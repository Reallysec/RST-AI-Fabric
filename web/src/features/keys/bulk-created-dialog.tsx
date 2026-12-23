// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { DownloadIcon, TriangleAlertIcon } from "lucide-react"
import { useState } from "react"

import { Alert, AlertDescription } from "@/components/reui/alert"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import type { Key } from "@/lib/api"
import { formatNumber } from "@/lib/format"
import { projectName, t } from "@/lib/strings"

export type BulkCreated = { items: { key: Key; secret: string }[]; error?: string }

function csvCell(v: string) {
  return /[",\n]/.test(v) ? `"${v.replaceAll('"', '""')}"` : v
}

function downloadCsv(items: BulkCreated["items"]) {
  const rows = [t.bulk.csvHeader, ...items.map((i) => [i.key.name, i.secret, projectName(i.key.project_id, i.key.project_name), i.key.id])]
  // BOM so Excel opens UTF-8 (Chinese names) correctly.
  const blob = new Blob(["﻿" + rows.map((r) => r.map(csvCell).join(",")).join("\r\n")], {
    type: "text/csv;charset=utf-8",
  })
  const url = URL.createObjectURL(blob)
  const a = document.createElement("a")
  a.href = url
  a.download = `api-keys-${new Date().toISOString().slice(0, 19).replaceAll(":", "")}.csv`
  a.click()
  URL.revokeObjectURL(url)
}

/**
 * Shows bulk-created keys once. Closing is only offered after the CSV was
 * downloaded, because the secrets cannot be retrieved again.
 */
export function BulkCreatedDialog({ result, onClose }: { result: BulkCreated | null; onClose: () => void }) {
  const [downloaded, setDownloaded] = useState(false)
  const items = result?.items ?? []

  return (
    <Dialog
      open={result !== null}
      onOpenChange={(open) => {
        if (!open && downloaded) {
          setDownloaded(false)
          onClose()
        }
      }}
    >
      <DialogContent className="sm:max-w-2xl" showCloseButton={downloaded}>
        <DialogHeader>
          <DialogTitle>{t.bulk.createdTitle(formatNumber(items.length))}</DialogTitle>
          <DialogDescription>
            {items.length > 0 && items.every((i) => i.key.revealable)
              ? t.bulk.createdDescriptionAgain
              : t.bulk.createdDescription}
          </DialogDescription>
        </DialogHeader>
        {result?.error ? (
          <Alert variant="warning">
            <TriangleAlertIcon aria-hidden="true" />
            <AlertDescription>{t.bulk.createdPartial(result.error)}</AlertDescription>
          </Alert>
        ) : null}
        <div className="max-h-72 overflow-y-auto rounded-md border">
          <table className="w-full text-xs">
            <tbody>
              {items.map((i) => (
                <tr key={i.key.id} className="border-b last:border-0">
                  <td className="px-3 py-1.5 font-medium whitespace-nowrap">{i.key.name}</td>
                  <td className="text-muted-foreground px-3 py-1.5 font-mono break-all">{i.secret}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
        <DialogFooter>
          <Button
            type="button"
            variant={downloaded ? "outline" : "default"}
            onClick={() => {
              downloadCsv(items)
              setDownloaded(true)
            }}
          >
            <DownloadIcon data-icon="inline-start" aria-hidden="true" />
            {t.bulk.downloadCsv}
          </Button>
          <Button
            type="button"
            variant={downloaded ? "default" : "outline"}
            disabled={!downloaded}
            onClick={() => {
              setDownloaded(false)
              onClose()
            }}
          >
            {t.bulk.closeConfirm}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
