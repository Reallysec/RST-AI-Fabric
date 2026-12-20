// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation } from "@tanstack/react-query"
import { toast } from "sonner"

import { LimitField } from "@/components/limit-field"
import { SegmentedControl } from "@/components/segmented-control"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { Spinner } from "@/components/ui/spinner"
import { api, type Model, type ModelCacheMode, type ModelInput } from "@/lib/api"
import { t } from "@/lib/strings"

export type CacheValue = Pick<ModelInput, "cache_mode" | "cache_ttl">

const MODE_OPTIONS = (["", "exact", "reworded"] as const).map((value) => ({
  value: value as ModelCacheMode,
  label: t.models.cache.modes[value],
}))

/** Response cache settings for the model form's advanced section. */
export function CacheFields({
  value,
  onChange,
  editing,
}: {
  value: CacheValue
  onChange: (patch: Partial<CacheValue>) => void
  editing: Model | null
}) {
  const clear = useMutation({
    mutationFn: (id: string) => api.models.clearCache(id),
    onSuccess: ({ cleared }) => toast.success(t.models.cache.cleared(cleared)),
    onError: (e) => toast.error(t.common.requestFailed, { description: e.message }),
  })

  return (
    <fieldset className="flex flex-col gap-5" data-testid="model-cache">
      <legend className="mb-2 text-sm font-medium">{t.models.cache.title}</legend>
      <Field className="gap-2">
        <FieldLabel id="model-cache-mode-label">{t.models.cache.mode}</FieldLabel>
        <SegmentedControl<ModelCacheMode>
          value={value.cache_mode}
          onValueChange={(v) => onChange({ cache_mode: v })}
          ariaLabelledBy="model-cache-mode-label"
          options={MODE_OPTIONS}
        />
        {value.cache_mode !== "" ? (
          <FieldDescription>{t.models.cache.sharedHint}</FieldDescription>
        ) : null}
        {value.cache_mode === "reworded" ? (
          <FieldDescription>{t.models.cache.rewordedHint}</FieldDescription>
        ) : null}
      </Field>
      {value.cache_mode !== "" ? (
        <LimitField
          id="model-cache-ttl"
          label={t.models.cache.ttl}
          value={Math.round(value.cache_ttl / 60)}
          min={1}
          max={7 * 24 * 60}
          step={10}
          unit={t.models.cache.minutes}
          onChange={(v) => onChange({ cache_ttl: Math.max(1, Math.round(v)) * 60 })}
        />
      ) : null}
      {editing && editing.cache_mode !== "" ? (
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="w-fit"
          disabled={clear.isPending}
          onClick={() => clear.mutate(editing.id)}
        >
          {clear.isPending ? <Spinner data-icon="inline-start" /> : null}
          {t.models.cache.clear}
        </Button>
      ) : null}
    </fieldset>
  )
}
