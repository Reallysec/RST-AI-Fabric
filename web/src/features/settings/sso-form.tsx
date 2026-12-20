// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useEffect, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { AdvancedSection } from "@/components/advanced-section"
import { RegionError } from "@/components/region-error"
import { TagInput } from "@/components/tag-input"
import {
  CodeBlock,
  CodeBlockCopyButton,
} from "@/components/reui/code-block/code-block"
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
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { ApiError, MASKED_SECRET, api, queryKeys, type Role, type SSOConfig } from "@/lib/api"
import { t } from "@/lib/strings"

const DEFAULT_SCOPES = ["openid", "profile", "email"]
const ROLE_OPTIONS: { value: Role; label: string }[] = [
  { value: "viewer", label: t.user.role.viewer },
  { value: "member", label: t.user.role.member },
  { value: "admin", label: t.user.role.admin },
]

const EMPTY: SSOConfig = {
  enabled: false,
  display_name: "",
  issuer: "",
  client_id: "",
  client_secret: "",
  scopes: DEFAULT_SCOPES,
  username_claim: "preferred_username",
  groups_claim: "groups",
  admin_groups: [],
  default_role: "viewer",
  auto_create: true,
  redirect_url: "",
}

export function SsoForm() {
  const queryClient = useQueryClient()
  const sso = useQuery({ queryKey: queryKeys.sso, queryFn: api.sso.get })
  const [form, setForm] = useState<SSOConfig>(EMPTY)
  const [hasStoredSecret, setHasStoredSecret] = useState(false)
  const [discoveryError, setDiscoveryError] = useState<string | null>(null)
  const [advancedOpen, setAdvancedOpen] = useState(false)

  useEffect(() => {
    if (!sso.data) return
    const c = sso.data.config
    setHasStoredSecret(c.client_secret !== "")
    // Never show the mask as a value; an empty field means "keep".
    const next = {
      ...c,
      client_secret: "",
      redirect_url: c.redirect_url ?? "",
      scopes: c.scopes?.length ? c.scopes : DEFAULT_SCOPES,
    }
    setForm(next)
    setAdvancedOpen(countAdvanced(next) > 0)
  }, [sso.data])

  const save = useMutation({
    mutationFn: (input: SSOConfig) => api.sso.update(input),
    onSuccess: (data) => {
      queryClient.setQueryData(queryKeys.sso, data)
      queryClient.invalidateQueries({ queryKey: queryKeys.ssoInfo })
      setDiscoveryError(null)
      toast.success(t.settings.ssoSaved)
    },
    onError: (error) => {
      if (error instanceof ApiError && error.code === "sso_discovery_failed") {
        setDiscoveryError(error.message)
        return
      }
      toast.error(t.common.requestFailed, { description: error.message })
    },
  })

  const set = <K extends keyof SSOConfig>(key: K, value: SSOConfig[K]) =>
    setForm((f) => ({ ...f, [key]: value }))

  function handleSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    setDiscoveryError(null)
    const typed = form.client_secret.trim()
    save.mutate({
      ...form,
      display_name: form.display_name.trim(),
      issuer: form.issuer.trim().replace(/\/+$/, ""),
      client_id: form.client_id.trim(),
      client_secret: typed !== "" ? typed : hasStoredSecret ? MASKED_SECRET : "",
      username_claim: form.username_claim.trim(),
      groups_claim: form.groups_claim.trim(),
      redirect_url: form.redirect_url.trim(),
    })
  }

  if (sso.isError) return <RegionError error={sso.error} onRetry={() => sso.refetch()} />
  if (!sso.data) return <Skeleton className="h-96 w-full max-w-2xl" />

  return (
    <form onSubmit={handleSubmit} className="flex max-w-2xl flex-col gap-6" data-testid="sso-form">
      <div className="flex flex-col gap-2">
        <span id="sso-callback-label" className="text-sm font-medium">{t.settings.ssoRedirectUri}</span>
        {/* A configured fixed URL is what must be registered at the IdP. */}
        <div role="group" aria-labelledby="sso-callback-label" aria-describedby="sso-callback-hint">
          <CodeBlock
            code={form.redirect_url.trim() || sso.data.redirect_uri}
            language="text"
            highlight={false}
          >
            <CodeBlockCopyButton labels={{ copy: t.common.copy, copied: t.common.copied }} />
          </CodeBlock>
        </div>
        <span id="sso-callback-hint" className="text-muted-foreground text-xs">{t.settings.ssoRedirectUriHint}</span>
      </div>

      <FieldGroup className="gap-5">
        <Field orientation="horizontal" className="items-center justify-between gap-4">
          <FieldLabel htmlFor="sso-enabled">{t.settings.ssoEnabled}</FieldLabel>
          <Switch
            id="sso-enabled"
            checked={form.enabled}
            onCheckedChange={(c) => set("enabled", c)}
            data-testid="sso-enabled-switch"
          />
        </Field>

        <Field className="gap-2" data-invalid={discoveryError ? true : undefined}>
          <FieldLabel htmlFor="sso-issuer">{t.settings.ssoIssuer}</FieldLabel>
          <Input
            id="sso-issuer"
            value={form.issuer}
            placeholder={t.settings.ssoIssuerPlaceholder}
            inputMode="url"
            className="font-mono"
            aria-invalid={discoveryError ? true : undefined}
            onChange={(e) => set("issuer", e.target.value)}
          />
          {discoveryError ? (
            <FieldError>{t.common.withDetail(t.settings.ssoDiscoveryFailed, discoveryError)}</FieldError>
          ) : null}
        </Field>

        <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
          <Field className="gap-2">
            <FieldLabel htmlFor="sso-client-id">{t.settings.ssoClientId}</FieldLabel>
            <Input
              id="sso-client-id"
              value={form.client_id}
              autoComplete="off"
              className="font-mono"
              onChange={(e) => set("client_id", e.target.value)}
            />
          </Field>
          <Field className="gap-2">
            <FieldLabel htmlFor="sso-client-secret">{t.settings.ssoClientSecret}</FieldLabel>
            <Input
              id="sso-client-secret"
              type="password"
              autoComplete="new-password"
              value={form.client_secret}
              placeholder={hasStoredSecret ? t.common.secretKeep : ""}
              onChange={(e) => set("client_secret", e.target.value)}
            />
          </Field>
        </div>

        <Field className="gap-2">
          <FieldLabel htmlFor="sso-admin-groups">{t.settings.ssoAdminGroups}</FieldLabel>
          <TagInput
            id="sso-admin-groups"
            value={form.admin_groups}
            onChange={(v) => set("admin_groups", v)}
            placeholder={t.settings.ssoAdminGroupsPlaceholder}
            removeLabel={t.settings.ssoRemoveTag}
          />
          <FieldDescription>{t.settings.ssoAdminGroupsHint}</FieldDescription>
        </Field>

        <Field className="gap-2">
          <FieldLabel htmlFor="sso-default-role">{t.settings.ssoDefaultRole}</FieldLabel>
          <Select
            value={form.default_role}
            onValueChange={(v) => set("default_role", v as Role)}
            items={ROLE_OPTIONS}
          >
            <SelectTrigger id="sso-default-role" size="sm" className="w-48">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {ROLE_OPTIONS.map((o) => (
                <SelectItem key={o.value} value={o.value}>
                  {o.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>

        <Field orientation="horizontal" className="items-center justify-between gap-4">
          <FieldContent>
            <FieldLabel htmlFor="sso-auto-create">{t.settings.ssoAutoCreate}</FieldLabel>
            <FieldDescription>{t.settings.ssoAutoCreateHint}</FieldDescription>
          </FieldContent>
          <Switch
            id="sso-auto-create"
            checked={form.auto_create}
            onCheckedChange={(c) => set("auto_create", c)}
          />
        </Field>

        <AdvancedSection open={advancedOpen} onOpenChange={setAdvancedOpen} setCount={countAdvanced(form)}>
          <Field className="gap-2">
            <FieldLabel htmlFor="sso-display">{t.settings.ssoDisplayName}</FieldLabel>
            <Input
              id="sso-display"
              value={form.display_name}
              placeholder={t.settings.ssoDisplayNamePlaceholder}
              maxLength={40}
              onChange={(e) => set("display_name", e.target.value)}
            />
          </Field>

          <Field className="gap-2">
            <FieldLabel htmlFor="sso-redirect-url">{t.settings.ssoRedirectUrl}</FieldLabel>
            <Input
              id="sso-redirect-url"
              value={form.redirect_url}
              placeholder={t.settings.ssoRedirectUrlPlaceholder}
              inputMode="url"
              className="font-mono"
              onChange={(e) => set("redirect_url", e.target.value)}
            />
            <FieldDescription>{t.settings.ssoRedirectUrlHint}</FieldDescription>
          </Field>

          <Field className="gap-2">
            <FieldLabel htmlFor="sso-scopes">{t.settings.ssoScopes}</FieldLabel>
            <TagInput
              id="sso-scopes"
              value={form.scopes}
              onChange={(v) => set("scopes", v)}
              placeholder={t.settings.ssoScopesPlaceholder}
              removeLabel={t.settings.ssoRemoveTag}
            />
          </Field>

          <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
            <Field className="gap-2">
              <FieldLabel htmlFor="sso-username-claim">{t.settings.ssoUsernameClaim}</FieldLabel>
              <Input
                id="sso-username-claim"
                value={form.username_claim}
                placeholder="preferred_username"
                className="font-mono"
                onChange={(e) => set("username_claim", e.target.value)}
              />
            </Field>
            <Field className="gap-2">
              <FieldLabel htmlFor="sso-groups-claim">{t.settings.ssoGroupsClaim}</FieldLabel>
              <Input
                id="sso-groups-claim"
                value={form.groups_claim}
                placeholder="groups"
                className="font-mono"
                onChange={(e) => set("groups_claim", e.target.value)}
              />
            </Field>
          </div>
        </AdvancedSection>
      </FieldGroup>

      <div>
        <Button type="submit" size="sm" disabled={save.isPending} data-testid="sso-save">
          {save.isPending ? <Spinner data-icon="inline-start" /> : null}
          {t.common.save}
        </Button>
      </div>
    </form>
  )
}

/** Advanced values that differ from the defaults (summarised while collapsed). */
function countAdvanced(f: SSOConfig) {
  return [
    f.display_name.trim() !== "",
    f.redirect_url.trim() !== "",
    f.scopes.join(" ") !== DEFAULT_SCOPES.join(" "),
    f.username_claim !== EMPTY.username_claim,
    f.groups_claim !== EMPTY.groups_claim,
  ].filter(Boolean).length
}
