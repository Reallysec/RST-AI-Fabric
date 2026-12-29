// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useRef, useState } from "react"
import { toast } from "sonner"

import { ReleaseNotesList } from "@/components/release-notes"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Spinner } from "@/components/ui/spinner"
import { useUpgradeHistory } from "@/hooks/use-upgrade"
import { api, queryKeys } from "@/lib/api"
import { t } from "@/lib/strings"

/**
 * What changed, on an administrator's first visit after an upgrade. Closing it
 * hides it until the next visit; "知道了" ends it for every administrator.
 */
export function UpdatedDialog() {
  const queryClient = useQueryClient()
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const history = useUpgradeHistory(me.data?.user.role === "admin")
  const [closed, setClosed] = useState<string | null>(null)
  const confirm = useRef<HTMLButtonElement>(null)
  const notice = history.data?.notice
  const ack = useMutation({
    mutationFn: (version: string) => api.system.ackUpgrade(version),
    onSuccess: (_, version) => {
      setClosed(version)
      void queryClient.invalidateQueries({ queryKey: queryKeys.upgradeHistory })
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })
  if (!notice) return null
  return (
    <Dialog open={closed !== notice.to} onOpenChange={(open) => setClosed(open ? null : notice.to)}>
      <DialogContent className="sm:max-w-lg" initialFocus={confirm} data-testid="updated-dialog">
        <DialogHeader>
          <DialogTitle>{t.update.updatedTitle(notice.from, notice.to)}</DialogTitle>
        </DialogHeader>
        <ReleaseNotesList versions={notice.versions} withAttention className="max-h-[50vh]" />
        <DialogFooter>
          <Button ref={confirm} disabled={ack.isPending} onClick={() => ack.mutate(notice.to)}>
            {ack.isPending ? <Spinner data-icon="inline-start" /> : null}
            {t.update.gotIt}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
