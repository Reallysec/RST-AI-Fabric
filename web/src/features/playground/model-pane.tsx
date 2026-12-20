// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Adapted from ReUI ai-chat-7: one model's side of the comparison.
import { ChevronRightIcon, RefreshCwIcon } from "lucide-react"
import { useEffect, useRef } from "react"

import { Button } from "@/components/ui/button"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Spinner } from "@/components/ui/spinner"
import { formatMs, formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

import { tokenRate, type Answer, type Answers, type Turn } from "./compare"

const p = t.playground
/** Closer than this to the end, the thread follows the answer. */
const FOLLOW_PX = 80

function Reply({ answer, showModel }: { answer: Answer; showModel: boolean }) {
  const rate = tokenRate(answer)
  const stats = [
    showModel ? answer.model : "",
    answer.ttft_ms !== null ? p.ttft(formatMs(answer.ttft_ms)) : "",
    answer.latency_ms !== null ? p.latency(formatMs(answer.latency_ms)) : "",
    rate !== null ? p.rate(formatNumber(Math.round(rate))) : "",
    answer.prompt_tokens !== null
      ? p.usage(formatNumber(answer.prompt_tokens), formatNumber(answer.completion_tokens ?? 0))
      : "",
  ].filter(Boolean)
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      {answer.reasoning ? (
        <Collapsible>
          <CollapsibleTrigger className="group text-muted-foreground hover:text-foreground focus-visible:ring-ring/50 flex items-center gap-1 rounded-sm text-xs outline-none focus-visible:ring-[3px]">
            <ChevronRightIcon
              aria-hidden="true"
              className="size-3.5 transition-transform group-data-[panel-open]:rotate-90"
            />
            {p.reasoning}
          </CollapsibleTrigger>
          <CollapsibleContent>
            <p className="text-muted-foreground mt-1.5 border-s ps-3 text-xs whitespace-pre-wrap">{answer.reasoning}</p>
          </CollapsibleContent>
        </Collapsible>
      ) : null}
      {answer.content ? (
        <p className="text-sm leading-relaxed break-words whitespace-pre-wrap">{answer.content}</p>
      ) : !answer.done ? (
        <Spinner className="text-muted-foreground" aria-label={p.waiting} />
      ) : null}
      {answer.error ? <p className="text-destructive text-xs break-words">{answer.error}</p> : null}
      {answer.done && stats.length > 0 ? (
        <p className="text-muted-foreground text-xs tabular-nums">{stats.join(" · ")}</p>
      ) : null}
    </div>
  )
}

export function ModelPane({
  id,
  model,
  models,
  turns,
  answers,
  busy,
  onModelChange,
  onRegenerate,
  className,
}: {
  id: string
  model: string
  models: string[]
  turns: Turn[]
  answers: Answers
  busy: boolean
  onModelChange: (model: string) => void
  onRegenerate: () => void
  className?: string
}) {
  const thread = useRef<HTMLDivElement>(null)
  const follow = useRef(true)
  const answered = turns.filter((turn) => answers[turn.id])
  const lastId = turns[turns.length - 1]?.id

  // A new question always scrolls into view; reading further up stays put.
  useEffect(() => {
    follow.current = true
  }, [lastId])
  useEffect(() => {
    const box = thread.current
    if (box && follow.current) box.scrollTop = box.scrollHeight
  }, [answers, lastId])

  return (
    <section aria-label={model} data-testid="model-pane" className={cn("flex min-h-0 min-w-0 flex-1 flex-col", className)}>
      <div className="flex shrink-0 items-center justify-between gap-2 border-b px-4 py-2">
        <Select
          value={model || null}
          onValueChange={(value) => onModelChange(String(value))}
          items={models.map((name) => ({ value: name, label: name }))}
        >
          <SelectTrigger id={id} size="sm" aria-label={p.model} className="max-w-full min-w-40 font-mono">
            <SelectValue />
          </SelectTrigger>
          <SelectContent align="start" alignItemWithTrigger={false}>
            {models.map((name) => (
              <SelectItem key={name} value={name} className="font-mono">
                {name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        {turns.length > 0 ? (
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            aria-label={p.regenerate}
            title={p.regenerate}
            disabled={busy}
            onClick={onRegenerate}
          >
            <RefreshCwIcon aria-hidden="true" />
          </Button>
        ) : null}
      </div>
      <div
        ref={thread}
        tabIndex={0}
        role="log"
        aria-busy={busy}
        aria-label={model}
        onScroll={(event) => {
          const box = event.currentTarget
          follow.current = box.scrollHeight - box.scrollTop - box.clientHeight < FOLLOW_PX
        }}
        className="focus-visible:ring-ring/50 flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-4 py-4 outline-none focus-visible:ring-[3px] focus-visible:ring-inset"
      >
        {answered.map((turn) => (
          <div key={turn.id} className="flex flex-col gap-3">
            <p className="bg-muted max-w-[85%] self-end rounded-md px-3 py-2 text-sm break-words whitespace-pre-wrap">
              {turn.prompt}
            </p>
            <Reply answer={answers[turn.id]} showModel={answers[turn.id].model !== model} />
          </div>
        ))}
      </div>
    </section>
  )
}
