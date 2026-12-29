// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// One-click upgrade (admins): status polling, the step timeline and the
// confirm-and-start action. The host updater does the work; the gateway
// restarts during the "switch" step, so failed polls are expected then.
import { CheckIcon, MinusIcon, RotateCwIcon, XIcon } from "lucide-react"
import { useState } from "react"

import { UpgradeAttention } from "@/components/release-notes"
import { Alert, AlertDescription, AlertTitle } from "@/components/reui/alert"
import { Badge } from "@/components/reui/badge"
import {
  Timeline,
  TimelineContent,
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
import { Spinner } from "@/components/ui/spinner"
import { pageIsStale, STATE_VARIANT, useStartUpgrade } from "@/hooks/use-upgrade"
import type { ReleaseNotes, UpgradeJob, UpgradeStatus } from "@/lib/api"
import { formatDateTime } from "@/lib/format"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

/** "升级到 x" with a confirmation dialog that repeats what to read first. */
export function StartUpgradeButton({
  source,
  from,
  version,
  notes,
  disabled,
  size = "default",
}: {
  source: "online" | "offline"
  from: string
  version: string
  notes?: ReleaseNotes[]
  disabled?: boolean
  size?: "default" | "sm"
}) {
  const [open, setOpen] = useState(false)
  const start = useStartUpgrade(() => setOpen(false))
  return (
    <>
      <Button size={size} disabled={disabled || start.isPending} onClick={() => setOpen(true)}>
        {t.upgrade.upgradeTo(version)}
      </Button>
      <AlertDialog open={open} onOpenChange={setOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t.upgrade.confirmTitle(from, version)}</AlertDialogTitle>
            <AlertDialogDescription>{t.upgrade.confirmDescription}</AlertDialogDescription>
          </AlertDialogHeader>
          <UpgradeAttention versions={notes} className="max-h-60 overflow-y-auto" />
          <AlertDialogFooter>
            <AlertDialogCancel disabled={start.isPending}>{t.common.cancel}</AlertDialogCancel>
            <AlertDialogAction disabled={start.isPending} onClick={() => start.mutate({ source, version })}>
              {start.isPending ? <Spinner data-icon="inline-start" /> : null}
              {t.upgrade.confirm}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}

function StepIndicator({ state }: { state: UpgradeJob["steps"][number]["state"] }) {
  return (
    <TimelineIndicator
      className={cn(
        "flex items-center justify-center",
        state === "done" && "border-primary bg-primary text-primary-foreground",
        state === "failed" && "border-destructive bg-destructive text-white",
        state === "running" && "border-primary bg-background",
        state === "skipped" && "text-muted-foreground"
      )}
    >
      {state === "done" ? <CheckIcon className="size-2.5" strokeWidth={3} /> : null}
      {state === "failed" ? <XIcon className="size-2.5" strokeWidth={3} /> : null}
      {state === "running" ? <Spinner className="text-primary size-3" /> : null}
      {state === "skipped" ? <MinusIcon className="size-2.5" strokeWidth={3} /> : null}
    </TimelineIndicator>
  )
}

function jobHint(job: UpgradeJob) {
  switch (job.state) {
    case "succeeded":
      return t.upgrade.stateHint.succeeded(job.to)
    case "failed":
      return t.upgrade.stateHint.failed
    case "rolled_back":
      return t.upgrade.stateHint.rolled_back(job.from)
    case "rollback_failed":
      return t.upgrade.stateHint.rollback_failed
    case "interrupted":
      return t.upgrade.stateHint.interrupted
    default:
      return null
  }
}

/** Step timeline and outcome of the current or last job. */
export function UpgradeProgress({ status, restarting }: { status: UpgradeStatus; restarting?: boolean }) {
  const job = status.job
  if (status.pending && job?.state !== "running") {
    return (
      <div className="text-muted-foreground flex items-center gap-2 text-sm">
        <Spinner />
        {t.upgrade.pending}
      </div>
    )
  }
  if (!job) return null
  const hint = jobHint(job)
  const completed = job.steps.filter((s) => s.state === "done").length
  // The page still runs the old console after the server it was loaded from was upgraded.
  const needsReload = job.state === "succeeded" && status.current === job.to && pageIsStale(status.current)
  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2 text-sm font-medium tabular-nums">
          {job.from || "?"} → {job.to}
          <Badge variant={STATE_VARIANT[job.state]}>{t.upgrade.state[job.state]}</Badge>
        </div>
        <span className="text-muted-foreground text-xs">
          {t.upgrade.requestedBy(job.requested_by, formatDateTime(job.started_at))}
        </span>
      </div>

      <Timeline value={completed}>
        {job.steps.map((s, i) => (
          <TimelineItem key={s.key} step={i + 1} className="group-data-[orientation=vertical]/timeline:not-last:pb-4">
            <TimelineHeader>
              <TimelineSeparator />
              <TimelineTitle className={cn(s.state === "pending" || s.state === "skipped" ? "text-muted-foreground" : null)}>
                {t.upgrade.steps[s.key]}
              </TimelineTitle>
              <StepIndicator state={s.state} />
            </TimelineHeader>
            {s.detail ? <TimelineContent className="text-xs break-words">{s.detail}</TimelineContent> : null}
          </TimelineItem>
        ))}
      </Timeline>

      {restarting && job.state === "running" ? (
        <p className="text-muted-foreground flex items-center gap-2 text-xs">
          <Spinner className="size-3" />
          {t.upgrade.restarting}
        </p>
      ) : null}

      {hint ? (
        <Alert variant={job.state === "succeeded" ? "success" : job.state === "failed" ? "default" : "warning"}>
          <AlertTitle>{t.upgrade.state[job.state]}</AlertTitle>
          <AlertDescription>
            <p>{hint}</p>
            {job.error && job.state !== "succeeded" ? <p className="font-mono text-xs break-all">{job.error}</p> : null}
            {job.backup && job.state !== "succeeded" ? <p className="text-xs">{t.upgrade.backupFile(job.backup)}</p> : null}
          </AlertDescription>
        </Alert>
      ) : null}

      {needsReload ? (
        <Button className="w-fit" variant="outline" onClick={() => window.location.reload()}>
          <RotateCwIcon data-icon="inline-start" aria-hidden="true" />
          {t.upgrade.reload}
        </Button>
      ) : null}
    </div>
  )
}
