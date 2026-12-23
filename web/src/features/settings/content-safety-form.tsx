// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMemo } from "react"

import { RegionError } from "@/components/region-error"
import { Field, FieldContent, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import { Skeleton } from "@/components/ui/skeleton"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import {
  CONTENT_SAFETY_MAX_WORDS,
  type ContentSafety,
  type OutputScreening,
} from "@/lib/api"
import { formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

import { useSafetySection } from "./safety-section"
import { SettingRow, SettingsCard } from "./settings-parts"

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

const toDraft = (data: ContentSafety) => ({
  enabled: data.enabled,
  action: data.action,
  text: data.words.join("\n"),
  output: data.output ?? DEFAULT_OUTPUT,
})

export function ContentSafetyForm() {
  const { current, draft, set } = useSafetySection(
    "content",
    toDraft,
    ({ text, ...rest }) => ({ ...rest, words: parseWords(text) }),
    { invalid: (d) => parseWords(d.text).length > CONTENT_SAFETY_MAX_WORDS },
  )
  const text = draft?.text ?? ""
  const words = useMemo(() => parseWords(text), [text])
  const tooMany = words.length > CONTENT_SAFETY_MAX_WORDS

  if (current.isError)
    return <RegionError error={current.error} onRetry={() => current.refetch()} />
  if (!draft) return <Skeleton className="h-72 w-full" />
  const { enabled, action, output } = draft

  const max = formatNumber(CONTENT_SAFETY_MAX_WORDS)

  return (
    <div data-testid="content-safety-form">
      <SettingsCard title={t.settings.contentTitle}>
        <SettingRow title={t.settings.contentEnabled} labelFor="cs-enabled">
          <div className="flex @md/field-group:justify-end">
            <Switch id="cs-enabled" checked={enabled} onCheckedChange={(v) => set({ enabled: v })} data-testid="content-enabled-switch" />
          </div>
        </SettingRow>

        <SettingRow title={t.settings.contentAction} wide>
          <RadioGroup
            value={action}
            onValueChange={(v) => set({ action: v as ContentSafety["action"] })}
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
              onCheckedChange={(v) => set({ output: { ...output, enabled: v } })}
              data-testid="content-output-switch"
            />
          </div>
        </SettingRow>

        {output.enabled ? (
          <SettingRow title={t.settings.outputAction} wide>
            <RadioGroup
              value={output.action}
              onValueChange={(v) => set({ output: { ...output, action: v as OutputScreening["action"] } })}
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
            onChange={(e) => set({ text: e.target.value })}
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
    </div>
  )
}
