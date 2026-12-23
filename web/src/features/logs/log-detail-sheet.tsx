// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQuery } from "@tanstack/react-query"
import { FileSearchIcon, FilterIcon, TriangleAlertIcon } from "lucide-react"
import type { ReactNode } from "react"

import { RegionError } from "@/components/region-error"
import { Alert, AlertDescription } from "@/components/reui/alert"
import { Badge } from "@/components/reui/badge"
import { CodeBlock } from "@/components/reui/code-block/code-block"
import { Button } from "@/components/ui/button"
import {
  Empty,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty"
import { Separator } from "@/components/ui/separator"
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { Skeleton } from "@/components/ui/skeleton"
import { ApiError, api, queryKeys, type Log } from "@/lib/api"
import { formatCost, formatDateTime, formatMs, formatNumber } from "@/lib/format"
import { projectName, t } from "@/lib/strings"

import { Fact, KeyLink } from "../detail/detail-parts"
import { isRejected, LogCacheBadge, LogStatusBadge } from "./log-status"
import { describeRoute } from "./route-note"
import { describeSafety } from "./safety-note"

/** Pretty-print JSON when it parses; otherwise show the raw text. */
function pretty(text: string): { code: string; language: string } {
  try {
    return { code: JSON.stringify(JSON.parse(text), null, 2), language: "json" }
  } catch {
    return { code: text, language: "text" }
  }
}

function Block({ title, text }: { title: string; text: string }) {
  const { code, language } = pretty(text)
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <span className="text-muted-foreground text-xs">{title}</span>
      <CodeBlock
        code={code || t.logs.contentEmpty}
        language={language}
        highlight={language === "json"}
      />
    </div>
  )
}

function Group({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="flex flex-col gap-3">
      <h3 className="text-sm font-medium">{title}</h3>
      {children}
    </section>
  )
}

function FilterButton({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <Button type="button" variant="ghost" size="icon-xs" aria-label={label} title={label} onClick={onClick}>
      <FilterIcon aria-hidden="true" />
    </Button>
  )
}

function Content({ log }: { log: Log }) {
  const content = useQuery({
    queryKey: queryKeys.logContent(log.id),
    queryFn: () => api.logs.content(log.id),
    retry: false,
    staleTime: Infinity,
  })
  if (content.error instanceof ApiError && content.error.status === 404) {
    return (
      <Empty>
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <FileSearchIcon aria-hidden="true" />
          </EmptyMedia>
          <EmptyTitle>{t.logs.contentNotFound}</EmptyTitle>
        </EmptyHeader>
      </Empty>
    )
  }
  if (content.isError) return <RegionError error={content.error} onRetry={() => content.refetch()} />
  if (!content.data) {
    return (
      <>
        <Skeleton className="h-40 w-full" />
        <Skeleton className="h-40 w-full" />
      </>
    )
  }
  return (
    <>
      {content.data.truncated ? (
        <Alert variant="warning">
          <TriangleAlertIcon aria-hidden="true" />
          <AlertDescription>{t.logs.contentTruncated}</AlertDescription>
        </Alert>
      ) : null}
      <Block title={t.logs.contentRequest} text={content.data.request} />
      <Block title={t.logs.contentResponse} text={content.data.response} />
    </>
  )
}

