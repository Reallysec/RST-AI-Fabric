// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery } from "@tanstack/react-query"
import {
  LogInIcon,
  MailIcon,
  MessageSquareWarningIcon,
  PaletteIcon,
  ScrollTextIcon,
  ServerIcon,
  ShieldIcon,
  UserIcon,
  type LucideIcon,
} from "lucide-react"
import { useState, type FormEvent, type ReactNode } from "react"
import { toast } from "sonner"

import { PageHeader } from "@/components/page-header"
import { RegionError } from "@/components/region-error"
import { CodeBlock, CodeBlockCopyButton } from "@/components/reui/code-block/code-block"
import { Button } from "@/components/ui/button"
import { FieldError } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { useIsMobile } from "@/hooks/use-mobile"
import { UpdateVersionActions } from "@/components/update-notice"
import { ApiError, api, isExternalAccount, queryKeys } from "@/lib/api"
import { t } from "@/lib/strings"
import { ee } from "@/ee-registry"
import { cn } from "@/lib/utils"

import { ContentSafetyForm } from "./content-safety-form"
import { IntegrationsPanel } from "./integrations-panel"
import { MfaCard } from "./mfa-card"
import { PiiForm } from "./pii-form"
import { SafetySections } from "./safety-section"
import { SettingRow, SettingsCard } from "./settings-parts"
import { CostForm, MailForm, SecurityForm } from "./system-forms"
import { UpgradeCard } from "./upgrade-card"
import { UpgradeHistoryCard } from "./upgrade-history-card"

type TabKey = keyof typeof t.settings.tabs

type Tab = { key: TabKey; icon: LucideIcon; content: () => ReactNode }

// Tabs without content here come from the enterprise edition.
const TABS = ([
  { key: "personal", icon: UserIcon, content: () => <PersonalTab /> },
  { key: "branding", icon: PaletteIcon, content: ee.settingsTabs?.branding },
  { key: "security", icon: ShieldIcon, content: () => <SecurityForm /> },
  { key: "integrations", icon: LogInIcon, content: () => <IntegrationsPanel /> },
  {
    key: "content",
    icon: MessageSquareWarningIcon,
    content: () => (
      <SafetySections>
        <ContentSafetyForm />
        <PiiForm />
        {ee.AdvancedSafety ? <ee.AdvancedSafety /> : null}
      </SafetySections>
    ),
  },
  { key: "mail", icon: MailIcon, content: () => <MailForm /> },
  { key: "siem", icon: ScrollTextIcon, content: ee.settingsTabs?.siem },
  { key: "system", icon: ServerIcon, content: () => <SystemTab /> },
]).filter((tab): tab is Tab => tab.content !== undefined)

/** Read-only value on the right of a row. */
function Value({ children }: { children: ReactNode }) {
  return <div className="text-sm font-medium @md/field-group:text-end">{children}</div>
}

function PasswordForm() {
  const [oldPassword, setOldPassword] = useState("")
  const [newPassword, setNewPassword] = useState("")
  const [confirm, setConfirm] = useState("")
  const [touched, setTouched] = useState(false)
  const [serverError, setServerError] = useState<string | null>(null)

  const change = useMutation({
    mutationFn: () => api.auth.changePassword(oldPassword, newPassword),
    onSuccess: () => {
      toast.success(t.settings.passwordChanged)
      setOldPassword("")
      setNewPassword("")
      setConfirm("")
      setTouched(false)
    },
    onError: (error) => {
      // A wrong current password comes back as 400/401/403 depending on the check.
      const wrong =
        error instanceof ApiError &&
        [400, 401, 403].includes(error.status) &&
        error.code !== "external_account" &&
        /password|密码/i.test(`${error.code} ${error.message}`)
      setServerError(wrong ? t.settings.passwordWrong : error.message)
    },
  })

  const errors = {
    old: touched && !oldPassword ? t.settings.passwordRequired : null,
    new: touched && newPassword.length < 8 ? t.settings.passwordTooShort : null,
    confirm: touched && confirm !== newPassword ? t.settings.passwordMismatch : null,
  }

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setTouched(true)
    setServerError(null)
    if (!oldPassword || newPassword.length < 8 || confirm !== newPassword) return
    change.mutate()
  }

  return (
    <form onSubmit={handleSubmit}>
      <SettingsCard
        title={t.settings.passwordTitle}
        description={t.settings.passwordDescription}
        footer={
          <Button type="submit" size="sm" disabled={change.isPending}>
            {change.isPending ? <Spinner data-icon="inline-start" /> : null}
            {t.settings.changePassword}
          </Button>
        }
      >
        <SettingRow title={t.settings.oldPassword} labelFor="pw-old">
          <Input
            id="pw-old"
            type="password"
            autoComplete="current-password"
            value={oldPassword}
            onChange={(e) => setOldPassword(e.target.value)}
            aria-invalid={errors.old || serverError ? true : undefined}
          />
          {errors.old ? <FieldError>{errors.old}</FieldError> : null}
          {serverError ? <FieldError>{serverError}</FieldError> : null}
        </SettingRow>
        <SettingRow title={t.settings.newPassword} description={t.settings.passwordTooShort} labelFor="pw-new">
          <Input
            id="pw-new"
            type="password"
            autoComplete="new-password"
            value={newPassword}
            onChange={(e) => setNewPassword(e.target.value)}
            aria-invalid={errors.new ? true : undefined}
          />
          {errors.new ? <FieldError>{errors.new}</FieldError> : null}
        </SettingRow>
        <SettingRow title={t.settings.confirmPassword} labelFor="pw-confirm" last>
          <Input
            id="pw-confirm"
            type="password"
            autoComplete="new-password"
            value={confirm}
            onChange={(e) => setConfirm(e.target.value)}
            aria-invalid={errors.confirm ? true : undefined}
          />
          {errors.confirm ? <FieldError>{errors.confirm}</FieldError> : null}
        </SettingRow>
      </SettingsCard>
    </form>
  )
}

