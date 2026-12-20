// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import type { ChatMessage } from "@/lib/api"

export type Turn = { id: number; prompt: string }

export type Answer = {
  /** The model that gave it: a pane can change model between turns. */
  model: string
  content: string
  reasoning: string
  error?: string
  done: boolean
  prompt_tokens: number | null
  completion_tokens: number | null
  latency_ms: number | null
  ttft_ms: number | null
}

export type Answers = Record<number, Answer>

export function emptyAnswer(model: string): Answer {
  return {
    model,
    content: "",
    reasoning: "",
    done: false,
    prompt_tokens: null,
    completion_tokens: null,
    latency_ms: null,
    ttft_ms: null,
  }
}

/** The conversation as one pane saw it, up to and including the given turn.
 * Turns this pane never answered are left out with their question. */
export function messagesFor(turns: Turn[], answers: Answers, system: string, turnId: number): ChatMessage[] {
  const messages: ChatMessage[] = system.trim() ? [{ role: "system", content: system.trim() }] : []
  for (const turn of turns) {
    if (turn.id === turnId) {
      messages.push({ role: "user", content: turn.prompt })
      break
    }
    const answer = answers[turn.id]
    if (!answer?.content) continue
    messages.push({ role: "user", content: turn.prompt }, { role: "assistant", content: answer.content })
  }
  return messages
}

/** Tokens per second once the answer started; null when the model did not report usage. */
export function tokenRate(answer: Answer): number | null {
  if (answer.completion_tokens === null || answer.latency_ms === null || answer.ttft_ms === null) return null
  const ms = answer.latency_ms - answer.ttft_ms
  return ms > 0 && answer.completion_tokens > 1 ? (answer.completion_tokens - 1) / (ms / 1000) : null
}
