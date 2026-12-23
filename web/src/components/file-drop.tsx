// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Drop zone over a native file input, after ReUI c-file-upload-5. The input stays in the page
// (visually hidden), so labels, keyboard use and the browser's own picker keep working.
import { FileIcon, UploadIcon } from "lucide-react"
import { useState } from "react"
import { toast } from "sonner"

import { Progress } from "@/components/ui/progress"
import { Spinner } from "@/components/ui/spinner"
import { formatFileSize } from "@/lib/format"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

/** The input's own rule for `accept`; the browser does not apply it to dropped files. */
export function accepts(accept: string, file: { name: string; type: string }) {
  const name = file.name.toLowerCase()
  return accept
    .split(",")
    .map((rule) => rule.trim().toLowerCase())
    .some((rule) =>
      rule.startsWith(".")
        ? name.endsWith(rule)
        : rule.endsWith("/*")
          ? file.type === "" || file.type.startsWith(rule.slice(0, -1)) // some systems do not know the type
          : file.type === rule
    )
}

export function FileDrop({
  id,
  accept,
  file,
  onFile,
  progress,
  pending,
  disabled,
  invalid,
  describedBy,
  testId,
  className,
}: {
  id: string
  accept: string
  /** The chosen file; only a name when it was read or uploaded before. */
  file: { name: string; size?: number } | null
  onFile: (file: File) => void
  /** 0–1 while uploading. */
  progress?: number
  pending?: boolean
  disabled?: boolean
  invalid?: boolean
  describedBy?: string
  testId?: string
  className?: string
}) {
  const [over, setOver] = useState(false)
  const off = disabled || pending || progress !== undefined
  function take(next: File | undefined) {
    if (!next) return
    if (accepts(accept, next)) onFile(next)
    else toast.error(t.common.fileType(accept.split(",").filter((rule) => rule.startsWith(".")).join(" ")))
  }
  return (
    <div
      className={cn(
        "border-input hover:bg-muted/40 has-focus-visible:border-ring has-focus-visible:ring-ring/50 relative flex min-h-12 w-full items-center gap-3 rounded-lg border border-dashed px-3 py-2 text-sm transition-colors has-focus-visible:ring-3",
        over && "border-ring bg-muted/60",
        invalid && "border-destructive",
        off && "opacity-60",
        className
      )}
      onDragOver={(e) => {
        e.preventDefault()
        if (!off) setOver(true)
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setOver(false)
      }}
      onDrop={(e) => {
        e.preventDefault()
        setOver(false)
        if (!off) take(e.dataTransfer.files[0])
      }}
    >
      {pending || progress !== undefined ? (
        <Spinner className="size-4 shrink-0" />
      ) : file ? (
        <FileIcon aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
      ) : (
        <UploadIcon aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />
      )}
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <div className="flex items-center gap-2" aria-live="polite">
          <span className={cn("truncate", !file && "text-muted-foreground")}>{file ? file.name : t.common.dropFile}</span>
          {file?.size !== undefined ? (
            <span className="text-muted-foreground shrink-0 text-xs tabular-nums">{formatFileSize(file.size)}</span>
          ) : null}
        </div>
        {progress !== undefined ? <Progress value={progress * 100} aria-label={file?.name ?? t.common.dropFile} /> : null}
      </div>
      <input
        id={id}
        type="file"
        accept={accept}
        disabled={off}
        aria-invalid={invalid || undefined}
        aria-describedby={describedBy}
        data-testid={testId}
        // Over the whole zone, so a click anywhere opens the picker.
        className="absolute inset-0 cursor-pointer opacity-0 file:cursor-pointer disabled:pointer-events-none"
        // So that a corrected file with the same name can be picked again.
        onClick={(e) => {
          e.currentTarget.value = ""
        }}
        onChange={(e) => take(e.target.files?.[0])}
      />
    </div>
  )
}