/** Every field of one request log, plus its retained conversation for admins. */
export function LogDetailSheet({
  log,
  open,
  canViewContent,
  onClose,
  onFilter,
}: {
  /** Kept after close so the sheet does not empty while it slides out. */
  log: Log | null
  open: boolean
  canViewContent: boolean
  onClose: () => void
  onFilter: (field: "key_id" | "model", value: string) => void
}) {
  return (
    <Sheet open={open && log !== null} onOpenChange={(open) => !open && onClose()}>
      <SheetContent className="w-full gap-0 sm:max-w-2xl">
        {log ? (
          <>
            <SheetHeader>
              <SheetTitle>{t.logs.detailTitle(String(log.id))}</SheetTitle>
              <SheetDescription>{formatDateTime(log.created_at)}</SheetDescription>
              <div className="flex flex-wrap items-center gap-1.5 pt-1">
                <LogStatusBadge log={log} />
                <LogCacheBadge log={log} />
                <Badge variant="outline">{log.stream ? t.logs.stream : t.logs.nonStream}</Badge>
              </div>
            </SheetHeader>
            <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-4 pb-6">
              {log.error ? (
                <Alert variant={isRejected(log) ? "warning" : "destructive"}>
                  <TriangleAlertIcon aria-hidden="true" />
                  <AlertDescription className="break-words">{log.error}</AlertDescription>
                </Alert>
              ) : null}

              <Group title={t.logs.detailSource}>
                <dl className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                  <Fact label={t.logs.columns.key}>
                    <span className="flex min-w-0 items-center gap-1">
                      <span className="min-w-0">
                        <KeyLink keyId={log.key_id} name={log.key_name} />
                      </span>
                      <FilterButton label={t.logs.onlyThisKey} onClick={() => onFilter("key_id", log.key_id)} />
                    </span>
                  </Fact>
                  <Fact label={t.logs.columns.project}>{projectName(log.project_id, log.project_name) || "-"}</Fact>
                  <Fact label={t.logs.columns.model}>
                    <span className="flex min-w-0 items-center gap-1">
                      <span className="truncate font-mono text-xs">{log.model || "-"}</span>
                      {log.model ? (
                        <FilterButton label={t.logs.onlyThisModel} onClick={() => onFilter("model", log.model)} />
                      ) : null}
                    </span>
                  </Fact>
                  <Fact label={t.logs.columns.upstream}>
                    <span className="font-mono text-xs">{log.upstream || "-"}</span>
                  </Fact>
                  {log.route_note ? (
                    <Fact label={t.logs.route}>
                      <span className="flex flex-col gap-0.5">
                        {describeRoute(log.route_note).map((line, i) => (
                          <span key={i}>{line}</span>
                        ))}
                      </span>
                    </Fact>
                  ) : null}
                  {log.safety_note ? (
                    <Fact label={t.logs.safety}>
                      <span className="flex flex-col gap-0.5">
                        {describeSafety(log.safety_note).map((line, i) => (
                          <span key={i}>{line}</span>
                        ))}
                      </span>
                    </Fact>
                  ) : null}
                  <Fact label={t.logs.columns.ip}>
                    <span className="font-mono text-xs">{log.client_ip || "-"}</span>
                  </Fact>
                </dl>
              </Group>

              <Separator />

              <Group title={t.logs.detailUsage}>
                <dl className="grid grid-cols-2 gap-4 sm:grid-cols-4">
                  <Fact label={t.usage.columns.prompt}>
                    <span className="tabular-nums">{formatNumber(log.prompt_tokens)}</span>
                  </Fact>
                  <Fact label={t.usage.columns.completion}>
                    <span className="tabular-nums">{formatNumber(log.completion_tokens)}</span>
                  </Fact>
                  <Fact label={t.usage.columns.total}>
                    <span className="tabular-nums">{formatNumber(log.prompt_tokens + log.completion_tokens)}</span>
                  </Fact>
                  <Fact label={t.logs.columns.cost}>
                    <span className="tabular-nums">{formatCost(log.cost)}</span>
                  </Fact>
                  {log.cache ? (
                    <Fact label={t.logs.cacheTokens}>
                      <span className="tabular-nums">{formatNumber(log.cache_tokens)}</span>
                    </Fact>
                  ) : null}
                </dl>
              </Group>

              <Separator />

              <Group title={t.logs.detailTiming}>
                <dl className="grid grid-cols-3 gap-4">
                  <Fact label={t.logs.columns.latency}>
                    <span className="tabular-nums">{formatMs(log.latency_ms)}</span>
                  </Fact>
                  <Fact label={t.logs.columns.ttft}>
                    <span className="tabular-nums">{formatMs(log.ttft_ms)}</span>
                  </Fact>
                  <Fact label={t.logs.columns.queue}>
                    <span className="tabular-nums">{log.queue_ms > 0 ? formatMs(log.queue_ms) : "-"}</span>
                  </Fact>
                </dl>
              </Group>

              {/* Reading stored content is admin-only (and audited server-side). */}
              {canViewContent && log.has_content ? (
                <>
                  <Separator />
                  <Group title={t.logs.detailContent}>
                    <Content log={log} />
                  </Group>
                </>
              ) : null}
            </div>
          </>
        ) : null}
      </SheetContent>
    </Sheet>
  )
}
