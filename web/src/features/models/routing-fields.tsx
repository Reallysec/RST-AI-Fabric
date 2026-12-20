// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { ArrowUpIcon, XIcon } from "lucide-react"

import { LimitField } from "@/components/limit-field"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import type { ModelInput } from "@/lib/api"
import { t } from "@/lib/strings"

export type RoutingValue = Pick<ModelInput, "fallback_models" | "context_window" | "long_context_model">

/** Server limit on one model's fallback chain. */
const MAX_FALLBACKS = 5
const NONE = "__none__"

/**
 * Fallback chain (ordered; added in order, reorderable) plus context length
 * and the long-context model, for the model form's advanced section.
 */
export function RoutingFields({
  value,
  onChange,
  candidates,
}: {
  value: RoutingValue
  onChange: (patch: Partial<RoutingValue>) => void
  /** Names of the other models. */
  candidates: string[]
}) {
  const chain = value.fallback_models
  const addable = candidates.filter((n) => !chain.includes(n)).map((n) => ({ value: n, label: n }))
  const longOptions = [
    { value: NONE, label: t.models.form.longContextNone },
    ...candidates.map((n) => ({ value: n, label: n })),
  ]
  const moveUp = (i: number) => {
    const next = [...chain]
    ;[next[i - 1], next[i]] = [next[i], next[i - 1]]
    onChange({ fallback_models: next })
  }

  return (
    <>
      <Field className="gap-2">
        <FieldLabel htmlFor="model-fallback-add">{t.models.form.fallback}</FieldLabel>
        {chain.length > 0 ? (
          <ol className="flex flex-col gap-1">
            {chain.map((name, i) => (
              <li key={name} className="flex items-center gap-2 rounded-md border py-0.5 pr-0.5 pl-2 text-sm">
                <span className="text-muted-foreground w-3 text-xs tabular-nums">{i + 1}</span>
                <span className="min-w-0 flex-1 truncate font-mono">{name}</span>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  disabled={i === 0}
                  onClick={() => moveUp(i)}
                  aria-label={t.models.form.fallbackMoveUp(name)}
                >
                  <ArrowUpIcon aria-hidden="true" />
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  onClick={() => onChange({ fallback_models: chain.filter((n) => n !== name) })}
                  aria-label={t.models.form.fallbackRemove(name)}
                >
                  <XIcon aria-hidden="true" />
                </Button>
              </li>
            ))}
          </ol>
        ) : null}
        {chain.length < MAX_FALLBACKS && addable.length > 0 ? (
          <Select
            value={null}
            onValueChange={(v) => {
              if (v) onChange({ fallback_models: [...chain, String(v)] })
            }}
            items={addable}
          >
            <SelectTrigger id="model-fallback-add" size="sm" className="w-full">
              <SelectValue placeholder={t.models.form.fallbackAdd} />
            </SelectTrigger>
            <SelectContent>
              {addable.map((o) => (
                <SelectItem key={o.value} value={o.value}>
                  {o.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : null}
        <FieldDescription>{t.models.form.fallbackHint}</FieldDescription>
      </Field>

      <div className="flex flex-col gap-2">
        <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
          <LimitField
            id="model-context-window"
            label={t.models.form.contextWindow}
            value={value.context_window}
            step={1024}
            onChange={(v) => onChange({ context_window: Math.max(0, Math.round(v)) })}
            zeroLabel={t.models.form.contextUnknown}
          />
          <Field className="gap-2">
            <FieldLabel htmlFor="model-long-context">{t.models.form.longContext}</FieldLabel>
            <Select
              value={value.long_context_model || NONE}
              onValueChange={(v) => onChange({ long_context_model: v === NONE || !v ? "" : String(v) })}
              items={longOptions}
            >
              <SelectTrigger id="model-long-context" size="sm" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {longOptions.map((o) => (
                  <SelectItem key={o.value} value={o.value}>
                    {o.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        </div>
      </div>
    </>
  )
}
