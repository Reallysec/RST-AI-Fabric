// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { DownloadIcon, RotateCcwIcon, TriangleAlertIcon } from "lucide-react"
import { useState, type ReactNode } from "react"
import { toast } from "sonner"

import { RegionError } from "@/components/region-error"
import { Alert, AlertDescription } from "@/components/reui/alert"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Separator } from "@/components/ui/separator"
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, queryKeys, type Batch, type BatchDetail, type BatchFile } from "@/lib/api"
import { formatCost, formatDateTime, formatNumber } from "@/lib/format"
import { projectName, t } from "@/lib/strings"

import { Fact, KeyLink } from "../detail/detail-parts"
import { batchErrorText, batchProgressText, keyOptions, SelectField, useBatchKeys } from "./batch-fields"
import { BatchStatusBadge, isActive } from "./batch-status"

function Group({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-3">
      <h3 className="text-sm font-medium">{title}</h3>
      {children}
    </section>
  )
}

function Download({ batch, file, primary }: { batch: BatchDetail; file: BatchFile; primary?: boolean }) {
  if (!batch.files[file]) return null
  return (
    <Button
      size="sm"
      variant={primary ? "default" : "outline"}
      nativeButton={false}
      data-testid={`batch-download-${file}`}
      render={<a href={api.batches.downloadUrl(batch.id, file)} download />}
    >
      <DownloadIcon data-icon="inline-start" aria-hidden="true" />
      {t.batches.detail.download[file]}
    </Button>
  )
}

