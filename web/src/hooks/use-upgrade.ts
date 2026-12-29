// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// One-click upgrade state for admins (see components/upgrade-panel.tsx).
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { api, ApiError, queryKeys, type UpgradeStatus } from "@/lib/api"
import { t } from "@/lib/strings"

/** Badge colors of the job states. */
export const STATE_VARIANT = {
  running: "info-light",
  succeeded: "success-light",
  failed: "destructive-light",
  rolled_back: "warning-light",
  rollback_failed: "destructive-light",
  interrupted: "warning-light",
} as const

/** Server version when this page first saw the upgrade status. */
let pageVersion: string | undefined

/** Whether this page was loaded from an older server than the one now running. */
export function pageIsStale(current: string) {
  return pageVersion !== undefined && pageVersion !== current
}

/** True while a request waits for the updater or a job runs. */
export function upgradeActive(s: UpgradeStatus | undefined) {
  return !!s && (s.pending || s.job?.state === "running")
}

/** Upgrade status for admins; polls every 2s while an upgrade runs. */
export function useUpgradeStatus(enabled: boolean) {
  const query = useQuery({
    queryKey: queryKeys.upgrade,
    queryFn: api.system.upgrade,
    enabled,
    refetchInterval: (query) => (upgradeActive(query.state.data) ? 2000 : 30_000),
    // The gateway restarts mid-upgrade: keep the last status and keep polling.
    retry: false,
  })
  if (query.data) pageVersion ??= query.data.current
  return query
}

/** The last upgrades and the notice about one nobody has confirmed (admins). */
export function useUpgradeHistory(enabled: boolean) {
  return useQuery({
    queryKey: queryKeys.upgradeHistory,
    queryFn: api.system.upgradeHistory,
    enabled,
    staleTime: 60_000,
    // The helper reports the result a few seconds after the new version started.
    refetchInterval: (query) => (query.state.data?.items[0]?.state === "running" ? 5000 : false),
  })
}

/** Whether the start button may be offered. */
export function canStartUpgrade(s: UpgradeStatus | undefined) {
  return !!s && s.configured && !!s.updater?.available && !upgradeActive(s)
}

export function useStartUpgrade(onStarted?: () => void) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ source, version }: { source: "online" | "offline"; version: string }) =>
      api.system.startUpgrade(source, version),
    onSuccess: (data) => {
      queryClient.setQueryData(queryKeys.upgrade, data)
      void queryClient.invalidateQueries({ queryKey: queryKeys.upgradeHistory })
      toast.success(t.upgrade.started)
      onStarted?.()
    },
    onError: (error) => {
      // A newer release came out since the last check: the server refreshed
      // it, so reload the version card to show the new version and notes.
      if (error instanceof ApiError && error.code === "update_changed") {
        void queryClient.invalidateQueries({ queryKey: queryKeys.update })
        void queryClient.invalidateQueries({ queryKey: queryKeys.upgrade })
      }
      toast.error(t.common.requestFailed, { description: error.message })
    },
  })
}
