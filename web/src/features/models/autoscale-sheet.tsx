// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { PlusIcon, Trash2Icon } from "lucide-react"
import { useEffect, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { AdvancedSection } from "@/components/advanced-section"
import { LimitField } from "@/components/limit-field"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Sheet, SheetContent, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { api, queryKeys, type Autoscale, type AutoscaleConfig, type AutoscaleWindow, type Model } from "@/lib/api"
import { formatMs, formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

const s = t.models.autoscale

/** Matches store.maxWindows. */
const MAX_WINDOWS = 20
const DAYS = [1, 2, 3, 4, 5, 6, 7]

export function AutoscaleSheet({
  model,
  data,
  replicas,
  running,
  open,
  onOpenChange,
}: {
  model: Model
  data: Autoscale
  /** Deployments of this model that can be scaled. */
  replicas: number
  /** Those of them that run now. */
  running: number
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { config, status } = data
  const queryClient = useQueryClient()
  const system = useQuery({ queryKey: queryKeys.system, queryFn: api.system.get })
  const [form, setForm] = useState(config)
  const [advancedOpen, setAdvancedOpen] = useState(false)
  useEffect(() => {
    if (!open) return
    setForm(config)
    setAdvancedOpen(countAdvanced(config) > 0)
    // Only when opened: polling must not overwrite what is being typed.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])
  const set = (patch: Partial<AutoscaleConfig>) => setForm((f) => ({ ...f, ...patch }))
  const setWindow = (i: number, patch: Partial<AutoscaleWindow>) =>
    setForm((f) => ({ ...f, schedule: f.schedule.map((w, j) => (j === i ? { ...w, ...patch } : w)) }))

  const save = useMutation({
    mutationFn: () => api.models.updateAutoscale(model.id, form),
    onSuccess: (saved) => {
      queryClient.setQueryData(queryKeys.modelAutoscale(model.id), saved)
      toast.success(s.saved)
      onOpenChange(false)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })
  function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    save.mutate()
  }

  // The model's cap holds requests back before they reach another replica. The
  // waiting times add replicas up to one per request, the load stops earlier.
  const perReplica = countAdvanced(form) > 0 ? 1 : Math.max(1, form.scale_up_load)
  const usable = model.max_concurrency > 0 ? Math.ceil(model.max_concurrency / perReplica) : Infinity
  const slowest = Math.ceil(data.slowest_start_seconds / 60)

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="w-full gap-0 sm:max-w-lg">
        <form noValidate onSubmit={submit} className="flex min-h-0 flex-1 flex-col" data-testid="autoscale-form">
          <SheetHeader>
            <SheetTitle>{s.title}</SheetTitle>
          </SheetHeader>
          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-2">
            <FieldGroup className="gap-5">
              <Field orientation="horizontal">
                <FieldLabel htmlFor="as-enabled">{t.common.enabled}</FieldLabel>
                <Switch id="as-enabled" checked={form.enabled} onCheckedChange={(enabled) => set({ enabled })} />
              </Field>
              {config.enabled && !form.enabled ? <FieldDescription>{s.offHint}</FieldDescription> : null}
              <div className="grid gap-4 sm:grid-cols-2">
                <LimitField
                  id="as-min"
                  label={s.min}
                  value={form.min_replicas}
                  min={1}
                  max={64}
                  onChange={(min_replicas) => set({ min_replicas })}
                />
                <LimitField
                  id="as-max"
                  label={s.max}
                  value={form.max_replicas}
                  min={1}
                  max={64}
                  onChange={(max_replicas) => set({ max_replicas })}
                  description={form.max_replicas > replicas ? s.prepared(replicas) : undefined}
                />
                <LimitField
                  id="as-load"
                  label={s.scaleUpLoad}
                  value={form.scale_up_load}
                  min={1}
                  max={10000}
                  onChange={(scale_up_load) => set({ scale_up_load })}
                />
                <LimitField
                  id="as-up"
                  label={s.scaleUpSeconds}
                  value={form.scale_up_seconds}
                  min={10}
                  max={3600}
                  step={10}
                  unit={s.seconds}
                  onChange={(scale_up_seconds) => set({ scale_up_seconds })}
                />
                <LimitField
                  id="as-down"
                  label={s.scaleDownSeconds}
                  value={form.scale_down_seconds}
                  min={60}
                  max={86400}
                  step={60}
                  unit={s.seconds}
                  onChange={(scale_down_seconds) => set({ scale_down_seconds })}
                />
              </div>
              {form.enabled && form.max_replicas < running ? (
                <p role="alert" className="text-warning-foreground dark:text-warning text-sm">
                  {s.maxBelowRunning(running, form.max_replicas)}
                </p>
              ) : null}
              {usable < form.max_replicas ? (
                <FieldDescription>{s.capHint(formatNumber(model.max_concurrency), usable)}</FieldDescription>
              ) : null}

              <div className="flex flex-col gap-3 border-t pt-4">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-sm font-medium">{s.schedule}</span>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={form.schedule.length >= MAX_WINDOWS}
                    data-testid="autoscale-add-window"
                    onClick={() =>
                      set({
                        schedule: [
                          ...form.schedule,
                          {
                            days: [1, 2, 3, 4, 5],
                            from: "08:30",
                            to: "18:00",
                            min_replicas: Math.min(form.min_replicas + 1, form.max_replicas),
                          },
                        ],
                      })
                    }
                  >
                    <PlusIcon data-icon="inline-start" aria-hidden="true" />
                    {s.addWindow}
                  </Button>
                </div>
                {form.schedule.length > 0 && system.data ? (
                  <FieldDescription>{s.scheduleZone(system.data.timezone)}</FieldDescription>
                ) : null}
                {form.schedule.map((w, i) => (
                  <WindowFields
                    key={i}
                    index={i}
                    value={w}
                    max={form.max_replicas}
                    onChange={(patch) => setWindow(i, patch)}
                    onRemove={() => set({ schedule: form.schedule.filter((_, j) => j !== i) })}
                  />
                ))}
                {form.schedule.length > 0 ? (
                  <LimitField
                    id="as-lead"
                    label={s.lead}
                    value={form.schedule_lead_minutes}
                    min={0}
                    max={120}
                    unit={s.minutes}
                    onChange={(schedule_lead_minutes) => set({ schedule_lead_minutes })}
                    description={slowest > 0 ? s.slowestStart(slowest) : undefined}
                  />
                ) : null}
              </div>

              <AdvancedSection open={advancedOpen} onOpenChange={setAdvancedOpen} setCount={countAdvanced(form)}>
                <FieldDescription>{s.waitHint}</FieldDescription>
                <div className="grid gap-4 sm:grid-cols-2">
                  <LimitField
                    id="as-queue"
                    label={s.queueWait}
                    value={form.scale_up_queue_ms / 1000}
                    max={600}
                    step={0.5}
                    decimals
                    zeroLabel={s.notUsed}
                    unit={s.seconds}
                    onChange={(v) => set({ scale_up_queue_ms: Math.round(v * 1000) })}
                    description={
                      model.max_concurrency > 0
                        ? status?.queue_ms != null
                          ? s.lastMinute(formatMs(status.queue_ms))
                          : undefined
                        : s.noQueue
                    }
                  />
                  <LimitField
                    id="as-ttft"
                    label={s.ttft}
                    value={form.scale_up_ttft_ms / 1000}
                    max={600}
                    step={0.5}
                    decimals
                    zeroLabel={s.notUsed}
                    unit={s.seconds}
                    onChange={(v) => set({ scale_up_ttft_ms: Math.round(v * 1000) })}
                    description={status?.ttft_ms != null ? s.lastMinute(formatMs(status.ttft_ms)) : undefined}
                  />
                </div>
              </AdvancedSection>
            </FieldGroup>
          </div>
          <SheetFooter className="flex-row justify-end gap-2 border-t">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              {t.common.cancel}
            </Button>
            <Button type="submit" disabled={save.isPending} data-testid="autoscale-save">
              {save.isPending ? <Spinner data-icon="inline-start" /> : null}
              {t.common.save}
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}

function countAdvanced(c: AutoscaleConfig) {
  return [c.scale_up_queue_ms, c.scale_up_ttft_ms].filter((v) => v > 0).length
}

function WindowFields({
  index,
  value,
  max,
  onChange,
  onRemove,
}: {
  index: number
  value: AutoscaleWindow
  max: number
  onChange: (patch: Partial<AutoscaleWindow>) => void
  onRemove: () => void
}) {
  const toggle = (day: number) =>
    onChange({
      days: value.days.includes(day) ? value.days.filter((d) => d !== day) : [...value.days, day].sort((a, b) => a - b),
    })
  return (
    <div role="group" aria-label={s.windowN(index + 1)} className="flex flex-col gap-3 rounded-lg border p-3">
      <div className="flex items-center justify-between gap-2">
        <div role="group" aria-label={s.days} className="flex flex-wrap gap-1">
          {DAYS.map((day) => {
            const on = value.days.includes(day)
            return (
              <Button
                key={day}
                type="button"
                size="xs"
                variant={on ? "default" : "outline"}
                aria-pressed={on}
                onClick={() => toggle(day)}
              >
                {s.weekday[day - 1]}
              </Button>
            )
          })}
        </div>
        <Button type="button" size="icon-sm" variant="ghost" aria-label={s.removeWindow(index + 1)} onClick={onRemove}>
          <Trash2Icon aria-hidden="true" />
        </Button>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Input
          type="time"
          className="w-32"
          aria-label={s.from}
          value={value.from}
          onChange={(e) => onChange({ from: e.target.value })}
        />
        <span aria-hidden="true">–</span>
        <Input
          type="time"
          className="w-32"
          aria-label={s.to}
          value={value.to}
          onChange={(e) => onChange({ to: e.target.value })}
        />
        {value.from && value.to && value.to <= value.from ? (
          <span className="text-muted-foreground text-xs">{s.nextDay}</span>
        ) : null}
      </div>
      <LimitField
        id={`as-window-${index}`}
        label={s.min}
        value={value.min_replicas}
        min={1}
        max={max}
        onChange={(min_replicas) => onChange({ min_replicas })}
      />
    </div>
  )
}