function SystemInfo({ admin }: { admin?: boolean }) {
  const system = useQuery({ queryKey: queryKeys.system, queryFn: api.system.get })
  const s = system.data
  const value = (v: ReactNode) => <Value>{s ? v : <Skeleton className="ms-auto h-4 w-20" />}</Value>
  return (
    <SettingsCard title={t.settings.systemTitle} plain={system.isError}>
      {system.isError ? (
        <RegionError error={system.error} onRetry={() => system.refetch()} />
      ) : (
        <>
          <SettingRow title={t.settings.version}>
            <div className="flex flex-wrap items-center gap-2 @md/field-group:justify-end">
              <UpdateVersionActions />
              {value(s?.version)}
            </div>
          </SettingRow>
          <SettingRow title={t.settings.timezone}>{value(s?.timezone)}</SettingRow>
          {/* Admins see and change it on the Security tab. */}
          {admin ? null : (
            <SettingRow title={t.settings.retention}>
              {value(s ? (s.log_retention_days > 0 ? t.settings.retentionValue(s.log_retention_days) : t.common.unlimited) : null)}
            </SettingRow>
          )}
          <SettingRow title={t.settings.queueTimeout} last>
            {value(s ? t.settings.queueTimeoutValue(s.queue_timeout_seconds) : null)}
          </SettingRow>
        </>
      )}
    </SettingsCard>
  )
}

function PersonalTab() {
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const user = me.data?.user
  const baseUrl = `${window.location.origin}/v1`
  // External accounts (OIDC, Feishu, LDAP) have no console password. Console
  // 2FA applies to every account: the require-MFA policy sends LDAP admins
  // here, and SSO sign-ins ask for the code too.
  const isSso = isExternalAccount(user)
  return (
    <div className="flex flex-col gap-6">
      <SettingsCard title={t.settings.accountTitle}>
        <SettingRow title={t.settings.username}>
          <Value>{user?.username ?? "-"}</Value>
        </SettingRow>
        <SettingRow title={t.settings.role} last>
          <Value>{user ? t.user.role[user.role] : "-"}</Value>
        </SettingRow>
      </SettingsCard>

      {isSso ? <SettingsCard title={t.settings.ssoManaged} /> : null}

      <SettingsCard title={t.settings.mfaTitle} plain>
        <MfaCard />
      </SettingsCard>

      {isSso ? null : <PasswordForm />}

      <SettingsCard title={t.settings.gatewayTitle} plain>
        <CodeBlock code={baseUrl} language="text" highlight={false}>
          <CodeBlockCopyButton labels={{ copy: t.common.copy, copied: t.common.copied }} />
        </CodeBlock>
      </SettingsCard>

      {/* Admins find system info and upgrades on the System tab. */}
      {user?.role === "admin" ? null : <SystemInfo />}
    </div>
  )
}

function SystemTab() {
  return (
    <div className="flex flex-col gap-6">
      <SystemInfo admin />
      <CostForm />
      {ee.ha ? <ee.ha.HaCard /> : null}
      <UpgradeCard />
      <UpgradeHistoryCard />
    </div>
  )
}

/** Vertical tab rail on desktop, a scrolling row on phones (ReUI profile-1). */
function TabRail({ active }: { active: TabKey }) {
  const isMobile = useIsMobile()
  const triggers = TABS.map(({ key, icon: Icon }) => (
    <TabsTrigger
      key={key}
      value={key}
      data-testid={`settings-tab-${key}`}
      className={cn("w-full justify-start gap-3 px-3 py-1.5 shadow-none", active === key ? "bg-muted!" : "bg-transparent")}
    >
      <Icon aria-hidden="true" />
      <span className="truncate">{t.settings.tabs[key]}</span>
    </TabsTrigger>
  ))
  return isMobile ? (
    <div className="-mx-1 w-full min-w-0 overflow-x-auto px-1 pb-1">
      <TabsList className="h-auto w-max min-w-max justify-start gap-1 bg-transparent p-0">{triggers}</TabsList>
    </div>
  ) : (
    <div className="w-44 shrink-0">
      <TabsList className="h-auto w-full flex-col items-stretch gap-1 bg-transparent p-0">{triggers}</TabsList>
    </div>
  )
}

export function SettingsPage() {
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const isAdmin = me.data?.user.role === "admin"
  const isMobile = useIsMobile()
  const [tab, setTab] = useState<TabKey>("personal")

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader title={t.settings.title} />
      {isAdmin ? (
        <Tabs
          value={tab}
          onValueChange={(v) => setTab(v as TabKey)}
          orientation={isMobile ? "horizontal" : "vertical"}
          className="w-full gap-5 lg:gap-8"
        >
          <TabRail active={tab} />
          <div className="min-w-0 max-w-4xl flex-1">
            {TABS.map(({ key, content }) => (
              <TabsContent key={key} value={key} className="mt-0">
                {content()}
              </TabsContent>
            ))}
          </div>
        </Tabs>
      ) : (
        <div className="max-w-4xl">
          <PersonalTab />
        </div>
      )}
    </div>
  )
}
