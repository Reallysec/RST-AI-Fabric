// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useEffect, useMemo, useRef, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { RegionError } from "@/components/region-error"
import { Field, FieldContent, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import { Skeleton } from "@/components/ui/skeleton"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import {
  CONTENT_SAFETY_MAX_WORDS,
  api,
  queryKeys,
  type ContentSafety,
  type OutputScreening,
} from "@/lib/api"
import { formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

import { SettingRow, SettingsCard } from "./settings-parts"
import { SaveButton } from "./system-forms"

const DEFAULT_OUTPUT: OutputScreening = { enabled: false, action: "mask" }

/** One word per line; blank lines and duplicates (case-insensitive) dropped. */
function parseWords(text: string) {
  const seen = new Set<string>()
  const out: string[] = []
  for (const raw of text.split("\n")) {
    const w = raw.trim()
    const key = w.toLowerCase()
    if (!w || seen.has(key)) continue
    seen.add(key)
    out.push(w)
  }
  return out
}

export function ContentSafetyForm() {
  const queryClient = useQueryClient()
  const current = useQuery({ queryKey: queryKeys.contentSafety, queryFn: api.contentSafety.get })
  const [enabled, setEnabled] = useState(false)
  const [action, setAction] = useState<ContentSafety["action"]>("block")
  const [text, setText] = useState("")
  const [output, setOutput] = useState<OutputScreening>(DEFAULT_OUTPUT)

  // The PII form shares this query; saving it must not wipe unsaved edits
  // here. Reset from the server only on first load or while not dirty.
  const loaded = useRef<ContentSafety | null>(null)
  useEffect(() => {
    const data = current.data
    if (!data) return
    const base = loaded.current
    const dirty =
      base !== null &&
      (enabled !== base.enabled ||
        action !== base.action ||
        text !== base.words.join("\n") ||
        JSON.stringify(output) !== JSON.stringify(base.output ?? DEFAULT_OUTPUT))
    if (dirty) return
    loaded.current = data
    setEnabled(data.enabled)
    setAction(data.action)
    setText(data.words.join("\n"))
    setOutput(data.output ?? DEFAULT_OUTPUT)
    // Only server data changes should trigger a reset, not typing.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [current.data])

  const words = useMemo(() => parseWords(text), [text])
  const tooMany = words.length > CONTENT_SAFETY_MAX_WORDS

  const save = useMutation({
    mutationFn: (input: ContentSafety) => api.contentSafety.update(input),
    onSuccess: (data) => {
      // Adopt the saved (normalised) values as the new clean baseline.
      loaded.current = data
      setEnabled(data.enabled)
      setAction(data.action)
      setText(data.words.join("\n"))
      setOutput(data.output ?? DEFAULT_OUTPUT)
      queryClient.setQueryData(queryKeys.contentSafety, data)
      toast.success(t.settings.contentSaved)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  function handleSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (tooMany) return
    save.mutate({ enabled, action, words, output })
  }

  if (current.isError)
    return <RegionError error={current.error} onRetry={() => current.refetch()} />
  if (!current.data) return <Skeleton className="h-72 w-full" />

  const max = formatNumber(CONTENT_SAFETY_MAX_WORDS)

  return (
    <form onSubmit={handleSubmit} data-testid="content-safety-form">
      <SettingsCard
        title={t.settings.contentTitle}
        footer={<SaveButton pending={save.isPending} disabled={tooMany} testId="content-save" />}
      >
        <SettingRow title={t.settings.contentEnabled} labelFor="cs-enabled">
          <div className="flex @md/field-group:justify-end">
            <Switch id="cs-enabled" checked={enabled} onCheckedChange={setEnabled} data-testid="content-enabled-switch" />
          </div>
        </SettingRow>

        <SettingRow title={t.settings.contentAction} wide>
          <RadioGroup
            value={action}
            onValueChange={(v) => setAction(v as ContentSafety["action"])}
            aria-label={t.settings.contentAction}
            className="gap-3"
          >
            <Field orientation="horizontal" className="items-start gap-3">
              <RadioGroupItem id="cs-block" value="block" />
              <FieldContent>
                <FieldLabel htmlFor="cs-block">{t.settings.contentActionBlock}</FieldLabel>
                <FieldDescription className="text-xs">{t.settings.contentActionBlockHint}</FieldDescription>
              </FieldContent>
            </Field>
            <Field orientation="horizontal" className="items-start gap-3">
              <RadioGroupItem id="cs-mask" value="mask" />
              <FieldContent>
                <FieldLabel htmlFor="cs-mask">{t.settings.contentActionMask}</FieldLabel>
                <FieldDescription className="text-xs">{t.settings.contentActionMaskHint}</FieldDescription>
              </FieldContent>
            </Field>
          </RadioGroup>
        </SettingRow>

        <SettingRow title={t.settings.outputEnabled} labelFor="cs-output">
          <div className="flex @md/field-group:justify-end">
            <Switch
              id="cs-output"
              checked={output.enabled}
              onCheckedChange={(v) => setOutput((o) => ({ ...o, enabled: v }))}
              data-testid="content-output-switch"
            />
          </div>
        </SettingRow>

        {output.enabled ? (
          <SettingRow title={t.settings.outputAction} wide>
            <RadioGroup
              value={output.action}
              onValueChange={(v) => setOutput((o) => ({ ...o, action: v as OutputScreening["action"] }))}
              aria-label={t.settings.outputAction}
              className="gap-3"
            >
              <Field orientation="horizontal" className="items-start gap-3">
                <RadioGroupItem id="cs-output-mask" value="mask" />
                <FieldContent>
                  <FieldLabel htmlFor="cs-output-mask">{t.settings.contentActionMask}</FieldLabel>
                </FieldContent>
              </Field>
              <Field orientation="horizontal" className="items-start gap-3">
                <RadioGroupItem id="cs-output-block" value="block" />
                <FieldContent>
                  <FieldLabel htmlFor="cs-output-block">{t.settings.contentActionBlock}</FieldLabel>
                  <FieldDescription className="text-xs">{t.settings.outputActionBlockHint}</FieldDescription>
                </FieldContent>
              </Field>
            </RadioGroup>
          </SettingRow>
        ) : null}

        <SettingRow
          title={t.settings.contentWords}
          labelFor="cs-words"
          stacked
          last
        >
          <Textarea
            id="cs-words"
            rows={12}
            value={text}
            placeholder={t.settings.contentWordsPlaceholder}
            onChange={(e) => setText(e.target.value)}
            aria-invalid={tooMany ? true : undefined}
            aria-describedby="cs-words-count"
            className="font-mono"
          />
          <div className="flex items-center justify-between gap-3">
            {tooMany ? <FieldError>{t.settings.contentWordsTooMany(max)}</FieldError> : <span />}
            <span
              id="cs-words-count"
              aria-live="polite"
              className={`text-xs tabular-nums ${tooMany ? "text-destructive" : "text-muted-foreground"}`}
            >
              {t.settings.contentWordsCount(formatNumber(words.length), max)}
            </span>
          </div>
        </SettingRow>
      </SettingsCard>
    </form>
  )
}
