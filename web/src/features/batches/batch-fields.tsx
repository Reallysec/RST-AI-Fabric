// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQuery } from "@tanstack/react-query"
import type { ReactNode } from "react"

import { Field, FieldError, FieldLabel } from "@/components/ui/field"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { useCanWrite } from "@/hooks/use-can-write"
import { api, queryKeys, type Batch, type Key } from "@/lib/api"
import { t } from "@/lib/strings"

/** A labelled select for the batch forms. */
export function SelectField({
  id,
  label,
  value,
  options,
  onChange,
  error,
  children,
}: {
  id: string
  label: string
  value: string
  options: { value: string; label: string }[]
  onChange: (value: string) => void
  error?: string | null
  children?: ReactNode
}) {
  return (
    <Field className="gap-2" data-invalid={error ? true : undefined}>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <Select value={value || null} onValueChange={(v) => onChange(v ?? "")} items={options}>
        <SelectTrigger id={id} size="sm" className="w-full" aria-invalid={error ? true : undefined} data-testid={id}>
          <SelectValue placeholder={t.batches.create.choose} />
        </SelectTrigger>
        <SelectContent>
          {options.map((o) => (
            <SelectItem key={o.value} value={o.value}>
              {o.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
      {children}
      {error ? <FieldError>{error}</FieldError> : null}
    </Field>
  )
}

/** The keys this person may run batches with. */
export function useBatchKeys(enabled: boolean) {
  const { canManageKey } = useCanWrite()
  const keys = useQuery({ queryKey: queryKeys.keys, queryFn: () => api.keys.list(), enabled })
  const usable = (k: Key) =>
    canManageKey(k) && k.status === "active" && (k.expires_at === null || new Date(k.expires_at).getTime() > Date.now())
  return { keys: (keys.data?.items ?? []).filter(usable), isPending: keys.isPending, error: keys.error }
}

export const keyOptions = (keys: Key[]) => keys.map((k) => ({ value: k.id, label: k.name }))

/** One error of a batch in the console language, with its line. */
export function batchErrorText(e: Batch["errors"][number]) {
  const known = t.batches.lineErrors[e.code]
  const text = known ? (e.param && e.code === "missing_required_parameter" ? `${known} ${e.param}` : known) : e.message
  return e.line ? t.batches.lineError(e.line, text) : text
}

/** Why the batch waits, or how long it will still take; null when neither is known. */
export function batchProgressText(b: Pick<Batch, "waiting" | "eta_seconds">, windowStart: string) {
  if (b.waiting === "window") return t.batches.waitWindow(windowStart)
  if (b.waiting) return t.batches.waiting[b.waiting] ?? null
  if (b.eta_seconds === null) return null
  const minutes = Math.max(1, Math.round(b.eta_seconds / 60))
  return t.batches.timeLeft(Math.floor(minutes / 60), minutes % 60)
}
