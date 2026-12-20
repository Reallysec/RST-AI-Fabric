// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQueryClient } from "@tanstack/react-query"
import { useEffect, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { AdvancedSection } from "@/components/advanced-section"
import { LimitField } from "@/components/limit-field"
import { SegmentedControl } from "@/components/segmented-control"
import { Button } from "@/components/ui/button"
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
} from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import {
  Sheet,
  SheetContent,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import { useWallet } from "@/hooks/use-wallet"
import {
  api,
  isLicenseRequired,
  queryKeys,
  type BillingMode,
  type Project,
  type ProjectInput,
} from "@/lib/api"
import { t } from "@/lib/strings"

const EMPTY: ProjectInput = {
  name: "",
  description: "",
  daily_token_budget: 0,
  monthly_token_budget: 0,
  record_content: false,
  billing_mode: "none",
}

const BILLING_OPTIONS: { value: BillingMode; label: string }[] = [
  { value: "none", label: t.projects.form.billingModes.none },
  { value: "prepaid", label: t.projects.form.billingModes.prepaid },
]

function toInput(project: Project | null): ProjectInput {
  if (!project) return EMPTY
  return {
    name: project.name,
    description: project.description,
    daily_token_budget: project.daily_token_budget,
    monthly_token_budget: project.monthly_token_budget,
    record_content: project.record_content ?? false,
    billing_mode: project.billing_mode ?? "none",
  }
}

export function ProjectFormSheet({
  open,
  onOpenChange,
  editing,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  editing: Project | null
}) {
  const queryClient = useQueryClient()
  const wallet = useWallet()
  const [form, setForm] = useState<ProjectInput>(EMPTY)
  const [touched, setTouched] = useState(false)
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const advancedSet = (form.billing_mode !== "none" ? 1 : 0) + (form.record_content ? 1 : 0)

  useEffect(() => {
    if (open) {
      const next = toInput(editing)
      setForm(next)
      setTouched(false)
      setAdvancedOpen(next.billing_mode !== "none" || next.record_content)
    }
  }, [open, editing])

  const save = useMutation({
    mutationFn: (input: ProjectInput) =>
      editing ? api.projects.update(editing.id, input) : api.projects.create(input),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.projects })
      queryClient.invalidateQueries({ queryKey: queryKeys.keys })
      onOpenChange(false)
      toast.success(editing ? t.projects.form.updated : t.projects.form.created)
    },
    onError: (error) => {
      if (!isLicenseRequired(error))
        toast.error(t.common.requestFailed, { description: error.message })
    },
  })

  const nameError = touched && !form.name.trim() ? t.projects.form.nameRequired : null
  const set = <K extends keyof ProjectInput>(key: K, value: ProjectInput[K]) =>
    setForm((prev) => ({ ...prev, [key]: value }))

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setTouched(true)
    if (!form.name.trim()) return
    save.mutate({ ...form, name: form.name.trim(), description: form.description.trim() })
  }

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="w-full gap-0 sm:max-w-md">
        <form noValidate onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col" data-testid="project-form">
          <SheetHeader>
            <SheetTitle>
              {editing ? t.projects.form.editTitle : t.projects.form.createTitle}
            </SheetTitle>
          </SheetHeader>

          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-2">
            <FieldGroup className="gap-5">
              <Field className="gap-2" data-invalid={nameError ? true : undefined}>
                <FieldLabel htmlFor="project-name">{t.projects.form.name}</FieldLabel>
                <Input
                  id="project-name"
                  value={form.name}
                  placeholder={t.projects.form.namePlaceholder}
                  onChange={(e) => set("name", e.target.value)}
                  aria-invalid={nameError ? true : undefined}
                  maxLength={100}
                  autoFocus
                />
                {nameError ? <FieldError>{nameError}</FieldError> : null}
              </Field>

              <Field className="gap-2">
                <FieldLabel htmlFor="project-description">
                  {t.projects.form.descriptionLabel}
                </FieldLabel>
                <Textarea
                  id="project-description"
                  value={form.description}
                  placeholder={t.projects.form.descriptionPlaceholder}
                  onChange={(e) => set("description", e.target.value)}
                  maxLength={500}
                  rows={3}
                />
              </Field>

              <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
                <LimitField
                  id="project-daily"
                  label={t.projects.form.dailyBudget}
                  value={form.daily_token_budget}
                  onChange={(v) => set("daily_token_budget", v)}
                  step={100000}
                  zeroLabel={t.common.unlimited}
                />
                <LimitField
                  id="project-monthly"
                  label={t.projects.form.monthlyBudget}
                  value={form.monthly_token_budget}
                  onChange={(v) => set("monthly_token_budget", v)}
                  step={1000000}
                  zeroLabel={t.common.unlimited}
                />
                {form.daily_token_budget > 0 || form.monthly_token_budget > 0 ? (
                  <FieldDescription className="sm:col-span-2">{t.projects.form.budgetExceeded}</FieldDescription>
                ) : null}
              </div>

              <AdvancedSection open={advancedOpen} onOpenChange={setAdvancedOpen} setCount={advancedSet}>
              {wallet || editing?.billing_mode === "prepaid" ? (
                <Field className="gap-2">
                  <FieldLabel id="project-billing-label">{t.projects.form.billingMode}</FieldLabel>
                  <SegmentedControl<BillingMode>
                    value={form.billing_mode}
                    onValueChange={(v) => set("billing_mode", v)}
                    ariaLabelledBy="project-billing-label"
                    options={BILLING_OPTIONS}
                  />
                  {form.billing_mode === "prepaid" ? (
                    <FieldDescription>
                      {wallet ? t.projects.form.billingModeHint : t.projects.form.billingModeInactive}
                    </FieldDescription>
                  ) : null}
                </Field>
              ) : null}

              <Field orientation="horizontal" className="items-start justify-between gap-4">
                <FieldContent>
                  <FieldLabel htmlFor="project-record">{t.projects.form.recordContent}</FieldLabel>
                  <FieldDescription>{t.projects.form.recordContentHint}</FieldDescription>
                </FieldContent>
                <Switch
                  id="project-record"
                  checked={form.record_content}
                  onCheckedChange={(checked) => set("record_content", checked)}
                />
              </Field>
              </AdvancedSection>
            </FieldGroup>
          </div>

          <SheetFooter className="flex-row justify-end gap-2 border-t">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              {t.common.cancel}
            </Button>
            <Button type="submit" disabled={save.isPending} data-testid="form-submit">
              {save.isPending ? <Spinner data-icon="inline-start" /> : null}
              {editing ? t.common.save : t.common.create}
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}
