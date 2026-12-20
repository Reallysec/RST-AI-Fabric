// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { ShieldAlertIcon } from "lucide-react"
import QRCode from "qrcode"
import { useEffect, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { Alert, AlertDescription } from "@/components/reui/alert"
import { Badge } from "@/components/reui/badge"
import {
  CodeBlock,
  CodeBlockCopyButton,
} from "@/components/reui/code-block/code-block"
import { Button } from "@/components/ui/button"
import { Field, FieldError, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { ApiError, api, isExternalAccount, queryKeys } from "@/lib/api"
import { t } from "@/lib/strings"

function QrImage({ value }: { value: string }) {
  const [src, setSrc] = useState<string | null>(null)
  useEffect(() => {
    let alive = true
    QRCode.toDataURL(value, { margin: 1, width: 192, errorCorrectionLevel: "M" })
      .then((url) => alive && setSrc(url))
      .catch(() => alive && setSrc(null))
    return () => {
      alive = false
    }
  }, [value])
  if (!src) return <div className="bg-muted size-48" aria-hidden="true" />
  // White quiet zone so scanners read it in dark mode too.
  return <img src={src} alt={t.settings.mfaQrAlt} className="size-48 bg-white p-1" />
}

function CodeInput({
  id,
  value,
  onChange,
  invalid,
}: {
  id: string
  value: string
  onChange: (v: string) => void
  invalid: boolean
}) {
  return (
    <Input
      id={id}
      inputMode="numeric"
      autoComplete="one-time-code"
      maxLength={6}
      placeholder="000000"
      value={value}
      onChange={(e) => onChange(e.target.value.replace(/\D/g, "").slice(0, 6))}
      aria-invalid={invalid ? true : undefined}
      className="w-40 font-mono tracking-[0.3em]"
    />
  )
}

export function MfaCard() {
  const queryClient = useQueryClient()
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const user = me.data?.user
  const [setup, setSetup] = useState<{ secret: string; otpauth_url: string } | null>(null)
  const [code, setCode] = useState("")
  const [password, setPassword] = useState("")
  // Turning 2FA off asks for the password (or a code) only after choosing to.
  const [disabling, setDisabling] = useState(false)
  // External accounts have no console password: they confirm with a TOTP code.
  const external = isExternalAccount(user)

  const refreshMe = () => queryClient.invalidateQueries({ queryKey: queryKeys.me })

  const start = useMutation({
    mutationFn: api.auth.mfaSetup,
    onSuccess: (data) => {
      setSetup(data)
      setCode("")
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  const enable = useMutation({
    mutationFn: () => api.auth.mfaEnable(code),
    onSuccess: () => {
      setSetup(null)
      setCode("")
      toast.success(t.settings.mfaEnabled)
      refreshMe()
    },
  })

  const disable = useMutation({
    mutationFn: () => api.auth.mfaDisable(external ? { code: password } : { password }),
    onSuccess: () => {
      setPassword("")
      setDisabling(false)
      toast.success(t.settings.mfaDisabled)
      refreshMe()
    },
  })

  function submitEnable(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (code.length === 6) enable.mutate()
  }

  function submitDisable(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (external ? password.length === 6 : password) disable.mutate()
  }

  const enableError = enable.error
    ? enable.error instanceof ApiError && enable.error.code === "invalid_code"
      ? t.settings.mfaInvalid
      : enable.error.message
    : null
  const disableError = disable.error
    ? disable.error instanceof ApiError && disable.error.code === "invalid_code"
      ? t.settings.mfaInvalid
      : disable.error instanceof ApiError && [400, 401, 403].includes(disable.error.status)
        ? t.settings.passwordWrong
        : disable.error.message
    : null

  return (
    <div className="flex flex-col gap-5">
      {user?.mfa_setup_required ? (
        <Alert variant="warning">
          <ShieldAlertIcon aria-hidden="true" />
          <AlertDescription>{t.settings.mfaRequiredAlert}</AlertDescription>
        </Alert>
      ) : null}

      <div className="flex items-center gap-2 text-sm">
        {user?.mfa_enabled ? (
          <Badge variant="success-light" data-state="on">{t.settings.mfaStatusOn}</Badge>
        ) : (
          <Badge variant="secondary" data-state="off">{t.settings.mfaStatusOff}</Badge>
        )}
      </div>

      {user?.mfa_enabled && !disabling ? (
        <div>
          <Button type="button" size="sm" variant="outline" onClick={() => setDisabling(true)} data-testid="mfa-disable">
            {t.settings.mfaDisable}
          </Button>
        </div>
      ) : user?.mfa_enabled ? (
        <form onSubmit={submitDisable} className="flex max-w-md flex-col gap-3">
          <Field className="gap-2" data-invalid={disableError ? true : undefined}>
            <FieldLabel htmlFor="mfa-disable-password">
              {external ? t.settings.mfaDisableCode : t.settings.mfaDisablePassword}
            </FieldLabel>
            {external ? (
              <CodeInput
                id="mfa-disable-password"
                value={password}
                onChange={setPassword}
                invalid={!!disableError}
              />
            ) : (
              <Input
                id="mfa-disable-password"
                type="password"
                autoComplete="current-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                aria-invalid={disableError ? true : undefined}
              />
            )}
            {disableError ? <FieldError>{disableError}</FieldError> : null}
          </Field>
          <div className="flex gap-2">
            <Button
              type="submit"
              size="sm"
              variant="destructive"
              disabled={(external ? password.length !== 6 : !password) || disable.isPending}
              data-testid="mfa-disable-confirm"
            >
              {disable.isPending ? <Spinner data-icon="inline-start" /> : null}
              {t.settings.mfaDisable}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="ghost"
              onClick={() => {
                setDisabling(false)
                setPassword("")
                disable.reset()
              }}
            >
              {t.common.cancel}
            </Button>
          </div>
        </form>
      ) : setup ? (
        <form onSubmit={submitEnable} className="flex flex-col gap-4">
          <p className="text-sm">{t.settings.mfaScan}</p>
          <div className="flex flex-col gap-4 sm:flex-row sm:items-start">
            <QrImage value={setup.otpauth_url} />
            <div className="flex min-w-0 flex-1 flex-col gap-4">
              <div className="flex flex-col gap-2">
                <span className="text-muted-foreground text-xs">{t.settings.mfaSecret}</span>
                <CodeBlock code={setup.secret} language="text" highlight={false}>
                  <CodeBlockCopyButton labels={{ copy: t.common.copy, copied: t.common.copied }} />
                </CodeBlock>
              </div>
              <Field className="gap-2" data-invalid={enableError ? true : undefined}>
                <FieldLabel htmlFor="mfa-code">{t.settings.mfaCode}</FieldLabel>
                <CodeInput id="mfa-code" value={code} onChange={setCode} invalid={!!enableError} />
                {enableError ? <FieldError>{enableError}</FieldError> : null}
              </Field>
              <div className="flex gap-2">
                <Button type="submit" size="sm" disabled={code.length !== 6 || enable.isPending}>
                  {enable.isPending ? <Spinner data-icon="inline-start" /> : null}
                  {t.settings.mfaEnable}
                </Button>
                <Button type="button" size="sm" variant="outline" onClick={() => setSetup(null)}>
                  {t.common.cancel}
                </Button>
              </div>
            </div>
          </div>
        </form>
      ) : (
        <div>
          <Button type="button" size="sm" onClick={() => start.mutate()} disabled={start.isPending}>
            {start.isPending ? <Spinner data-icon="inline-start" /> : null}
            {t.settings.mfaStart}
          </Button>
        </div>
      )}
    </div>
  )
}
