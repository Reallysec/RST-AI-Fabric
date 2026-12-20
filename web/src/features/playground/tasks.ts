// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Request building and response reading for the playground's non-chat modes.

export type TaskMode = "embeddings" | "rerank" | "image" | "speech" | "transcription"
export type Mode = "chat" | TaskMode

export const MODES: Mode[] = ["chat", "embeddings", "rerank", "image", "speech", "transcription"]

/** Console path of each mode, under /api. */
export const TASK_PATHS: Record<TaskMode, string> = {
  embeddings: "/playground/embeddings",
  rerank: "/playground/rerank",
  image: "/playground/images/generations",
  speech: "/playground/audio/speech",
  transcription: "/playground/audio/transcriptions",
}

/** The server refuses larger audio files for transcription. */
export const MAX_AUDIO_BYTES = 25 << 20

export const IMAGE_SIZES = ["512x512", "768x768", "1024x1024", "1024x1792", "1792x1024"]
export const SPEECH_FORMATS = ["mp3", "wav"]

// Names decide, as for chat (lib/chat-model.ts): a wrong guess only changes the preselected model.
const GUESS: Record<TaskMode, RegExp> = {
  embeddings: /embed|(^|[-_/])(bge|gte|e5|m3e)([-_./]|\d|$)/i,
  rerank: /rerank/i,
  image: /flux|sdxl|stable-diffusion|dall-e|gpt-image|kolors|image/i,
  speech: /tts|cosyvoice|speech/i,
  transcription: /whisper|asr|sensevoice|paraformer|transcri/i,
}

/** The model to preselect for a mode: the first whose name suggests it, else the first. */
export function defaultTaskModel(mode: TaskMode, names: string[]): string | undefined {
  const guess = GUESS[mode]
  // bge-reranker is a reranker, not an embedding model
  return names.find((name) => guess.test(name) && (mode !== "embeddings" || !GUESS.rerank.test(name))) ?? names[0]
}

/** One entry per non-blank line. */
export function lines(text: string): string[] {
  return text
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean)
}

export function cosine(a: number[], b: number[]): number | null {
  if (a.length === 0 || a.length !== b.length) return null
  let dot = 0
  let na = 0
  let nb = 0
  for (let i = 0; i < a.length; i++) {
    dot += a[i] * b[i]
    na += a[i] * a[i]
    nb += b[i] * b[i]
  }
  if (na === 0 || nb === 0) return null
  return dot / Math.sqrt(na * nb)
}

/** Cosine similarity of every pair, as a square matrix. */
export function similarityMatrix(vectors: number[][]): (number | null)[][] {
  return vectors.map((a) => vectors.map((b) => cosine(a, b)))
}

type Usage = { prompt_tokens?: number; total_tokens?: number }

/** Vectors in input order. Base64-encoded embeddings are not asked for, so not read. */
export function readEmbeddings(data: unknown): { vectors: number[][]; tokens: number | null } {
  const body = data as { data?: { embedding?: unknown; index?: number }[]; usage?: Usage }
  const items = [...(body?.data ?? [])].sort((a, b) => (a.index ?? 0) - (b.index ?? 0))
  const vectors = items.map((item) =>
    Array.isArray(item.embedding) ? item.embedding.filter((v): v is number => typeof v === "number") : []
  )
  return { vectors, tokens: body?.usage?.prompt_tokens ?? body?.usage?.total_tokens ?? null }
}

export type Ranked = { index: number; score: number; text: string }

/** Rerank results, best first. Reads vLLM/Jina/Cohere `results` and the older `data`. */
export function readRerank(data: unknown, documents: string[]): Ranked[] {
  const body = data as {
    results?: RerankItem[]
    data?: RerankItem[]
  }
  return (body?.results ?? body?.data ?? [])
    .map((item) => {
      const index = item.index ?? 0
      const text = typeof item.document === "string" ? item.document : (item.document?.text ?? documents[index] ?? "")
      return { index, score: item.relevance_score ?? item.score ?? 0, text }
    })
    .sort((a, b) => b.score - a.score)
}

type RerankItem = { index?: number; relevance_score?: number; score?: number; document?: string | { text?: string } }

/** Image sources to show: URLs as given, base64 as data URLs. */
export function readImages(data: unknown): string[] {
  const body = data as { data?: { url?: string; b64_json?: string }[] }
  return (body?.data ?? [])
    .map((item) => (item.b64_json ? `data:image/png;base64,${item.b64_json}` : (item.url ?? "")))
    .filter(Boolean)
}

/** The transcript: JSON `{text}`, or the body itself for text formats. */
export function readTranscript(body: string): string {
  try {
    const data = JSON.parse(body) as { text?: unknown }
    if (data && typeof data.text === "string") return data.text
  } catch {
    // not JSON
  }
  return body
}

export function rerankBody(model: string, query: string, documents: string[]) {
  return { model, query, documents }
}

export function speechBody(model: string, input: string, voice: string, format: string) {
  const body: Record<string, unknown> = { model, input, response_format: format }
  if (voice.trim()) body.voice = voice.trim()
  return body
}

export function transcriptionForm(model: string, file: File) {
  const form = new FormData()
  form.append("model", model)
  form.append("response_format", "json")
  form.append("file", file)
  return form
}
