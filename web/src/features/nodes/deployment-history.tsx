// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useState } from "react"
import { toast } from "sonner"

import { RegionError } from "@/components/region-error"
import { Badge } from "@/components/reui/badge"
import {
  Timeline,
  TimelineContent,
  TimelineDate,
  TimelineHeader,
  TimelineIndicator,
  TimelineItem,
  TimelineSeparator,
  TimelineTitle,
} from "@/components/reui/timeline"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Sheet, SheetContent, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { api, queryKeys, type Deployment, type DeploymentConfig, type DeploymentRevision } from "@/lib/api"
import { formatDateTime } from "@/lib/format"
import { t } from "@/lib/strings"

import { configChanges } from "./deployment-diff"

/** Field by field, the old lines (−) and the new ones (+). */
export function ConfigChanges({ before, after }: { before: DeploymentConfig | null; after: DeploymentConfig }) {
  const labels = {
    engine: t.deployments.form.engine,
    image: t.deployments.form.image,
    model: t.deployments.form.model,
    served: t.deployments.form.served,
    port: t.deployments.form.port,
    gpus: t.deployments.form.gpus,
    healthPath: t.deployments.form.healthPath,
    loras: t.deployments.form.loras,
    args: t.deployments.form.args,
    env: t.deployments.form.env,
  }
  return (
    <dl className="grid gap-x-3 gap-y-2 text-xs sm:grid-cols-[6rem_minmax(0,1fr)]">
      {configChanges(before, after).map((c) => (
        <div key={c.field} className="contents">
          <dt className="text-muted-foreground">{labels[c.field]}</dt>
          <dd className="text-foreground flex min-w-0 flex-col gap-0.5 font-mono break-all">
            {c.removed.map((l) => (
              <del key={l} className="text-muted-foreground no-underline">
                − {l}
              </del>
            ))}
            {c.added.map((l) => (
              <ins key={l} className="no-underline">
                {before ? "+ " : ""}
                {l}
              </ins>
            ))}
          </dd>
        </div>
      ))}
    </dl>
  )
}

export function HistorySheet({ deployment, onClose }: { deployment: Deployment | null; onClose: () => void }) {
  const queryClient = useQueryClient()
  const [restoring, setRestoring] = useState<DeploymentRevision | null>(null)
  const id = deployment?.id ?? ""
  const revisions = useQuery({
    queryKey: queryKeys.deploymentRevisions(id),
    queryFn: () => api.deployments.revisions(id),
    enabled: deployment !== null,
  })
  const items = revisions.data?.items ?? []
  const restore = useMutation({
    mutationFn: (number: number) => api.deployments.restore(id, number),
    onSuccess: ({ missing_env }, number) => {
      void queryClient.invalidateQueries({ queryKey: queryKeys.deployments })
      setRestoring(null)
      if (missing_env.length > 0)
        toast.warning(t.deployments.history.restored(number), { description: t.deployments.missingEnv(missing_env.join(", ")) })
      else toast.success(t.deployments.history.restored(number))
    },
    onError: (error) => {
      setRestoring(null)
      toast.error(t.common.requestFailed, { description: error.message })
    },
  })

  return (
    <Sheet open={deployment !== null} onOpenChange={(open) => !open && onClose()}>
      <SheetContent className="w-full gap-0 sm:max-w-xl" data-testid="deployment-history">
        <SheetHeader>
          <SheetTitle>{deployment ? t.deployments.history.title(deployment.name) : ""}</SheetTitle>
        </SheetHeader>
        <div className="min-h-0 flex-1 overflow-y-auto px-4 py-2">
          {revisions.isError ? (
            <RegionError error={revisions.error} onRetry={() => revisions.refetch()} />
          ) : revisions.isPending ? (
            <div className="flex flex-col gap-4">
              <Skeleton className="h-16 w-full" />
              <Skeleton className="h-16 w-full" />
            </div>
          ) : items.length === 0 ? (
            <p className="text-muted-foreground text-sm">{t.deployments.history.empty}</p>
          ) : (
            <Timeline value={1}>
              {items.map((r, i) => (
                <TimelineItem key={r.number} step={i + 1} data-testid="deployment-revision">
                  <TimelineHeader>
                    <TimelineSeparator />
                    <div className="flex items-center justify-between gap-2">
                      <TimelineTitle className="flex items-center gap-2">
                        {t.deployments.history.version(r.number)}
                        {i === 0 ? <Badge variant="success-light">{t.deployments.history.current}</Badge> : null}
                      </TimelineTitle>
                      {i > 0 ? (
                        <Button type="button" size="sm" variant="outline" data-testid="restore-revision" onClick={() => setRestoring(r)}>
                          {t.deployments.history.restore}
                        </Button>
                      ) : null}
                    </div>
                    <TimelineDate>
                      {[formatDateTime(r.created_at), r.changed_by, r.restored_from ? t.deployments.history.from(r.restored_from) : ""]
                        .filter(Boolean)
                        .join(" · ")}
                    </TimelineDate>
                    <TimelineIndicator />
                  </TimelineHeader>
                  <TimelineContent>
                    <ConfigChanges before={items[i + 1]?.spec ?? null} after={r.spec} />
                  </TimelineContent>
                </TimelineItem>
              ))}
            </Timeline>
          )}
        </div>
      </SheetContent>
      <AlertDialog open={restoring !== null} onOpenChange={(open) => !open && setRestoring(null)}>
        <AlertDialogContent data-testid="confirm-dialog" className="sm:max-w-lg">
          <AlertDialogHeader>
            <AlertDialogTitle>{restoring ? t.deployments.history.restoreTitle(restoring.number) : ""}</AlertDialogTitle>
            <AlertDialogDescription>{t.deployments.history.restoreDescription}</AlertDialogDescription>
          </AlertDialogHeader>
          {restoring && items[0] ? (
            <div className="max-h-[50vh] overflow-y-auto">
              <ConfigChanges before={items[0].spec} after={restoring.spec} />
            </div>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={restore.isPending}>{t.common.cancel}</AlertDialogCancel>
            <AlertDialogAction
              data-testid="confirm-action"
              disabled={restore.isPending}
              onClick={() => restoring && restore.mutate(restoring.number)}
            >
              {restore.isPending ? <Spinner data-icon="inline-start" /> : null}
              {t.deployments.history.restore}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Sheet>
  )
}
