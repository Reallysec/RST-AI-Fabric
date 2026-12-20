// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQueryClient } from "@tanstack/react-query"
import { useEffect, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { LimitField } from "@/components/limit-field"
import { SegmentedControl } from "@/components/segmented-control"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Sheet, SheetContent, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { api, queryKeys, type BatchSettings } from "@/lib/api"
import { t } from "@/lib/strings"

/** Matches gateway.MaxBatchConcurrency. */
const MAX_CONCURRENCY = 64

export function BatchSettingsSheet({
  settings,
  open,
  onOpenChange,
}: {
  settings: BatchSettings
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const queryClient = useQueryClient()
  const [form, setForm] = useState(settings)
  useEffect(() => {
    if (open) setForm(settings)
    // Only when the sheet opens: a refetch must not undo edits.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open])

  const save = useMutation({
    mutationFn: (input: BatchSettings) => api.batches.updateSettings(input),
    onSuccess: (data) => {
      queryClient.setQueryData(queryKeys.batchSettings, data)
      onOpenChange(false)
      toast.success(t.common.saved)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  const windowed = form.window_start !== "" || form.window_end !== ""
  const set = (patch: Partial<BatchSettings>) => setForm((f) => ({ ...f, ...patch }))

  function handleSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    save.mutate(form)
  }

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="w-full gap-0 sm:max-w-md">
        <form noValidate onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col" data-testid="batch-settings-form">
          <SheetHeader>
            <SheetTitle>{t.batches.settingsTitle}</SheetTitle>
          </SheetHeader>
          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-2">
            <FieldGroup className="gap-5">
              <Field className="gap-2">
                <div className="flex items-center justify-between gap-4">
                  <FieldLabel htmlFor="batch-enabled">{t.batches.enable}</FieldLabel>
                  <Switch
                    id="batch-enabled"
                    checked={form.enabled}
                    aria-describedby="batch-enabled-desc"
                    onCheckedChange={(enabled) => set({ enabled })}
                  />
                </div>
                <FieldDescription id="batch-enabled-desc" className="text-xs">
                  {t.batches.enableHint}
                </FieldDescription>
              </Field>
              <Field className="gap-2">
                <FieldLabel id="batch-window-label">{t.batches.window}</FieldLabel>
                <SegmentedControl
                  ariaLabelledBy="batch-window-label"
                  value={windowed ? "daily" : "always"}
                  onValueChange={(v) =>
                    set(
                      v === "daily"
                        ? { window_start: "22:00", window_end: "08:00" }
                        : { window_start: "", window_end: "" }
                    )
                  }
                  options={[
                    { value: "always", label: t.batches.windowAlways },
                    { value: "daily", label: t.batches.windowDaily },
                  ]}
                  testId="batch-window"
                />
                {windowed ? (
                  <div className="flex items-center gap-2">
                    <Input
                      type="time"
                      className="w-32"
                      aria-label={t.batches.windowStart}
                      value={form.window_start}
                      onChange={(e) => set({ window_start: e.target.value })}
                    />
                    <span aria-hidden="true">–</span>
                    <Input
                      type="time"
                      className="w-32"
                      aria-label={t.batches.windowEnd}
                      value={form.window_end}
                      onChange={(e) => set({ window_end: e.target.value })}
                    />
                  </div>
                ) : null}
              </Field>
              <LimitField
                id="batch-concurrency"
                label={t.batches.concurrency}
                value={form.concurrency}
                min={1}
                max={MAX_CONCURRENCY}
                onChange={(concurrency) => set({ concurrency })}
              />
            </FieldGroup>
          </div>
          <SheetFooter className="flex-row justify-end gap-2 border-t">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              {t.common.cancel}
            </Button>
            <Button type="submit" disabled={save.isPending} data-testid="batch-settings-save">
              {save.isPending ? <Spinner data-icon="inline-start" /> : null}
              {t.common.save}
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}
