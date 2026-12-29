// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { RefreshCwIcon, UploadIcon } from "lucide-react"
import { useEffect, useRef, useState } from "react"
import { toast } from "sonner"

import { ReleaseNotesList, UpgradeAttention } from "@/components/release-notes"
import { RegionError } from "@/components/region-error"
import { Badge } from "@/components/reui/badge"
import { ee } from "@/ee-registry"
import { FileDrop } from "@/components/file-drop"
import { StartUpgradeButton, UpgradeProgress } from "@/components/upgrade-panel"
import { canStartUpgrade, upgradeActive, useUpgradeStatus } from "@/hooks/use-upgrade"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { ApiError, api, queryKeys } from "@/lib/api"
import { formatDateTime, formatMiB } from "@/lib/format"
import { t } from "@/lib/strings"

import { SettingRow, SettingsCard } from "./settings-parts"

function OfflineUpload({ disabled }: { disabled: boolean }) {
  const queryClient = useQueryClient()
  const [pkg, setPkg] = useState<File | null>(null)
  const [sig, setSig] = useState<File | null>(null)
  const [progress, setProgress] = useState(0)
  const upload = useMutation({
    mutationFn: () => api.system.uploadUpgradePackage(pkg!, sig!, setProgress),
    onMutate: () => setProgress(0),
    onSuccess: (data) => {
      queryClient.setQueryData(queryKeys.upgrade, data)
      toast.success(t.upgrade.uploadedOk)
      setPkg(null)
      setSig(null)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })
  const busy = disabled || upload.isPending
  return (
    <div className="flex flex-col gap-2">
      <div className="grid gap-3 @md/field-group:grid-cols-2">
        <div className="flex flex-col gap-1.5">
          <label htmlFor="upgrade-pkg" className="text-muted-foreground text-xs">{t.upgrade.choosePackage}</label>
          <FileDrop
            id="upgrade-pkg"
            accept=".gz,.tgz,application/gzip"
            file={pkg}
            onFile={setPkg}
            disabled={busy}
            progress={upload.isPending ? progress : undefined}
            testId="upgrade-pkg-input"
          />
        </div>
        <div className="flex flex-col gap-1.5">
          <label htmlFor="upgrade-sig" className="text-muted-foreground text-xs">{t.upgrade.chooseSignature}</label>
          <FileDrop
            id="upgrade-sig"
            accept=".sig"
            file={sig}
            onFile={setSig}
            disabled={busy}
            testId="upgrade-sig-input"
          />
        </div>
      </div>
      <div className="flex items-center gap-3">
        <Button
          size="sm"
          variant="outline"
          disabled={busy || !pkg || !sig}
          onClick={() => upload.mutate()}
          data-testid="upgrade-upload"
        >
          {upload.isPending ? <Spinner data-icon="inline-start" /> : <UploadIcon data-icon="inline-start" aria-hidden="true" />}
          {upload.isPending ? t.upgrade.uploading(Math.round(progress * 100)) : t.upgrade.upload}
        </Button>
      </div>
    </div>
  )
}

/**
 * Online row without a candidate: checks the vendor site once when the card
 * opens (the server otherwise checks only every 6 hours) and says why there
 * is nothing to install: up to date, checks turned off, or the check failed.
 */
function OnlineCheck() {
  const queryClient = useQueryClient()
  const update = useQuery({ queryKey: queryKeys.update, queryFn: api.system.update })
  const check = useMutation({
    mutationFn: api.system.checkUpdate,
    onSuccess: (res) => {
      queryClient.setQueryData(queryKeys.update, res)
      // A new release shows up as the online candidate of the upgrade status.
      queryClient.invalidateQueries({ queryKey: queryKeys.upgrade })
    },
    // Shown in the row (e.g. 429 right after another check); no toast.
    onError: () => {},
  })
  const enabled = update.data?.enabled
  const autoChecked = useRef(false)
  useEffect(() => {
    if (enabled && !autoChecked.current) {
      autoChecked.current = true
      check.mutate()
    }
  }, [enabled, check])

  const data = update.data
  if (!data || check.isPending) {
    return (
      <span className="text-muted-foreground inline-flex items-center gap-2 text-sm">
        <Spinner aria-hidden="true" />
        {t.upgrade.checking}
      </span>
    )
  }
  if (!data.enabled) {
    return <span className="text-muted-foreground text-sm text-pretty">{t.update.disabled}</span>
  }
  const failure = data.error_code
    ? (t.update.errorCode[data.error_code] ?? data.error)
    : check.error instanceof ApiError && check.error.code !== "rate_limited"
      ? check.error.message
      : null
  return (
    <div className="flex flex-col items-end gap-1.5 text-end">
      <div className="flex items-center gap-2">
        {failure ? (
          <Badge variant="warning-light">{t.upgrade.checkFailed}</Badge>
        ) : (
          <span className="text-muted-foreground text-sm">{t.update.upToDate}</span>
        )}
        <Button size="xs" variant="outline" onClick={() => check.mutate()} data-testid="upgrade-check">
          <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
          {t.update.check}
        </Button>
      </div>
      <span className="text-muted-foreground text-xs text-pretty">
        {failure ?? (data.checked_at ? t.upgrade.checkedAt(formatDateTime(data.checked_at)) : null)}
      </span>
    </div>
  )
}

export function UpgradeCard() {
  const queryClient = useQueryClient()
  const status = useUpgradeStatus(true)
  const update = useQuery({ queryKey: queryKeys.update, queryFn: api.system.update })
  // A finished upgrade is in the history below; its steps stay only on the page that watched it.
  const [watched, setWatched] = useState(false)
  if (!watched && upgradeActive(status.data)) setWatched(true)
  const discard = useMutation({
    mutationFn: api.system.deleteUpgradePackage,
    onSuccess: () => queryClient.invalidateQueries({ queryKey: queryKeys.upgrade }),
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  const s = status.data
  if (!s) {
    return (
      <SettingsCard title={t.upgrade.cardTitle} plain>
        {status.isError ? (
          <RegionError error={status.error} onRetry={() => status.refetch()} />
        ) : (
          <Skeleton className="h-24 w-full" />
        )}
      </SettingsCard>
    )
  }
  if (s.ha && ee.ha) return <ee.ha.HaUpgradeCard latest={s.online?.version} direct={s.online?.direct} />
  if (!s.configured) {
    return <SettingsCard title={t.upgrade.cardTitle} description={t.upgrade.notConfigured} />
  }
  const ready = canStartUpgrade(s)
  const active = upgradeActive(s)
  const onlineNotes = update.data?.latest === s.online?.version ? update.data?.versions : undefined
  const showProgress = active || (!!s.job && (watched || s.job.state === "rollback_failed"))
  return (
    <SettingsCard title={t.upgrade.cardTitle}>
      <SettingRow
        title={t.upgrade.helper}
        description={s.updater?.available ? undefined : t.upgrade.helperMissingHint}
      >
        <div className="flex @md/field-group:justify-end">
          {s.updater?.available ? (
            <Badge variant="success-light">{t.upgrade.helperOk(s.updater.version)}</Badge>
          ) : (
            <Badge variant="warning-light">{t.upgrade.helperMissing}</Badge>
          )}
        </div>
      </SettingRow>
      <SettingRow
        title={t.upgrade.online}
        description={s.online && !s.online.direct ? t.upgrade.notDirect : undefined}
      >
        <div className="flex @md/field-group:justify-end">
          {s.online ? (
            <StartUpgradeButton
              source="online"
              from={s.current}
              version={s.online.version}
              notes={onlineNotes}
              size="sm"
              disabled={!ready || !s.online.direct}
            />
          ) : (
            <OnlineCheck />
          )}
        </div>
      </SettingRow>
      {s.online ? (
        <SettingRow title={t.update.notes} stacked>
          <div className="flex flex-col gap-4">
              <UpgradeAttention versions={onlineNotes} />
              <ReleaseNotesList versions={onlineNotes} className="max-h-96" />
            </div>
          </SettingRow>
        ) : null}
        <SettingRow title={t.upgrade.offline} stacked last={!showProgress}>
          {s.upload ? (
            <div className="flex flex-col gap-4">
            <div className="flex flex-wrap items-center gap-3">
              <span className="text-sm font-medium">
                {t.upgrade.uploaded(s.upload.version, formatMiB(s.upload.size / (1 << 20)))}
              </span>
              <StartUpgradeButton
                source="offline"
                from={s.current}
                version={s.upload.version}
                notes={s.upload.versions}
                size="sm"
                disabled={!ready}
              />
              <Button
                size="sm"
                variant="ghost"
                disabled={active || discard.isPending}
                onClick={() => discard.mutate()}
                aria-label={`${t.upgrade.discard} ${s.upload.version}`}
                data-testid="upgrade-discard"
              >
                {t.upgrade.discard}
              </Button>
            </div>
            <UpgradeAttention versions={s.upload.versions} />
            <ReleaseNotesList versions={s.upload.versions} className="max-h-96" />
          </div>
        ) : (
          <OfflineUpload disabled={!ready} />
        )}
      </SettingRow>
      {showProgress ? (
        <SettingRow title={t.upgrade.progress} stacked last>
          <UpgradeProgress status={s} restarting={status.isError} />
        </SettingRow>
      ) : null}
    </SettingsCard>
  )
}
