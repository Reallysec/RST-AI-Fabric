// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// New-version notice for admins: a dismissible banner, a badge for the
// settings "版本" row, and a sheet with release notes, the download link and a
// manual check. Non-admins never query /api/system/update and see nothing.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ArrowUpCircleIcon, DownloadIcon, RefreshCwIcon } from "lucide-react"
import { useState } from "react"
import { toast } from "sonner"

import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/reui/alert"
import { Badge } from "@/components/reui/badge"
import { Button } from "@/components/ui/button"
import {
  Sheet,
  SheetContent,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { Spinner } from "@/components/ui/spinner"
import { StartUpgradeButton, UpgradeProgress } from "@/components/upgrade-panel"
import { canStartUpgrade, upgradeActive, useUpgradeStatus } from "@/hooks/use-upgrade"
import { api, queryKeys, type UpdateStatus, type UpgradeStatus } from "@/lib/api"
import { formatDateTime } from "@/lib/format"
import { t } from "@/lib/strings"

const DISMISS_KEY = "rst-fabric.update-dismissed"

function readDismissed(): string | null {
  try {
    return window.localStorage.getItem(DISMISS_KEY)
  } catch {
    return null
  }
}

function writeDismissed(version: string) {
  try {
    window.localStorage.setItem(DISMISS_KEY, version)
  } catch {
    // Private mode / blocked storage: the banner just comes back next load.
  }
}

/** Update status for admins (disabled for everyone else). */
function useUpdateStatus() {
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const isAdmin = me.data?.user.role === "admin"
  const update = useQuery({
    queryKey: queryKeys.update,
    queryFn: api.system.update,
    enabled: isAdmin,
    staleTime: 5 * 60_000,
    refetchInterval: 30 * 60_000,
  })
  return { isAdmin, update }
}

/** Banner on the overview page while a newer release is available. */
export function UpdateNotice() {
  const { isAdmin, update } = useUpdateStatus()
  const [dismissed, setDismissed] = useState(readDismissed)
  const [open, setOpen] = useState(false)
  const data = update.data
  if (!isAdmin || !data?.update_available || !data.latest || dismissed === data.latest) return null
  const latest = data.latest
  return (
    <>
      <Alert variant="info">
        <ArrowUpCircleIcon aria-hidden="true" />
        <AlertTitle>{t.update.available(latest)}</AlertTitle>
        <AlertDescription>{t.update.availableDescription(data.current)}</AlertDescription>
        <AlertAction className="flex gap-2">
          <Button
            size="sm"
            variant="ghost"
            onClick={() => {
              writeDismissed(latest)
              setDismissed(latest)
            }}
          >
            {t.update.dismiss}
          </Button>
          <Button size="sm" variant="outline" onClick={() => setOpen(true)}>
            {t.update.view}
          </Button>
        </AlertAction>
      </Alert>
      <UpdateSheet open={open} onOpenChange={setOpen} />
    </>
  )
}

/** Badge + "查看更新" for the settings 版本 row (admins only). */
export function UpdateVersionActions() {
  const { isAdmin, update } = useUpdateStatus()
  const [open, setOpen] = useState(false)
  if (!isAdmin) return null
  return (
    <>
      {update.data?.update_available ? <Badge variant="info-light">{t.update.badge}</Badge> : null}
      <Button size="xs" variant="outline" onClick={() => setOpen(true)}>
        {t.update.view}
      </Button>
      <UpdateSheet open={open} onOpenChange={setOpen} />
    </>
  )
}

function Fact({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex items-baseline justify-between gap-4 text-sm">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="text-end font-medium tabular-nums">{children}</dd>
    </div>
  )
}

function UpdateBody({ data, upgrade }: { data: UpdateStatus; upgrade?: UpgradeStatus }) {
  const oneClick =
    data.update_available && data.direct_upgrade && !!data.latest && upgrade?.online?.version === data.latest
      ? canStartUpgrade(upgrade)
      : false
  if (!data.enabled) {
    return (
      <Alert variant="default">
        <AlertDescription>{t.update.disabled}</AlertDescription>
      </Alert>
    )
  }
  return (
    <div className="flex flex-col gap-5">
      <dl className="flex flex-col gap-2">
        <Fact label={t.update.current}>{data.current}</Fact>
        <Fact label={t.update.latest}>
          {data.latest ? (
            <span className="inline-flex items-center gap-2">
              {data.update_available ? <Badge variant="info-light">{t.update.badge}</Badge> : null}
              {data.latest}
            </span>
          ) : (
            "-"
          )}
        </Fact>
        {data.published_at ? <Fact label={t.update.publishedAt}>{formatDateTime(data.published_at)}</Fact> : null}
        <Fact label={t.update.checkedAt}>{data.checked_at ? formatDateTime(data.checked_at) : t.update.never}</Fact>
      </dl>

      {data.error ? (
        <Alert variant="warning">
          <AlertTitle>{t.update.lastError}</AlertTitle>
          <AlertDescription>
            <p>{data.error_code ? t.update.errorCode[data.error_code] : null}</p>
            <p className="font-mono text-xs break-all">{data.error}</p>
          </AlertDescription>
        </Alert>
      ) : null}

      {data.latest && !data.update_available && !data.error ? (
        <p className="text-muted-foreground text-sm">{t.update.upToDate}</p>
      ) : null}

      {data.update_available ? (
        <>
          {!data.direct_upgrade && data.min_upgrade_from ? (
            <Alert variant="warning">
              <AlertDescription>{t.update.minUpgrade(data.min_upgrade_from)}</AlertDescription>
            </Alert>
          ) : null}
          <section className="flex flex-col gap-2">
            <h3 className="text-sm font-medium">{t.update.notes}</h3>
            {/* Plain text on purpose: notes come from the (signed) manifest, never rendered as HTML. */}
            <div className="bg-muted/50 text-muted-foreground max-h-80 overflow-y-auto rounded-md p-3 text-sm whitespace-pre-wrap">
              {data.notes || t.update.noNotes}
            </div>
          </section>
          {oneClick && data.latest ? (
            <section className="flex flex-col gap-2">
              <StartUpgradeButton source="online" version={data.latest} />
            </section>
          ) : null}
          {data.download_url ? (
            <section className="flex flex-col gap-2">
              <Button
                className="w-fit"
                variant={oneClick ? "outline" : "default"}
                nativeButton={false}
                render={<a href={data.download_url} target="_blank" rel="noopener noreferrer" />}
              >
                <DownloadIcon data-icon="inline-start" aria-hidden="true" />
                {t.update.download}
              </Button>
              <p className="text-muted-foreground text-xs">{t.update.downloadHint}</p>
            </section>
          ) : (
            <p className="text-muted-foreground text-sm">{t.update.noDownload}</p>
          )}
        </>
      ) : null}
    </div>
  )
}

export function UpdateSheet({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const queryClient = useQueryClient()
  const { isAdmin, update } = useUpdateStatus()
  const upgrade = useUpgradeStatus(isAdmin && open)
  const check = useMutation({
    mutationFn: api.system.checkUpdate,
    onSuccess: (res) => {
      queryClient.setQueryData(queryKeys.update, res)
      toast.success(res.update_available && res.latest ? t.update.available(res.latest) : t.update.checked)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })
  const data = update.data
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="w-full gap-0 sm:max-w-md">
        <SheetHeader>
          <SheetTitle>{t.update.sheetTitle}</SheetTitle>
        </SheetHeader>
        <div className="min-h-0 flex-1 overflow-y-auto px-4 py-2">
          {upgrade.data && upgradeActive(upgrade.data) ? (
            <section className="mb-5 flex flex-col gap-3 border-b pb-5">
              <h3 className="text-sm font-medium">{t.upgrade.progress}</h3>
              <UpgradeProgress status={upgrade.data} restarting={upgrade.isError} />
            </section>
          ) : null}
          {data ? <UpdateBody data={data} upgrade={upgrade.data} /> : <Spinner />}
        </div>
        <SheetFooter className="flex-row justify-end gap-2 border-t">
          <Button
            variant="outline"
            disabled={!data?.enabled || check.isPending}
            onClick={() => check.mutate()}
          >
            {check.isPending ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
            )}
            {t.update.check}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
