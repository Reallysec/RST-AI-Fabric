// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQuery } from "@tanstack/react-query"
import { Columns2Icon, MessageSquareIcon, SendIcon, SlidersHorizontalIcon, SquareIcon, Trash2Icon } from "lucide-react"
import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react"

import { LimitField } from "@/components/limit-field"
import { PageHeader } from "@/components/page-header"
import { RegionError } from "@/components/region-error"
import { Alert, AlertDescription } from "@/components/reui/alert"
import { Frame, FrameFooter, FramePanel } from "@/components/reui/frame"
import { Button } from "@/components/ui/button"
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty"
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { Textarea } from "@/components/ui/textarea"
import { api, postStream, queryKeys } from "@/lib/api"
import { defaultChatModel, isChatModel, rememberChatModel } from "@/lib/chat-model"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

import { readSse } from "./chat-stream"
import { emptyAnswer, messagesFor, type Answer, type Answers, type Turn } from "./compare"
import { ModelPane } from "./model-pane"
import { TaskPanel } from "./task-panel"
import { defaultTaskModel, MODES, type Mode, type TaskMode } from "./tasks"
import { VerdictStrip } from "./verdict-strip"

type Side = "a" | "b"
const SIDES: Side[] = ["a", "b"]

export function PlaygroundPage() {
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const models = useQuery({ queryKey: queryKeys.models, queryFn: api.models.list })
  const enabled = useMemo(
    () => (models.data?.items ?? []).filter((m) => m.enabled).map((m) => m.name),
    [models.data]
  )

  const [mode, setMode] = useState<Mode>("chat")
  const [taskPicked, setTaskPicked] = useState<Partial<Record<TaskMode, string>>>({})
  const [picked, setPicked] = useState<Partial<Record<Side, string>>>({})
  const [comparing, setComparing] = useState(false)
  /** The pane on show where there is no room for two. */
  const [tab, setTab] = useState<Side>("a")
  const [system, setSystem] = useState("")
  const [temperature, setTemperature] = useState(0.7)
  const [maxTokens, setMaxTokens] = useState(1024)
  const [input, setInput] = useState("")
  const [turns, setTurns] = useState<Turn[]>([])
  const [answers, setAnswers] = useState<Record<Side, Answers>>({ a: {}, b: {} })
  const [running, setRunning] = useState<Side[]>([])
  const aborts = useRef<Partial<Record<Side, AbortController>>>({})
  // Never reused, so a stream outliving "clear" cannot write into a new turn.
  const lastTurnId = useRef(0)

  const first = picked.a ?? defaultChatModel(enabled) ?? ""
  const model: Record<Side, string> = {
    a: first,
    b: picked.b ?? enabled.find((name) => name !== first && isChatModel(name)) ?? first,
  }
  const sides = comparing ? SIDES : SIDES.slice(0, 1)
  const streaming = running.length > 0

  function stop() {
    for (const side of SIDES) aborts.current[side]?.abort()
  }

  useEffect(() => {
    const controllers = aborts.current
    return () => {
      for (const side of SIDES) controllers[side]?.abort()
    }
  }, [])

  async function run(side: Side, history: Turn[], turnId: number) {
    const patch = (fn: (answer: Answer) => Answer) =>
      setAnswers((now) => {
        const answer = now[side][turnId]
        // Gone when the conversation was cleared meanwhile.
        return answer ? { ...now, [side]: { ...now[side], [turnId]: fn(answer) } } : now
      })
    const body: Record<string, unknown> = {
      model: model[side],
      messages: messagesFor(history, answers[side], system, turnId),
      stream: true,
      stream_options: { include_usage: true },
      temperature: Math.min(2, Math.max(0, temperature)),
    }
    if (maxTokens > 0) body.max_tokens = maxTokens

    setAnswers((now) => ({ ...now, [side]: { ...now[side], [turnId]: emptyAnswer(model[side]) } }))
    setRunning((now) => [...now, side])
    const controller = new AbortController()
    aborts.current[side] = controller
    const started = performance.now()
    try {
      const res = await postStream("/playground/chat", body, controller.signal)
      await readSse(res, (chunk) => {
        const delta = chunk.choices?.[0]?.delta
        const content = delta?.content ?? ""
        const reasoning = delta?.reasoning_content ?? delta?.reasoning ?? ""
        if (!content && !reasoning && !chunk.usage) return
        const at = performance.now() - started
        patch((answer) => ({
          ...answer,
          content: answer.content + content,
          reasoning: answer.reasoning + reasoning,
          ttft_ms: answer.ttft_ms ?? (content || reasoning ? at : null),
          prompt_tokens: chunk.usage?.prompt_tokens ?? answer.prompt_tokens,
          completion_tokens: chunk.usage?.completion_tokens ?? answer.completion_tokens,
        }))
      })
    } catch (error) {
      const aborted = error instanceof DOMException && error.name === "AbortError"
      patch((answer) => ({
        ...answer,
        error: aborted ? t.playground.stopped : t.common.withDetail(t.playground.failed, (error as Error).message),
      }))
    } finally {
      const latency = performance.now() - started
      patch((answer) => ({ ...answer, done: true, latency_ms: latency }))
      setRunning((now) => now.filter((other) => other !== side))
      if (aborts.current[side] === controller) delete aborts.current[side]
    }
  }

  function send() {
    const text = input.trim()
    if (!text || !model.a || streaming) return
    lastTurnId.current += 1
    const turn = { id: lastTurnId.current, prompt: text }
    const history = [...turns, turn]
    setTurns(history)
    setInput("")
    for (const side of sides) void run(side, history, turn.id)
  }

  function onKeyDown(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault()
      send()
    }
  }

  function clear() {
    stop()
    setTurns([])
    setAnswers({ a: {}, b: {} })
  }

  if (me.isSuccess && me.data.user.role !== "admin") {
    return (
      <Empty className="min-h-[60svh]">
        <EmptyHeader>
          <EmptyTitle>{t.errors.notFoundTitle}</EmptyTitle>
          <EmptyDescription>{t.errors.notFoundDescription}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  }

  const newest = turns[turns.length - 1]?.id
  const a = newest === undefined ? undefined : answers.a[newest]
  const b = newest === undefined ? undefined : answers.b[newest]

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader
        title={t.playground.title}
        actions={
          mode === "chat" && (
          <>
            {turns.length > 0 ? (
              <Button type="button" variant="ghost" size="sm" onClick={clear}>
                <Trash2Icon data-icon="inline-start" aria-hidden="true" />
                {t.playground.clear}
              </Button>
            ) : null}
            <Popover>
              <PopoverTrigger render={<Button type="button" variant="outline" size="sm" />}>
                <SlidersHorizontalIcon data-icon="inline-start" aria-hidden="true" />
                {t.playground.settings}
              </PopoverTrigger>
              <PopoverContent align="end" className="w-80 p-4">
                <FieldGroup className="gap-5">
                  <Field className="gap-2">
                    <FieldLabel htmlFor="pg-system">{t.playground.system}</FieldLabel>
                    <Textarea
                      id="pg-system"
                      rows={4}
                      value={system}
                      placeholder={t.playground.systemPlaceholder}
                      onChange={(e) => setSystem(e.target.value)}
                    />
                  </Field>
                  <LimitField
                    id="pg-temperature"
                    label={t.playground.temperature}
                    value={temperature}
                    onChange={setTemperature}
                    step={0.1}
                    max={2}
                    decimals
                  />
                  <LimitField
                    id="pg-max-tokens"
                    label={t.playground.maxTokens}
                    value={maxTokens}
                    onChange={setMaxTokens}
                    step={256}
                    zeroLabel={t.common.unlimited}
                  />
                </FieldGroup>
              </PopoverContent>
            </Popover>
            <Button
              type="button"
              variant={comparing ? "secondary" : "outline"}
              size="sm"
              aria-pressed={comparing}
              disabled={streaming || enabled.length === 0}
              onClick={() => {
                setComparing(!comparing)
                setTab("a")
              }}
            >
              <Columns2Icon data-icon="inline-start" aria-hidden="true" />
              {t.playground.compare}
            </Button>
          </>
          )
        }
      />

      {models.isError ? (
        <RegionError error={models.error} onRetry={() => models.refetch()} />
      ) : models.isSuccess && enabled.length === 0 ? (
        <Alert variant="warning">
          <AlertDescription>{t.playground.noModels}</AlertDescription>
        </Alert>
      ) : null}

      <Tabs value={mode} onValueChange={(value) => setMode(value as Mode)}>
        <TabsList aria-label={t.playground.mode} data-testid="pg-mode" className="max-w-full overflow-x-auto">
          {MODES.map((m) => (
            <TabsTrigger key={m} value={m} disabled={streaming && m !== "chat"} data-testid={`pg-mode-${m}`}>
              {t.playground.modes[m]}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>

      {mode !== "chat" ? (
        <TaskPanel
          key={mode}
          mode={mode}
          model={taskPicked[mode] ?? defaultTaskModel(mode, enabled) ?? ""}
          models={enabled}
          onModelChange={(name) => setTaskPicked((now) => ({ ...now, [mode]: name }))}
        />
      ) : null}

      <Frame dense className={cn("w-full min-w-0", mode !== "chat" && "hidden")}>
        <FramePanel className="flex h-[60svh] min-h-96 flex-col p-0!">
          {comparing ? (
            <Tabs value={tab} onValueChange={(value) => setTab(value as Side)} className="p-3 pb-1 lg:hidden">
              <TabsList className="grid w-full grid-cols-2">
                {SIDES.map((side) => (
                  <TabsTrigger key={side} value={side} className="min-w-0 font-mono">
                    <span className="truncate">{model[side]}</span>
                  </TabsTrigger>
                ))}
              </TabsList>
            </Tabs>
          ) : null}
          <div className="relative flex min-h-0 flex-1">
            {sides.map((side) => (
              <ModelPane
                key={side}
                id={`pg-model-${side}`}
                model={model[side]}
                models={enabled}
                turns={turns}
                answers={answers[side]}
                busy={running.includes(side)}
                onModelChange={(name) => {
                  setPicked((now) => ({ ...now, [side]: name }))
                  if (side === "a") rememberChatModel(name)
                }}
                onRegenerate={() => {
                  if (newest !== undefined) void run(side, turns, newest)
                }}
                className={cn(side === "b" && "lg:border-s", comparing && side !== tab && "max-lg:hidden")}
              />
            ))}
            {turns.length === 0 ? (
              <Empty className="pointer-events-none absolute inset-0 top-12">
                <EmptyHeader>
                  <EmptyMedia variant="icon">
                    <MessageSquareIcon aria-hidden="true" />
                  </EmptyMedia>
                  <EmptyTitle>{t.playground.emptyTitle}</EmptyTitle>
                  <EmptyDescription>{t.playground.emptyDescription}</EmptyDescription>
                </EmptyHeader>
              </Empty>
            ) : null}
          </div>
          {comparing && a?.done && b?.done && !a.error && !b.error ? <VerdictStrip a={a} b={b} /> : null}
        </FramePanel>
        <FrameFooter className="flex flex-row items-end gap-2">
          <Textarea
            aria-label={t.playground.input}
            rows={2}
            className="bg-background max-h-48 min-h-16 flex-1 resize-none"
            value={input}
            placeholder={t.playground.inputPlaceholder}
            onChange={(e) => setInput(e.target.value)}
            onKeyDown={onKeyDown}
            disabled={!model.a}
          />
          {streaming ? (
            <Button type="button" size="sm" variant="outline" onClick={stop}>
              <SquareIcon data-icon="inline-start" aria-hidden="true" />
              {t.playground.stop}
            </Button>
          ) : (
            <Button type="button" size="sm" onClick={send} disabled={!model.a || !input.trim()}>
              <SendIcon data-icon="inline-start" aria-hidden="true" />
              {t.playground.send}
            </Button>
          )}
        </FrameFooter>
      </Frame>
    </div>
  )
}
