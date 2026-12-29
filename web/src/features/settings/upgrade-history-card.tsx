// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { ChevronRightIcon, ExternalLinkIcon } from "lucide-react"
import { useState } from "react"

import { RegionError } from "@/components/region-error"
import { ReleaseNotesList } from "@/components/release-notes"
import { Badge } from "@/components/reui/badge"
import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Skeleton } from "@/components/ui/skeleton"
import { STATE_VARIANT, useUpgradeHistory } from "@/hooks/use-upgrade"
import type { UpgradeHistory } from "@/lib/api"
import { formatDateTime } from "@/lib/format"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

import { SettingsCard } from "./settings-parts"

/** The public repository; customers cannot open the enterprise one. */
const RELEASES_URL = "https://github.com/Reallysec/RST-AI-Fabric/releases"

function Entry({ item, defaultOpen }: { item: UpgradeHistory["items"][number]; defaultOpen: boolean }) {
  const [open, setOpen] = useState(defaultOpen)
  const unfinished = item.state !== "succeeded" && item.state !== "running"
  return (
    <Collapsible open={open} onOpenChange={setOpen} className="border-b last:border-b-0" data-testid="upgrade-entry">
      <CollapsibleTrigger className="hover:bg-muted/50 focus-visible:ring-ring flex w-full flex-wrap items-center gap-x-3 gap-y-1 px-4 py-3 text-start text-sm outline-none focus-visible:ring-2 focus-visible:ring-inset">
        <ChevronRightIcon
          aria-hidden="true"
          className={cn(
            "text-muted-foreground size-4 shrink-0 transition-transform duration-200 ease-[cubic-bezier(0.22,1,0.36,1)] motion-reduce:transition-none",
            open && "rotate-90"
          )}
        />
        <span className="font-medium tabular-nums">
          {item.from} → {item.to}
        </span>
        <Badge variant={STATE_VARIANT[item.state]}>{t.update.result[item.state]}</Badge>
        <span className="text-muted-foreground ms-auto text-xs tabular-nums">
          {formatDateTime(item.finished_at ?? item.started_at)}
        </span>
      </CollapsibleTrigger>
      <CollapsibleContent className="flex flex-col gap-3 px-4 pb-4 text-sm">
        <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1">
          {item.requested_by ? (
            <>
              <dt className="text-muted-foreground">{t.update.operator}</dt>
              <dd>{item.requested_by}</dd>
            </>
          ) : null}
          <dt className="text-muted-foreground">{t.update.method}</dt>
          <dd>{t.update.source[item.source]}</dd>
          {unfinished && item.error ? (
            <>
              <dt className="text-muted-foreground">{t.update.reason}</dt>
              <dd className="break-words">{item.error}</dd>
            </>
          ) : null}
        </dl>
        {unfinished && item.running && item.running !== item.to ? <p>{t.update.stillRunning(item.running)}</p> : null}
        <ReleaseNotesList versions={item.versions} withAttention className="max-h-96" />
      </CollapsibleContent>
    </Collapsible>
  )
}

/** The last three upgrades; the notes of the last versions until there is one. */
export function UpgradeHistoryCard() {
  const history = useUpgradeHistory(true)
  const data = history.data
  return (
    <SettingsCard
      title={t.update.history}
      plain={!data?.items.length}
      footer={
        <Button
          size="sm"
          variant="outline"
          nativeButton={false}
          render={<a href={RELEASES_URL} target="_blank" rel="noopener noreferrer" />}
        >
          {t.update.allVersions}
          <ExternalLinkIcon data-icon="inline-end" aria-hidden="true" />
        </Button>
      }
    >
      {data ? (
        data.items.length ? (
          <div>
            {data.items.map((item, i) => (
              <Entry key={item.id} item={item} defaultOpen={i === 0} />
            ))}
          </div>
        ) : (
          <ReleaseNotesList versions={data.recent} withAttention className="max-h-96" />
        )
      ) : history.isError ? (
        <RegionError error={history.error} onRetry={() => history.refetch()} />
      ) : (
        <Skeleton className="h-24 w-full" />
      )}
    </SettingsCard>
  )
}
