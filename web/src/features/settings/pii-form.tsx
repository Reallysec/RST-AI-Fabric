// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation } from "@tanstack/react-query"
import { useState } from "react"
import { toast } from "sonner"

import { AdvancedSection } from "@/components/advanced-section"
import { RegionError } from "@/components/region-error"
import { Button } from "@/components/ui/button"
import { Field, FieldContent, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import { PII_TYPES, api, type PIIConfig, type PIIType } from "@/lib/api"
import { formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

import { useSafetySection } from "./safety-section"
import { SettingRow, SettingsCard } from "./settings-parts"

const DEFAULT_PII: PIIConfig = {
  enabled: false,
  types: ["phone", "id_card", "bank_card"],
  action: "mask",
  mask_style: "placeholder",
  mask_output: false,
}

/** One radio option with a label and a one-line hint. */
function Option({ id, value, label, hint }: { id: string; value: string; label: string; hint: string }) {
  return (
    <Field orientation="horizontal" className="items-start gap-3">
      <RadioGroupItem id={id} value={value} />
      <FieldContent>
        <FieldLabel htmlFor={id}>{label}</FieldLabel>
        <FieldDescription className="text-xs">{hint}</FieldDescription>
      </FieldContent>
    </Field>
  )
}

function PiiTester({ types, style }: { types: PIIType[]; style: PIIConfig["mask_style"] }) {
  const [text, setText] = useState("")
  const run = useMutation({
    mutationFn: () => api.contentSafety.testPii({ text, types, mask_style: style }),
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })
  const result = run.data
  const found = result ? PII_TYPES.filter((k) => (result.counts[k] ?? 0) > 0) : []

  return (
    <>
      <Textarea
        id="pii-test"
        rows={3}
        value={text}
        placeholder={t.settings.piiTestPlaceholder}
        onChange={(e) => setText(e.target.value)}
      />
      <div className="flex items-center justify-end">
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={!text.trim() || types.length === 0 || run.isPending}
          onClick={() => run.mutate()}
        >
          {run.isPending ? <Spinner data-icon="inline-start" /> : null}
          {t.settings.piiTestRun}
        </Button>
      </div>
      {result ? (
        <div className="flex flex-col gap-1.5" aria-live="polite">
          <span className="text-muted-foreground text-xs">{t.settings.piiTestResult}</span>
          <pre className="bg-muted/60 rounded-md px-3 py-2 font-mono text-sm break-all whitespace-pre-wrap">
            {result.masked}
          </pre>
          <span className="text-muted-foreground text-xs">
            {found.length
              ? found
                  .map((k) => t.settings.piiTestCount(t.settings.piiTypeLabels[k], formatNumber(result.counts[k] ?? 0)))
                  .join(" · ")
              : t.settings.piiTestNone}
          </span>
        </div>
      ) : null}
    </>
  )
}

const noPiiTypes = (pii: PIIConfig) => pii.enabled && pii.types.length === 0

export function PiiForm() {
  const { current, draft: pii, set } = useSafetySection<PIIConfig>(
    "pii",
    (data) => data.pii ?? DEFAULT_PII,
    (next) => ({ pii: next }),
    { invalid: noPiiTypes },
  )
  // Open from the start when something in it is set.
  const [advanced, setAdvanced] = useState<boolean | null>(null)

  if (current.isError) return <RegionError error={current.error} onRetry={() => current.refetch()} />
  if (!current.data || !pii) return <Skeleton className="h-96 w-full" />

  const noTypes = noPiiTypes(pii)
  const toggleType = (k: PIIType, on: boolean) =>
    set({ types: PII_TYPES.filter((x) => (x === k ? on : pii.types.includes(x))) })
  const stored = current.data.pii ?? DEFAULT_PII
  const advancedOpen = advanced ?? (stored.mask_style !== DEFAULT_PII.mask_style || stored.mask_output !== DEFAULT_PII.mask_output)

  return (
    <div data-testid="pii-form">
      <SettingsCard title={t.settings.piiTitle}>
        <SettingRow title={t.settings.piiEnabled} description={t.settings.piiEnabledHint} labelFor="pii-enabled">
          <div className="flex @md/field-group:justify-end">
            <Switch id="pii-enabled" checked={pii.enabled} onCheckedChange={(v) => set({ enabled: v })} data-testid="pii-enabled-switch" />
          </div>
        </SettingRow>

        <SettingRow title={t.settings.piiTypes} wide>
          <div className="flex flex-col gap-3">
            {PII_TYPES.map((k) => (
              <Field key={k} orientation="horizontal" className="items-center gap-3">
                <Switch
                  id={`pii-type-${k}`}
                  checked={pii.types.includes(k)}
                  onCheckedChange={(v) => toggleType(k, v)}
                  data-testid={`pii-type-${k}`}
                />
                <FieldLabel htmlFor={`pii-type-${k}`}>{t.settings.piiTypeLabels[k]}</FieldLabel>
              </Field>
            ))}
            {noTypes ? <FieldError>{t.settings.piiNoTypes}</FieldError> : null}
          </div>
        </SettingRow>

        <SettingRow title={t.settings.piiAction} wide>
          <RadioGroup
            value={pii.action}
            onValueChange={(v) => set({ action: v as PIIConfig["action"] })}
            aria-label={t.settings.piiAction}
            className="gap-3"
          >
            <Option id="pii-mask" value="mask" label={t.settings.piiActionMask} hint={t.settings.piiActionMaskHint} />
            <Option id="pii-block" value="block" label={t.settings.piiActionBlock} hint={t.settings.piiActionBlockHint} />
          </RadioGroup>
        </SettingRow>

        <SettingRow title={t.settings.piiTest} description={t.settings.piiTestHint} labelFor="pii-test" stacked>
          <PiiTester types={pii.types} style={pii.mask_style} />
        </SettingRow>

        <AdvancedSection
          open={advancedOpen}
          onOpenChange={setAdvanced}
          setCount={(pii.mask_style !== DEFAULT_PII.mask_style ? 1 : 0) + (pii.mask_output !== DEFAULT_PII.mask_output ? 1 : 0)}
          className="gap-0 border-t-0 pt-0"
          headerClassName="px-4 py-2"
        >
        <SettingRow title={t.settings.piiStyle} wide>
          <RadioGroup
            value={pii.mask_style}
            onValueChange={(v) => set({ mask_style: v as PIIConfig["mask_style"] })}
            aria-label={t.settings.piiStyle}
            className="gap-3"
          >
            <Option
              id="pii-placeholder"
              value="placeholder"
              label={t.settings.piiStylePlaceholder}
              hint={t.settings.piiStylePlaceholderHint}
            />
            <Option
              id="pii-partial"
              value="partial"
              label={t.settings.piiStylePartial}
              hint={t.settings.piiStylePartialHint}
            />
          </RadioGroup>
        </SettingRow>

        <SettingRow title={t.settings.piiOutput} description={t.settings.piiOutputHint} labelFor="pii-output" last>
          <div className="flex @md/field-group:justify-end">
            <Switch
              id="pii-output"
              checked={pii.mask_output}
              onCheckedChange={(v) => set({ mask_output: v })}
              data-testid="pii-output-switch"
            />
          </div>
        </SettingRow>
        </AdvancedSection>
      </SettingsCard>
    </div>
  )
}
