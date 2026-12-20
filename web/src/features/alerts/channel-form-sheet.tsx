// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQueryClient } from "@tanstack/react-query"
import { useEffect, useState, type FormEvent } from "react"
import { toast } from "sonner"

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
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import {
  Sheet,
  SheetContent,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import {
  MASKED_SECRET,
  api,
  queryKeys,
  type Channel,
  type ChannelInput,
  type ChannelType,
} from "@/lib/api"
import { t } from "@/lib/strings"

const TYPES: ChannelType[] = ["feishu", "wecom", "dingtalk", "webhook", "email"]
const TYPE_OPTIONS = TYPES.map((value) => ({ value, label: t.alerts.type[value] }))
const SIGNED: ChannelType[] = ["feishu", "dingtalk"]

const EMPTY: ChannelInput = { name: "", type: "feishu", target: "", secret: "", enabled: true }

export function ChannelFormSheet({
  open,
  onOpenChange,
  editing,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  editing: Channel | null
}) {
  const queryClient = useQueryClient()
  const [form, setForm] = useState<ChannelInput>(EMPTY)
  const [touched, setTouched] = useState(false)
  const hasStoredSecret = editing?.secret === MASKED_SECRET

  useEffect(() => {
    if (!open) return
    setForm(
      editing
        ? { name: editing.name, type: editing.type, target: editing.target, secret: "", enabled: editing.enabled }
        : EMPTY
    )
    setTouched(false)
  }, [open, editing])

  const save = useMutation({
    mutationFn: (input: ChannelInput) =>
      editing ? api.alerts.updateChannel(editing.id, input) : api.alerts.createChannel(input),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.alertChannels })
      onOpenChange(false)
      toast.success(editing ? t.alerts.form.updated : t.alerts.form.created)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  const set = <K extends keyof ChannelInput>(key: K, value: ChannelInput[K]) =>
    setForm((f) => ({ ...f, [key]: value }))
  const signed = SIGNED.includes(form.type)
  const nameError = touched && !form.name.trim() ? t.alerts.form.nameRequired : null
  const targetError = touched && !form.target.trim() ? t.alerts.form.targetRequired : null

  function handleSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    setTouched(true)
    if (!form.name.trim() || !form.target.trim()) return
    const typed = form.secret.trim()
    save.mutate({
      ...form,
      name: form.name.trim(),
      target: form.target.trim(),
      // Secret only applies to signed bots; "****" keeps the stored one.
      secret: !signed ? "" : typed !== "" ? typed : hasStoredSecret ? MASKED_SECRET : "",
    })
  }

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="w-full gap-0 sm:max-w-md">
        <form onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col">
          <SheetHeader>
            <SheetTitle>{editing ? t.alerts.form.editTitle : t.alerts.form.createTitle}</SheetTitle>
          </SheetHeader>
          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-2">
            <FieldGroup className="gap-5">
              <Field className="gap-2" data-invalid={nameError ? true : undefined}>
                <FieldLabel htmlFor="channel-name">{t.alerts.form.name}</FieldLabel>
                <Input
                  id="channel-name"
                  value={form.name}
                  placeholder={t.alerts.form.namePlaceholder}
                  onChange={(e) => set("name", e.target.value)}
                  aria-invalid={nameError ? true : undefined}
                  maxLength={64}
                  autoFocus
                />
                {nameError ? <FieldError>{nameError}</FieldError> : null}
              </Field>
              <Field className="gap-2">
                <FieldLabel htmlFor="channel-type">{t.alerts.form.type}</FieldLabel>
                <Select
                  value={form.type}
                  onValueChange={(v) => set("type", v as ChannelType)}
                  items={TYPE_OPTIONS}
                >
                  <SelectTrigger id="channel-type" size="sm" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {TYPE_OPTIONS.map((o) => (
                      <SelectItem key={o.value} value={o.value}>
                        {o.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
              <Field className="gap-2" data-invalid={targetError ? true : undefined}>
                <FieldLabel htmlFor="channel-target">{t.alerts.form.target}</FieldLabel>
                <Input
                  id="channel-target"
                  value={form.target}
                  onChange={(e) => set("target", e.target.value)}
                  aria-invalid={targetError ? true : undefined}
                  inputMode={form.type === "email" ? "email" : "url"}
                  className="font-mono"
                />
                {targetError ? (
                  <FieldError>{targetError}</FieldError>
                ) : (
                  <FieldDescription>{t.alerts.targetHint[form.type]}</FieldDescription>
                )}
              </Field>
              {signed ? (
                <Field className="gap-2">
                  <FieldLabel htmlFor="channel-secret">{t.alerts.form.secret}</FieldLabel>
                  <Input
                    id="channel-secret"
                    type="password"
                    autoComplete="off"
                    value={form.secret}
                    placeholder={
                      hasStoredSecret ? t.alerts.form.secretKeep : t.alerts.form.secretPlaceholder
                    }
                    onChange={(e) => set("secret", e.target.value)}
                  />
                </Field>
              ) : null}
              <Field orientation="horizontal" className="items-center justify-between gap-4">
                <FieldContent>
                  <FieldLabel htmlFor="channel-enabled">{t.alerts.form.enabled}</FieldLabel>
                </FieldContent>
                <Switch
                  id="channel-enabled"
                  checked={form.enabled}
                  onCheckedChange={(c) => set("enabled", c)}
                />
              </Field>
            </FieldGroup>
          </div>
          <SheetFooter className="flex-row justify-end gap-2 border-t">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              {t.common.cancel}
            </Button>
            <Button type="submit" disabled={save.isPending}>
              {save.isPending ? <Spinner data-icon="inline-start" /> : null}
              {editing ? t.common.save : t.common.create}
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}
