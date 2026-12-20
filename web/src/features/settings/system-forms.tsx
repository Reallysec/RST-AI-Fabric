// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useEffect, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog"
import { LimitField } from "@/components/limit-field"
import { RegionError } from "@/components/region-error"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { MASKED_SECRET, api, queryKeys, type SettingsUpdate, type SmtpSettings } from "@/lib/api"
import { t } from "@/lib/strings"

import { SettingRow, SettingsCard } from "./settings-parts"

function useSettings() {
  const queryClient = useQueryClient()
  const settings = useQuery({ queryKey: queryKeys.settings, queryFn: api.settings.get })
  const save = useMutation({
    mutationFn: (input: SettingsUpdate) => api.settings.update(input),
    onSuccess: (data) => {
      queryClient.setQueryData(queryKeys.settings, data)
      queryClient.invalidateQueries({ queryKey: queryKeys.system })
      toast.success(t.settings.settingsSaved)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })
  return { settings, save }
}

export function SaveButton({ pending, disabled, testId }: { pending: boolean; disabled?: boolean; testId?: string }) {
  return (
    <Button type="submit" size="sm" disabled={pending || disabled} data-testid={testId}>
      {pending ? <Spinner data-icon="inline-start" /> : null}
      {t.common.save}
    </Button>
  )
}

export function SecurityForm() {
  const { settings, save } = useSettings()
  const [days, setDays] = useState(0)
  const [confirmRevealOff, setConfirmRevealOff] = useState(false)
  useEffect(() => {
    if (settings.data) setDays(settings.data.log_retention_days)
  }, [settings.data])

  if (settings.isError)
    return <RegionError error={settings.error} onRetry={() => settings.refetch()} />
  if (!settings.data) return <Skeleton className="h-48 w-full" />
  const s = settings.data
  return (
    <div className="flex flex-col gap-6">
      <SettingsCard title={t.settings.securityTitle}>
        <SettingRow title={t.settings.requireMfa} description={t.settings.requireMfaHint} labelFor="require-mfa">
          <div className="flex @md/field-group:justify-end">
            <Switch
              id="require-mfa"
              checked={s.require_mfa_for_admins}
              disabled={save.isPending}
              onCheckedChange={(checked) => save.mutate({ require_mfa_for_admins: checked })}
            />
          </div>
        </SettingRow>
        <SettingRow
          title={t.settings.keyReveal}
          description={s.key_reveal.available ? t.settings.keyRevealHint : t.settings.keyRevealUnavailable}
          labelFor="key-reveal"
          last
        >
          <div className="flex @md/field-group:justify-end">
            <Switch
              id="key-reveal"
              checked={s.key_reveal.enabled}
              disabled={save.isPending || (!s.key_reveal.available && !s.key_reveal.enabled)}
              onCheckedChange={(checked) =>
                checked ? save.mutate({ key_reveal_enabled: true }) : setConfirmRevealOff(true)
              }
            />
          </div>
        </SettingRow>
      </SettingsCard>
      <ConfirmDeleteDialog
        open={confirmRevealOff}
        title={t.settings.keyRevealOffTitle}
        description={t.settings.keyRevealOffDescription}
        confirmLabel={t.settings.keyRevealOffConfirm}
        pending={save.isPending}
        onConfirm={() =>
          save.mutate({ key_reveal_enabled: false }, { onSuccess: () => setConfirmRevealOff(false) })
        }
        onOpenChange={setConfirmRevealOff}
      />

      <form noValidate
        onSubmit={(e) => {
          e.preventDefault()
          save.mutate({ log_retention_days: days })
        }}
      >
        <SettingsCard
          title={t.settings.securityDataTitle}
          footer={<SaveButton pending={save.isPending} disabled={days === s.log_retention_days} testId="retention-save" />}
        >
          <SettingRow
            title={t.settings.retentionTitle}
            description={
              <>
                {t.settings.retentionHint}
                {s.log_retention_from_env ? <span className="mt-1 block">{t.settings.retentionFromEnv}</span> : null}
              </>
            }
            labelFor="log-retention"
            last
          >
            <LimitField
              id="log-retention"
              label={t.settings.retentionTitle}
              hideLabel
              value={days}
              min={0}
              max={3650}
              zeroLabel={t.common.unlimited}
              unit={t.settings.retentionDays}
              onChange={(v) => setDays(Math.min(3650, Math.max(0, v)))}
            />
          </SettingRow>
        </SettingsCard>
      </form>
    </div>
  )
}

const EMPTY_SMTP: SmtpSettings = {
  host: "",
  port: 465,
  username: "",
  password: "",
  from: "",
  tls: true,
}

export function MailForm() {
  const { settings, save } = useSettings()
  const [form, setForm] = useState<SmtpSettings>(EMPTY_SMTP)
  const [hasStoredPassword, setHasStoredPassword] = useState(false)

  useEffect(() => {
    if (!settings.data) return
    const smtp = settings.data.smtp
    setHasStoredPassword(smtp.password !== "")
    // Never show the mask as a value; an empty field means "keep".
    setForm({ ...smtp, password: "" })
  }, [settings.data])

  const set = <K extends keyof SmtpSettings>(key: K, value: SmtpSettings[K]) =>
    setForm((f) => ({ ...f, [key]: value }))

  function handleSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    const typed = form.password
    save.mutate({
      smtp: {
        ...form,
        host: form.host.trim(),
        username: form.username.trim(),
        from: form.from.trim(),
        password: typed !== "" ? typed : hasStoredPassword ? MASKED_SECRET : "",
      },
    })
  }

  if (settings.isError)
    return <RegionError error={settings.error} onRetry={() => settings.refetch()} />
  if (!settings.data) return <Skeleton className="h-64 w-full" />

  return (
    <form noValidate onSubmit={handleSubmit}>
      <SettingsCard
        title={t.settings.mailTitle}
        footer={<SaveButton pending={save.isPending} testId="smtp-save" />}
      >
        <SettingRow title={t.settings.smtpHost} labelFor="smtp-host" wide>
          <div className="grid grid-cols-[1fr_8rem] gap-2">
            <Input
              id="smtp-host"
              value={form.host}
              placeholder="smtp.example.com"
              onChange={(e) => set("host", e.target.value)}
              className="font-mono"
            />
            <LimitField
              id="smtp-port"
              label={t.settings.smtpPort}
              hideLabel
              value={form.port}
              min={1}
              max={65535}
              grouping={false}
              onChange={(v) => {
                // 465 is implicit TLS; other ports usually start plain (STARTTLS).
                setForm((f) => ({ ...f, port: v, tls: v === 465 ? true : f.port === 465 ? false : f.tls }))
              }}
            />
          </div>
        </SettingRow>
        <SettingRow title={t.settings.smtpUsername} labelFor="smtp-user">
          <Input
            id="smtp-user"
            value={form.username}
            autoComplete="off"
            placeholder={t.settings.smtpUsernameHint}
            onChange={(e) => set("username", e.target.value)}
          />
        </SettingRow>
        <SettingRow title={t.settings.smtpPassword} labelFor="smtp-password">
          <Input
            id="smtp-password"
            type="password"
            autoComplete="new-password"
            value={form.password}
            placeholder={hasStoredPassword ? t.common.secretKeep : ""}
            onChange={(e) => set("password", e.target.value)}
          />
        </SettingRow>
        <SettingRow title={t.settings.smtpFrom} labelFor="smtp-from">
          <Input
            id="smtp-from"
            value={form.from}
            placeholder={t.settings.smtpFromPlaceholder}
            onChange={(e) => set("from", e.target.value)}
          />
        </SettingRow>
        <SettingRow title={t.settings.smtpTls} labelFor="smtp-tls" last>
          <div className="flex @md/field-group:justify-end">
            <Switch id="smtp-tls" checked={form.tls} onCheckedChange={(c) => set("tls", c)} />
          </div>
        </SettingRow>
      </SettingsCard>
    </form>
  )
}

export function CostForm() {
  const { settings, save } = useSettings()
  const [fixed, setFixed] = useState(0)

  useEffect(() => {
    if (!settings.data) return
    setFixed(settings.data.cost?.monthly_fixed_cost ?? 0)
  }, [settings.data])

  if (settings.isError)
    return <RegionError error={settings.error} onRetry={() => settings.refetch()} />
  if (!settings.data) return <Skeleton className="h-32 w-full" />

  return (
    <form noValidate
      onSubmit={(e) => {
        e.preventDefault()
        save.mutate({ cost: { monthly_fixed_cost: fixed } })
      }}
    >
      <SettingsCard
        title={t.settings.costTitle}
        description={t.settings.costDescription}
        footer={<SaveButton pending={save.isPending} testId="cost-save" />}
      >
        <SettingRow title={t.settings.monthlyFixedCost} labelFor="cost-fixed" last>
          <LimitField
            id="cost-fixed"
            label={t.settings.monthlyFixedCost}
            hideLabel
            value={fixed}
            min={0}
            step={100}
            decimals
            unit={t.settings.costUnit}
            onChange={setFixed}
          />
        </SettingRow>
      </SettingsCard>
    </form>
  )
}
