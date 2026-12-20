// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { DownloadIcon, RefreshCwIcon } from "lucide-react"
import { toast } from "sonner"

import { RegionError } from "@/components/region-error"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, queryKeys, type ModelCatalog } from "@/lib/api"
import { t } from "@/lib/strings"

/** 20261211 → "2026-12-11". */
const revisionDate = (r: number) => String(r).replace(/^(\d{4})(\d{2})(\d{2})$/, "$1-$2-$3")

/** Where the models offered for new deployments come from. */
export function ModelCatalogDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const queryClient = useQueryClient()
  const catalog = useQuery({ queryKey: queryKeys.modelCatalog, queryFn: api.modelCatalog.get, enabled: open })
  const change = useMutation({
    mutationFn: async ({ run }: { run: () => Promise<ModelCatalog>; done: string }) => run(),
    onSuccess: (result, { done }) => {
      queryClient.setQueryData(queryKeys.modelCatalog, result)
      toast.success(done)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  async function upload(file: File) {
    let parsed: unknown
    try {
      parsed = JSON.parse(await file.text())
    } catch {
      toast.error(t.deployments.modelCatalog.notJson)
      return
    }
    change.mutate({ run: () => api.modelCatalog.setCustom(parsed), done: t.deployments.modelCatalog.uploaded })
  }

  const c = catalog.data
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md" data-testid="model-catalog">
        <DialogHeader>
          <DialogTitle>{t.deployments.modelCatalog.title}</DialogTitle>
        </DialogHeader>
        {catalog.isError ? (
          <RegionError error={catalog.error} onRetry={() => catalog.refetch()} />
        ) : c ? (
          <div className="flex flex-col gap-5">
            <dl className="grid grid-cols-3 gap-3 text-sm">
              {[
                [t.deployments.modelCatalog.revision, revisionDate(c.revision)],
                [t.deployments.modelCatalog.models, c.models.length],
                [t.deployments.modelCatalog.custom, c.custom],
              ].map(([label, value]) => (
                <div key={label} className="flex flex-col gap-0.5">
                  <dt className="text-muted-foreground text-xs">{label}</dt>
                  <dd className="font-medium tabular-nums">{value}</dd>
                </div>
              ))}
            </dl>
            <Field className="gap-2">
              <FieldLabel htmlFor="catalog-file">{t.deployments.modelCatalog.upload}</FieldLabel>
              <Input
                id="catalog-file"
                type="file"
                accept=".json"
                disabled={change.isPending}
                data-testid="catalog-file"
                onChange={(e) => {
                  const file = e.target.files?.[0]
                  e.target.value = "" // the same file can be picked again after a correction
                  if (file) void upload(file)
                }}
              />
              <FieldDescription className="text-xs">{t.deployments.modelCatalog.uploadHint}</FieldDescription>
            </Field>
          </div>
        ) : (
          <Skeleton className="h-28 w-full" />
        )}
        <DialogFooter>
          {c && c.custom > 0 ? (
            <Button
              type="button"
              variant="ghost"
              className="sm:me-auto"
              disabled={change.isPending}
              onClick={() => change.mutate({ run: api.modelCatalog.clearCustom, done: t.deployments.modelCatalog.uploaded })}
            >
              {t.deployments.modelCatalog.clear}
            </Button>
          ) : null}
          <Button variant="outline" nativeButton={false} render={<a href={api.modelCatalog.downloadUrl} download="models.json" />}>
            <DownloadIcon data-icon="inline-start" aria-hidden="true" />
            {t.deployments.modelCatalog.download}
          </Button>
          {c?.online ? (
            <Button
              type="button"
              disabled={change.isPending}
              onClick={() => change.mutate({ run: api.modelCatalog.refresh, done: t.deployments.modelCatalog.refreshed })}
            >
              {change.isPending ? <Spinner data-icon="inline-start" /> : <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />}
              {t.deployments.modelCatalog.refresh}
            </Button>
          ) : null}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