function RetryDialog({
  batch,
  open,
  onOpenChange,
  onCreated,
}: {
  batch: BatchDetail
  open: boolean
  onOpenChange: (open: boolean) => void
  onCreated: (batch: Batch) => void
}) {
  const queryClient = useQueryClient()
  const { keys, isPending } = useBatchKeys(open)
  const [picked, setPicked] = useState("")
  const usable = keys.filter((k) => k.project_id === batch.project_id)
  // The old key, as long as it can still be used.
  const keyId =
    [picked, batch.key_id].find((id) => usable.some((k) => k.id === id)) ?? (usable.length === 1 ? usable[0].id : "")
  const retry = useMutation({
    mutationFn: () => api.batches.retry(batch.id, keyId),
    onSuccess: ({ batch: created }) => {
      void queryClient.invalidateQueries({ queryKey: ["batches"] })
      toast.success(t.batches.detail.retried)
      onOpenChange(false)
      onCreated(created)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent data-testid="batch-retry-dialog">
        <DialogHeader>
          <DialogTitle>{t.batches.detail.retryTitle(formatNumber(batch.failed))}</DialogTitle>
        </DialogHeader>
        <SelectField
          id="batch-retry-key"
          label={t.batches.columns.key}
          value={keyId}
          options={keyOptions(usable)}
          onChange={setPicked}
          error={!isPending && usable.length === 0 ? t.batches.create.noKey : null}
        />
        <DialogFooter>
          <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
            {t.common.cancel}
          </Button>
          <Button
            type="button"
            disabled={!keyId || retry.isPending}
            data-testid="batch-retry-confirm"
            onClick={() => retry.mutate()}
          >
            {retry.isPending ? <Spinner data-icon="inline-start" /> : null}
            {t.batches.detail.retryConfirm}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function Content({ batch, windowStart, onOpen }: { batch: BatchDetail; windowStart: string; onOpen: (id: string) => void }) {
  const [retrying, setRetrying] = useState(false)
  const progress = batchProgressText(batch, windowStart)
  const late =
    batch.eta_seconds !== null && Date.now() + batch.eta_seconds * 1000 > new Date(batch.expires_at).getTime()
  const endedAt = batch.completed_at ?? batch.failed_at ?? batch.expired_at ?? batch.cancelled_at
  const ended = !isActive(batch.status)
  const linkTo = (id: string) => (
    <Button
      type="button"
      variant="link"
      className="h-auto max-w-full justify-start p-0 font-mono text-xs"
      onClick={() => onOpen(id)}
    >
      <span className="truncate">{id}</span>
    </Button>
  )
  return (
    <>
      {progress ? (
        <Alert variant={batch.waiting || late ? "warning" : "info"} data-testid="batch-progress-note">
          <AlertDescription>
            {late ? `${progress} ${t.batches.detail.late(formatDateTime(batch.expires_at))}` : progress}
          </AlertDescription>
        </Alert>
      ) : null}
      {batch.errors.length > 0 ? (
        <Alert variant="destructive">
          <TriangleAlertIcon aria-hidden="true" />
          <AlertDescription>
            <ul className="max-h-48 overflow-y-auto break-words">
              {batch.errors.map((e, i) => (
                <li key={i}>{batchErrorText(e)}</li>
              ))}
            </ul>
          </AlertDescription>
        </Alert>
      ) : null}

      <dl className="grid grid-cols-2 gap-4 tabular-nums sm:grid-cols-3">
        <Fact label={t.batches.detail.total}>{formatNumber(batch.total)}</Fact>
        <Fact label={t.batches.detail.completed}>{formatNumber(batch.completed)}</Fact>
        <Fact label={t.batches.detail.failed}>{formatNumber(batch.failed)}</Fact>
        <Fact label={t.usage.columns.prompt}>{formatNumber(batch.prompt_tokens)}</Fact>
        <Fact label={t.usage.columns.completion}>{formatNumber(batch.completion_tokens)}</Fact>
        <Fact label={t.logs.columns.cost}>{formatCost(batch.cost)}</Fact>
      </dl>

      {batch.can_download && ended && batch.total > 0 ? (
        <>
          <Separator />
          <Group title={t.batches.detail.results}>
            {batch.files.csv || batch.files.output || batch.files.errors ? (
              <div className="flex flex-wrap gap-2">
                <Download batch={batch} file="csv" primary />
                <Download batch={batch} file="output" />
                <Download batch={batch} file="errors" />
                {batch.can_retry ? (
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    data-testid="batch-retry"
                    onClick={() => setRetrying(true)}
                  >
                    <RotateCcwIcon data-icon="inline-start" aria-hidden="true" />
                    {t.batches.detail.retry}
                  </Button>
                ) : null}
              </div>
            ) : null}
            {!batch.files.csv && (batch.files.output || batch.files.errors) ? (
              <p className="text-sm" data-testid="batch-file-deleted">
                {t.batches.detail.fileDeleted}
              </p>
            ) : null}
            <p className="text-muted-foreground text-xs">
              {batch.results_expire_at
                ? t.batches.detail.keptUntil(formatDateTime(batch.results_expire_at))
                : t.batches.detail.gone}
            </p>
          </Group>
        </>
      ) : null}

      <Separator />
      <dl className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Fact label={t.batches.columns.project}>{projectName(batch.project_id, batch.project_name) || "-"}</Fact>
        <Fact label={t.batches.columns.key}>
          <KeyLink keyId={batch.key_id} name={batch.key_name} />
        </Fact>
        <Fact label={t.batches.columns.endpoint}>
          <span className="font-mono text-xs">{batch.endpoint}</span>
        </Fact>
        <Fact label={t.batches.detail.id}>
          <span className="font-mono text-xs break-all">{batch.id}</span>
        </Fact>
        {endedAt ? (
          <Fact label={t.batches.detail.ended}>{formatDateTime(endedAt)}</Fact>
        ) : (
          <Fact label={t.batches.detail.deadline}>{formatDateTime(batch.expires_at)}</Fact>
        )}
        {batch.retry_of ? <Fact label={t.batches.detail.retryOf}>{linkTo(batch.retry_of)}</Fact> : null}
        {batch.retried_by ? <Fact label={t.batches.detail.retriedBy}>{linkTo(batch.retried_by)}</Fact> : null}
      </dl>

      <RetryDialog batch={batch} open={retrying} onOpenChange={setRetrying} onCreated={(b) => onOpen(b.id)} />
    </>
  )
}

/** Progress, results and origin of one batch. */
export function BatchDetailSheet({
  batchId,
  open,
  windowStart,
  onClose,
  onOpen,
}: {
  /** Kept after close so the sheet does not empty while it slides out. */
  batchId: string
  open: boolean
  windowStart: string
  onClose: () => void
  /** Shows another batch, e.g. the one that ran the failed requests again. */
  onOpen: (id: string) => void
}) {
  const detail = useQuery({
    queryKey: queryKeys.batch(batchId),
    queryFn: () => api.batches.get(batchId),
    enabled: open && batchId !== "",
    refetchInterval: (q) => (q.state.data && isActive(q.state.data.batch.status) ? 5000 : false),
  })
  const batch = detail.data?.batch
  return (
    <Sheet open={open} onOpenChange={(open) => !open && onClose()}>
      <SheetContent className="w-full gap-0 sm:max-w-2xl" data-testid="batch-detail">
        <SheetHeader>
          <SheetTitle className="break-all">{batch?.input_filename || t.batches.detail.title}</SheetTitle>
          <SheetDescription>{formatDateTime(batch?.created_at)}</SheetDescription>
          {batch ? (
            <div className="pt-1">
              <BatchStatusBadge status={batch.status} />
            </div>
          ) : null}
        </SheetHeader>
        <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-4 pb-6">
          {detail.isError ? (
            <RegionError error={detail.error} onRetry={() => void detail.refetch()} />
          ) : batch ? (
            <Content key={batch.id} batch={batch} windowStart={windowStart} onOpen={onOpen} />
          ) : (
            <Skeleton className="h-40 w-full" />
          )}
        </div>
      </SheetContent>
    </Sheet>
  )
}
