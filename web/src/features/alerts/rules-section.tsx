// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Adapted from ReUI solution-analytics-9: a row per rule with its control at
// the end, saved together.
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useState, type FormEvent, type ReactNode } from "react"
import { toast } from "sonner"

import { LimitField } from "@/components/limit-field"
import { RegionError } from "@/components/region-error"
import { Frame, FrameHeader, FramePanel, FrameTitle } from "@/components/reui/frame"
import { Button } from "@/components/ui/button"
import { Field, FieldLabel } from "@/components/ui/field"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { ee } from "@/ee-registry"
import { api, queryKeys, type AlertRules } from "@/lib/api"
import { t } from "@/lib/strings"

const r = t.alerts.rules

type KeysOf<V> = { [K in keyof AlertRules]: AlertRules[K] extends V ? K : never }[keyof AlertRules]

/** Edits not saved yet, held by the page so a change of tab keeps them. */
export type RulesDraft = Partial<AlertRules>

export function isDirty(draft: RulesDraft, saved: AlertRules | undefined) {
  return saved !== undefined && (Object.keys(draft) as (keyof AlertRules)[]).some((key) => draft[key] !== saved[key])
}

function Group({ title, children }: { title: string; children: ReactNode }) {
  return (
    <Frame dense className="w-full">
      <FrameHeader>
        <FrameTitle className="text-sm font-medium">{title}</FrameTitle>
      </FrameHeader>
      <FramePanel className="flex flex-col divide-y p-0!">{children}</FramePanel>
    </Frame>
  )
}

const ROW = "flex min-h-14 w-full flex-row items-center justify-between gap-4 px-4 py-2"

export function RulesSection({
  draft,
  onDraftChange,
}: {
  draft: RulesDraft
  onDraftChange: (draft: RulesDraft) => void
}) {
  const queryClient = useQueryClient()
  const rules = useQuery({ queryKey: queryKeys.alertRules, queryFn: api.alerts.rules })
  const system = useQuery({ queryKey: queryKeys.system, queryFn: api.system.get })
  const [revision, setRevision] = useState(0)

  const save = useMutation({
    mutationFn: (input: AlertRules) => api.alerts.updateRules(input),
    onSuccess: (data) => {
      queryClient.setQueryData(queryKeys.alertRules, data)
      onDraftChange({})
      toast.success(r.saved)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  if (rules.isError) return <RegionError error={rules.error} onRetry={() => rules.refetch()} />
  if (!rules.data) return <Skeleton className="h-96 w-full max-w-3xl" />

  const form: AlertRules = { ...rules.data, ...draft }
  const dirty = isDirty(draft, rules.data)

  const limit = (key: KeysOf<number>, label: string, unit: string, step = 1, max?: number) => (
    <div className={ROW}>
      <span className="text-sm">{label}</span>
      <div className="w-40 shrink-0">
        <LimitField
          id={`rule-${key}`}
          label={label}
          hideLabel
          value={form[key] ?? 0}
          onChange={(value) => onDraftChange({ ...draft, [key]: value })}
          step={step}
          max={max}
          unit={unit}
          zeroLabel={t.common.off}
        />
      </div>
    </div>
  )
  const toggle = (key: KeysOf<boolean>, label: string) => (
    <Field orientation="horizontal" className={ROW}>
      <FieldLabel htmlFor={`rule-${key}`} className="font-normal">
        {label}
      </FieldLabel>
      <Switch
        id={`rule-${key}`}
        checked={form[key] ?? false}
        onCheckedChange={(checked) => onDraftChange({ ...draft, [key]: checked })}
      />
    </Field>
  )

  function handleSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (dirty) save.mutate(form)
  }

  return (
    <form key={revision} noValidate onSubmit={handleSubmit} className="flex w-full max-w-3xl flex-col gap-6">
      <Group title={r.groupBudget}>
        {limit("budget_warn_percent", r.warnPercent, "%", 5, 99)}
        {toggle("budget_exhausted", r.exhausted)}
        {ee.wallet ? limit("balance_low_cny", r.balanceLow, r.yuan, 50) : null}
      </Group>
      <Group title={r.groupService}>
        {toggle("upstream_down", r.upstreamDown)}
        {toggle("node_offline", r.nodeOffline)}
        {limit("gpu_temp_celsius", r.gpuTemp, "°C", 1, 120)}
        {system.data?.ha ? toggle("standby_offline", r.standbyOffline) : null}
        {toggle("batch_ended", r.batchEnded)}
      </Group>
      {ee.LicensePage ? (
        <Group title="License">
          {limit("license_expiring_days", r.licenseDays, r.days, 1, 365)}
          {toggle("license_invalid", r.licenseInvalid)}
        </Group>
      ) : null}
      {dirty ? (
        <div
          data-testid="rules-save-bar"
          className="bg-background sticky bottom-4 z-10 flex items-center justify-between gap-3 rounded-lg border px-4 py-3 shadow-lg"
        >
          <span role="status" className="text-sm">
            {r.unsaved}
          </span>
          <div className="flex items-center gap-2">
            <Button
              type="button"
              variant="ghost"
              size="sm"
              disabled={save.isPending}
              onClick={() => {
                onDraftChange({})
                // Number fields hold half-typed text of their own.
                setRevision((n) => n + 1)
              }}
            >
              {r.discard}
            </Button>
            <Button type="submit" size="sm" disabled={save.isPending}>
              {save.isPending ? <Spinner data-icon="inline-start" /> : null}
              {t.common.save}
            </Button>
          </div>
        </div>
      ) : null}
    </form>
  )
}
