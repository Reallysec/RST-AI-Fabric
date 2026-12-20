// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// The playground's non-chat modes: one request, one result.
import { PlayIcon, SquareIcon } from "lucide-react"
import { useEffect, useRef, useState, type ReactNode } from "react"

import { Alert, AlertDescription } from "@/components/reui/alert"
import { Frame, FrameFooter, FramePanel } from "@/components/reui/frame"
import { Button } from "@/components/ui/button"
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { postForm, postStream } from "@/lib/api"
import { formatMs, formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

import {
  IMAGE_SIZES,
  lines,
  MAX_AUDIO_BYTES,
  readEmbeddings,
  readImages,
  readRerank,
  readTranscript,
  rerankBody,
  similarityMatrix,
  SPEECH_FORMATS,
  speechBody,
  TASK_PATHS,
  transcriptionForm,
  type Ranked,
  type TaskMode,
} from "./tasks"

const p = t.playground
const PREVIEW_VALUES = 8

type Result =
  | { mode: "embeddings"; texts: string[]; vectors: number[][]; tokens: number | null }
  | { mode: "rerank"; ranked: Ranked[] }
  | { mode: "image"; images: string[] }
  | { mode: "speech"; url: string }
  | { mode: "transcription"; text: string }

function Choice({
  id,
  label,
  value,
  options,
  onChange,
  mono,
}: {
  id: string
  label: string
  value: string
  options: string[]
  onChange: (value: string) => void
  mono?: boolean
}) {
  return (
    <Field className="gap-2">
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Select
        value={value || null}
        onValueChange={(next) => onChange(String(next))}
        items={options.map((option) => ({ value: option, label: option }))}
      >
        <SelectTrigger id={id} className={mono ? "w-full font-mono sm:w-80" : "w-full sm:w-48"}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent align="start" alignItemWithTrigger={false}>
          {options.map((option) => (
            <SelectItem key={option} value={option} className={mono ? "font-mono" : undefined}>
              {option}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </Field>
  )
}

function fixed(value: number | null, digits = 4) {
  return value === null ? "–" : value.toFixed(digits)
}

function Embeddings({ result }: { result: Extract<Result, { mode: "embeddings" }> }) {
  const matrix = similarityMatrix(result.vectors)
  const dims = result.vectors[0]?.length ?? 0
  return (
    <div className="flex flex-col gap-5" data-testid="pg-embeddings-result">
      <p className="text-sm tabular-nums">
        <span className="text-muted-foreground">{p.dims}</span> {formatNumber(dims)}
      </p>
      <div className="overflow-x-auto">
        <table className="w-full text-sm">
          <thead className="text-muted-foreground text-left text-xs">
            <tr>
              <th className="py-1.5 pe-4 font-medium">#</th>
              <th className="py-1.5 pe-4 font-medium">{p.text}</th>
              <th className="py-1.5 font-medium">{p.preview}</th>
            </tr>
          </thead>
          <tbody>
            {result.vectors.map((vector, i) => (
              <tr key={i} className="border-t">
                <td className="text-muted-foreground py-1.5 pe-4 align-top tabular-nums">{i + 1}</td>
                <td className="max-w-64 truncate py-1.5 pe-4 align-top" title={result.texts[i]}>
                  {result.texts[i]}
                </td>
                <td className="py-1.5 font-mono text-xs tabular-nums">
                  [{vector.slice(0, PREVIEW_VALUES).map((v) => v.toFixed(4)).join(", ")}
                  {vector.length > PREVIEW_VALUES ? ", …" : ""}]
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {result.vectors.length > 1 ? (
        <div className="flex flex-col gap-2">
          <h3 className="text-sm font-medium">{p.similarity}</h3>
          <div className="overflow-x-auto">
            <table className="text-sm tabular-nums" aria-label={p.similarity} data-testid="pg-similarity">
              <thead className="text-muted-foreground text-xs">
                <tr>
                  <th />
                  {result.vectors.map((_, i) => (
                    <th key={i} className="px-3 py-1.5 font-medium">
                      {i + 1}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {matrix.map((row, i) => (
                  <tr key={i} className="border-t">
                    <th className="text-muted-foreground pe-3 py-1.5 text-xs font-medium">{i + 1}</th>
                    {row.map((value, j) => (
                      <td key={j} className={i === j ? "text-muted-foreground px-3 py-1.5" : "px-3 py-1.5"}>
                        {fixed(value)}
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : null}
    </div>
  )
}

function Rerank({ ranked }: { ranked: Ranked[] }) {
  return (
    <table className="w-full text-sm" data-testid="pg-rerank-result">
      <thead className="text-muted-foreground text-left text-xs">
        <tr>
          <th className="py-1.5 pe-4 font-medium">{p.rank}</th>
          <th className="py-1.5 pe-4 font-medium">{p.score}</th>
          <th className="py-1.5 font-medium">{p.document}</th>
        </tr>
      </thead>
      <tbody>
        {ranked.map((item, i) => (
          <tr key={`${item.index}-${i}`} className="border-t">
            <td className="py-1.5 pe-4 align-top tabular-nums">{i + 1}</td>
            <td className="py-1.5 pe-4 align-top font-mono tabular-nums">{fixed(item.score)}</td>
            <td className="py-1.5 break-words">{item.text}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

export function TaskPanel({
  mode,
  model,
  models,
  onModelChange,
}: {
  mode: TaskMode
  model: string
  models: string[]
  onModelChange: (model: string) => void
}) {
  const [text, setText] = useState("")
  const [query, setQuery] = useState("")
  const [size, setSize] = useState("1024x1024")
  const [voice, setVoice] = useState("")
  const [format, setFormat] = useState(SPEECH_FORMATS[0])
  const [file, setFile] = useState<File | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const [result, setResult] = useState<Result | null>(null)
  const [latency, setLatency] = useState<number | null>(null)
  const abort = useRef<AbortController | null>(null)
  const audioUrl = result?.mode === "speech" ? result.url : null

  useEffect(() => () => abort.current?.abort(), [])
  // The synthesized audio lives in memory until replaced or left.
  useEffect(() => {
    return () => {
      if (audioUrl) URL.revokeObjectURL(audioUrl)
    }
  }, [audioUrl])

  const texts = lines(text)
  const tooLarge = file !== null && file.size > MAX_AUDIO_BYTES
  const ready =
    !!model &&
    !busy &&
    (mode === "embeddings"
      ? texts.length > 0
      : mode === "rerank"
        ? !!query.trim() && texts.length > 0
        : mode === "transcription"
          ? file !== null && !tooLarge
          : !!text.trim())

  async function run() {
    if (!ready) return
    const controller = new AbortController()
    abort.current = controller
    setBusy(true)
    setError("")
    setResult(null)
    setLatency(null)
    const started = performance.now()
    const json = (body: unknown) => postStream(TASK_PATHS[mode], body, controller.signal)
    try {
      switch (mode) {
        case "embeddings": {
          const res = await json({ model, input: texts, encoding_format: "float" })
          setResult({ mode, texts, ...readEmbeddings(await res.json()) })
          break
        }
        case "rerank": {
          const res = await json(rerankBody(model, query.trim(), texts))
          setResult({ mode, ranked: readRerank(await res.json(), texts) })
          break
        }
        case "image": {
          const res = await json({ model, prompt: text.trim(), size, n: 1 })
          setResult({ mode, images: readImages(await res.json()) })
          break
        }
        case "speech": {
          const res = await json(speechBody(model, text.trim(), voice, format))
          setResult({ mode, url: URL.createObjectURL(await res.blob()) })
          break
        }
        case "transcription": {
          const res = await postForm(TASK_PATHS[mode], transcriptionForm(model, file!), controller.signal)
          setResult({ mode, text: readTranscript(await res.text()) })
          break
        }
      }
      setLatency(performance.now() - started)
    } catch (err) {
      const aborted = err instanceof DOMException && err.name === "AbortError"
      setError(aborted ? p.stopped : t.common.withDetail(p.failed, (err as Error).message))
    } finally {
      setBusy(false)
      if (abort.current === controller) abort.current = null
    }
  }

  let fields: ReactNode
  switch (mode) {
    case "embeddings":
      fields = (
        <Field className="gap-2">
          <FieldLabel htmlFor="pg-texts">{p.texts}</FieldLabel>
          <Textarea id="pg-texts" rows={6} value={text} onChange={(e) => setText(e.target.value)} />
        </Field>
      )
      break
    case "rerank":
      fields = (
        <>
          <Field className="gap-2">
            <FieldLabel htmlFor="pg-query">{p.query}</FieldLabel>
            <Input id="pg-query" value={query} onChange={(e) => setQuery(e.target.value)} />
          </Field>
          <Field className="gap-2">
            <FieldLabel htmlFor="pg-documents">{p.documents}</FieldLabel>
            <Textarea id="pg-documents" rows={6} value={text} onChange={(e) => setText(e.target.value)} />
          </Field>
        </>
      )
      break
    case "image":
      fields = (
        <>
          <Field className="gap-2">
            <FieldLabel htmlFor="pg-prompt">{p.prompt}</FieldLabel>
            <Textarea id="pg-prompt" rows={4} value={text} onChange={(e) => setText(e.target.value)} />
          </Field>
          <Choice id="pg-size" label={p.size} value={size} options={IMAGE_SIZES} onChange={setSize} />
        </>
      )
      break
    case "speech":
      fields = (
        <>
          <Field className="gap-2">
            <FieldLabel htmlFor="pg-speech-input">{p.speechInput}</FieldLabel>
            <Textarea id="pg-speech-input" rows={4} value={text} onChange={(e) => setText(e.target.value)} />
          </Field>
          <div className="flex flex-col gap-5 sm:flex-row">
            <Field className="gap-2 sm:w-48">
              <FieldLabel htmlFor="pg-voice">{p.voice}</FieldLabel>
              <Input id="pg-voice" value={voice} onChange={(e) => setVoice(e.target.value)} />
            </Field>
            <Choice id="pg-format" label={p.format} value={format} options={SPEECH_FORMATS} onChange={setFormat} />
          </div>
        </>
      )
      break
    case "transcription":
      fields = (
        <Field className="gap-2">
          <FieldLabel htmlFor="pg-audio-file">{p.audioFile}</FieldLabel>
          <Input
            id="pg-audio-file"
            type="file"
            accept="audio/*,video/webm"
            className="sm:w-96"
            aria-invalid={tooLarge || undefined}
            onChange={(e) => setFile(e.target.files?.[0] ?? null)}
          />
          {tooLarge ? <p className="text-destructive text-xs">{p.audioTooLarge}</p> : null}
        </Field>
      )
      break
  }

  const stats = [
    latency !== null ? p.latency(formatMs(latency)) : "",
    result?.mode === "embeddings" && result.tokens !== null ? p.tokens(formatNumber(result.tokens)) : "",
  ].filter(Boolean)

  return (
    <div className="flex w-full flex-col gap-6" data-testid={`pg-${mode}`}>
      <Frame dense className="w-full min-w-0">
        <FramePanel>
          <FieldGroup className="gap-5">
            <Choice id="pg-task-model" label={p.model} value={model} options={models} onChange={onModelChange} mono />
            {fields}
          </FieldGroup>
        </FramePanel>
        <FrameFooter className="flex flex-row items-center justify-end gap-3">
          {stats.length > 0 ? (
            <p className="text-muted-foreground me-auto text-xs tabular-nums">{stats.join(" · ")}</p>
          ) : null}
          {busy ? (
            <Button type="button" size="sm" variant="outline" onClick={() => abort.current?.abort()}>
              <SquareIcon data-icon="inline-start" aria-hidden="true" />
              {p.stop}
            </Button>
          ) : (
            <Button type="button" size="sm" onClick={run} disabled={!ready} data-testid="pg-run">
              <PlayIcon data-icon="inline-start" aria-hidden="true" />
              {p.run}
            </Button>
          )}
        </FrameFooter>
      </Frame>

      {error ? (
        <Alert variant="destructive">
          <AlertDescription className="break-words">{error}</AlertDescription>
        </Alert>
      ) : null}

      {busy ? <Spinner className="text-muted-foreground" aria-label={p.waiting} /> : null}

      {result ? (
        <Frame dense className="w-full min-w-0">
          <FramePanel>
            {result.mode === "embeddings" ? <Embeddings result={result} /> : null}
            {result.mode === "rerank" ? <Rerank ranked={result.ranked} /> : null}
            {result.mode === "image" ? (
              <div className="flex flex-wrap gap-4" data-testid="pg-image-result">
                {result.images.map((src, i) => (
                  <img
                    key={i}
                    src={src}
                    alt={p.image}
                    className="max-h-[70svh] max-w-full rounded-md border object-contain"
                  />
                ))}
              </div>
            ) : null}
            {result.mode === "speech" ? (
              <audio controls autoPlay src={result.url} aria-label={p.audio} className="w-full" />
            ) : null}
            {result.mode === "transcription" ? (
              <p
                className="text-sm leading-relaxed break-words whitespace-pre-wrap"
                aria-label={p.transcript}
                data-testid="pg-transcript"
              >
                {result.text}
              </p>
            ) : null}
          </FramePanel>
        </Frame>
      ) : null}
    </div>
  )
}
