// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useRouter, useSearch } from "@tanstack/react-router"
import {
  CpuIcon,
  EyeIcon,
  EyeOffIcon,
  GaugeIcon,
  KeyRoundIcon,
  NetworkIcon,
  ScrollTextIcon,
} from "lucide-react"
import { useEffect, useState, type FormEvent } from "react"
import { useTheme } from "next-themes"
import { toast } from "sonner"

import rstLogoDarkText from "@/assets/rst-logo-dark-text.svg"
import rstLogoLightText from "@/assets/rst-logo-light-text.svg"
import { BrandLogo } from "@/components/brand-logo"
import { LocaleSwitch } from "@/components/locale-switch"
import { ThemeSwitch } from "@/components/theme-switch"
import { Alert, AlertDescription } from "@/components/reui/alert"
import { Button } from "@/components/ui/button"
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group"
import { Item, ItemContent, ItemMedia, ItemTitle } from "@/components/ui/item"
import { Separator } from "@/components/ui/separator"
import { Spinner } from "@/components/ui/spinner"
import { api, ApiError, queryKeys, type User } from "@/lib/api"
import { brandForeground, useBranding } from "@/lib/branding"
import { t } from "@/lib/strings"
import { cn } from "@/lib/utils"

import { WaveDots } from "./wave-dots"

const COPYRIGHT_YEAR = new Date().getFullYear()

// Adapted from ReUI auth-11 (split login with page guides and a dot-field panel).
export function LoginPage() {
  const router = useRouter()
  const search = useSearch({ from: "/login" })
  const queryClient = useQueryClient()
  const [showPassword, setShowPassword] = useState(false)
  const [username, setUsername] = useState("")
  const [password, setPassword] = useState("")
  // SSO / Feishu sign-ins of accounts with TOTP land here with ?mfa_token=<challenge>.
  const [mfaToken, setMfaToken] = useState<string | null>(() =>
    new URLSearchParams(window.location.search).get("mfa_token"),
  )
  const [code, setCode] = useState("")
  const {
    product_name: productName,
    logo_data_url: logo,
    login_logo_data_url: loginLight,
    login_logo_inverse_data_url: loginDark,
  } = useBranding()
  const { resolvedTheme } = useTheme()
  const loginLogo = resolvedTheme === "dark" ? loginDark || loginLight : loginLight || loginDark
  const sso = useQuery({ queryKey: queryKeys.ssoInfo, queryFn: api.sso.info, retry: false })
  // The SSO callback redirects here with ?sso_error=<reason>: show it once, then drop it from the URL.
  const [ssoError] = useState(() => new URLSearchParams(window.location.search).get("sso_error"))
  useEffect(() => {
    const url = new URL(window.location.href)
    if (!url.searchParams.has("sso_error") && !url.searchParams.has("mfa_token")) return
    url.searchParams.delete("sso_error")
    url.searchParams.delete("mfa_token")
    window.history.replaceState(window.history.state, "", url.pathname + url.search + url.hash)
  }, [])

  function finish(user: User) {
    queryClient.setQueryData(queryKeys.me, { user })
    if (user.must_change_password) toast.warning(t.auth.mustChangePassword)
    const target = user.mfa_setup_required || user.must_change_password
      ? "/settings"
      : search.redirect && search.redirect.startsWith("/") && !search.redirect.startsWith("//")
        ? search.redirect
        : "/"
    router.history.push(target)
  }

  const login = useMutation({
    mutationFn: () => api.auth.login(username.trim(), password),
    onSuccess: (data) => {
      if ("mfa_required" in data) {
        setCode("")
        setMfaToken(data.mfa_token)
        return
      }
      finish(data.user)
    },
    onError: () => {},
  })

  const verify = useMutation({
    mutationFn: () => api.auth.mfaVerify(mfaToken ?? "", code),
    onSuccess: (data) => finish(data.user),
    onError: (error) => {
      // The 5-minute MFA token expired: back to the password step.
      if (error instanceof ApiError && error.status === 401 && error.code !== "invalid_code") {
        setMfaToken(null)
      }
    },
  })

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!username.trim() || !password) return
    login.mutate()
  }

  function handleVerify(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!/^\d{6}$/.test(code)) return
    verify.mutate()
  }

  // 429 too_many_attempts: show the server's lockout message as-is.
  const verifyError =
    verify.error instanceof ApiError && verify.error.code === "too_many_attempts"
      ? verify.error.message
      : verify.error instanceof ApiError && verify.error.code === "invalid_code"
      ? t.auth.mfaInvalid
      : verify.error instanceof ApiError && verify.error.status === 401
        ? t.auth.mfaExpired
        : verify.error
          ? verify.error.message
          : null

  const errorMessage =
    login.error instanceof ApiError && login.error.code === "too_many_attempts"
      ? login.error.message
      : login.error instanceof ApiError && login.error.code === "account_disabled"
      ? t.auth.disabled
      : login.error instanceof ApiError && login.error.status === 401
      ? t.auth.invalid
      : login.error
        ? login.error.message
        : null


  return (
    <div className="bg-background relative min-h-svh w-full overflow-x-clip [--frame-pad-x:--spacing(4)] [--frame-pad-y:--spacing(4)] sm:[--frame-pad-x:--spacing(5)] sm:[--frame-pad-y:--spacing(5)] lg:[--frame-pad-x:--spacing(6)] lg:[--frame-pad-y:--spacing(6)] xl:[--frame-pad-x:--spacing(8)] xl:[--frame-pad-y:--spacing(8)]">
      <FrameOverlay />

      <div className="relative px-[var(--frame-pad-x)] py-[var(--frame-pad-y)]">
        <div className="grid min-h-[calc(100svh-(var(--frame-pad-y)*2))] w-full lg:grid-cols-[minmax(0,1fr)_min(40vw,36rem)]">
          <section className="flex min-w-0 flex-col">
            {/* The login logo (Settings → Branding; its dark version in the dark theme), else the
                customer's logo, else the vendor (RST) logo. */}
            <div className="px-5 pt-6 sm:px-8 lg:px-10 xl:px-12">
              {loginLogo ? (
                <img src={loginLogo} alt="" aria-hidden="true" className="h-9 w-auto max-w-60 object-contain" />
              ) : logo ? (
                <BrandLogo />
              ) : (
                <>
                  <img src={rstLogoDarkText} alt="RST" className="h-7 w-auto dark:hidden" />
                  <img src={rstLogoLightText} alt="RST" className="hidden h-7 w-auto dark:block" />
                </>
              )}
            </div>
            <div className="flex flex-1 items-center justify-center px-5 py-10 sm:px-8 lg:px-10 xl:px-12">
              <div className="flex w-full max-w-90 flex-col gap-7">
                <div className="flex flex-col items-center gap-5 text-center sm:gap-6">
                  <div className="flex flex-col gap-2">
                    <h1 className="text-xl font-semibold tracking-tight">
                      {mfaToken ? t.auth.mfaTitle : t.auth.heading(productName)}
                    </h1>
                    {mfaToken ? (
                      <p id="mfa-description" className="text-muted-foreground text-sm text-pretty">{t.auth.mfaDescription}</p>
                    ) : null}
                  </div>
                </div>

                {mfaToken ? (
                  <form className="flex flex-col gap-4" onSubmit={handleVerify}>
                    <Field className="gap-2">
                      <FieldLabel htmlFor="login-code">{t.auth.mfaCode}</FieldLabel>
                      <Input
                        id="login-code"
                        inputMode="numeric"
                        autoComplete="one-time-code"
                        pattern="[0-9]{6}"
                        maxLength={6}
                        placeholder="000000"
                        value={code}
                        onChange={(e) => setCode(e.target.value.replace(/\D/g, "").slice(0, 6))}
                        className="bg-background text-center font-mono tracking-[0.5em]"
                        required
                        autoFocus
                      />
                    </Field>
                    {verifyError ? (
                      <Alert variant="destructive">
                        <AlertDescription>{verifyError}</AlertDescription>
                      </Alert>
                    ) : null}
                    <div className="flex flex-col gap-2">
                      <Button
                        type="submit"
                        className="w-full"
                        disabled={verify.isPending || code.length !== 6}
                      >
                        {verify.isPending ? <Spinner data-icon="inline-start" /> : null}
                        {t.auth.mfaSubmit}
                      </Button>
                      <Button
                        type="button"
                        variant="ghost"
                        className="w-full"
                        onClick={() => {
                          setMfaToken(null)
                          verify.reset()
                        }}
                      >
                        {t.auth.mfaBack}
                      </Button>
                    </div>
                  </form>
                ) : (
                  <>
                    {ssoError ? (
                      <Alert variant="destructive">
                        <AlertDescription>{t.common.withDetail(t.auth.ssoFailed, ssoError)}</AlertDescription>
                      </Alert>
                    ) : null}
                    <form className="flex flex-col gap-4" onSubmit={handleSubmit}>
                      <FieldGroup className="gap-3.5">
                        <Field className="gap-2">
                          <FieldLabel htmlFor="login-username">{t.auth.username}</FieldLabel>
                          <Input
                            id="login-username"
                            type="text"
                            autoComplete="username"
                            placeholder={sso.data?.first_run ? t.auth.usernamePlaceholder : undefined}
                            value={username}
                            onChange={(e) => setUsername(e.target.value)}
                            className="bg-background"
                            required
                            autoFocus
                          />
                        </Field>

                        <Field className="gap-2">
                          <FieldLabel htmlFor="login-password">{t.auth.password}</FieldLabel>
                          <InputGroup className="bg-background w-full">
                            <InputGroupInput
                              id="login-password"
                              type={showPassword ? "text" : "password"}
                              autoComplete="current-password"
                              value={password}
                              onChange={(e) => setPassword(e.target.value)}
                              required
                            />
                            <InputGroupAddon align="inline-end">
                              <InputGroupButton
                                type="button"
                                size="icon-xs"
                                className="text-muted-foreground hover:text-foreground"
                                aria-label={showPassword ? t.auth.hidePassword : t.auth.showPassword}
                                aria-pressed={showPassword}
                                onClick={() => setShowPassword((value) => !value)}
                              >
                                {showPassword ? (
                                  <EyeOffIcon aria-hidden="true" className="size-4" />
                                ) : (
                                  <EyeIcon aria-hidden="true" className="size-4" />
                                )}
                              </InputGroupButton>
                            </InputGroupAddon>
                          </InputGroup>
                        </Field>
                      </FieldGroup>

                      {errorMessage ? (
                        <Alert
                          variant="destructive"
                          className="animate-in fade-in duration-200 ease-[cubic-bezier(0.22,1,0.36,1)] motion-reduce:animate-none"
                        >
                          <AlertDescription>{errorMessage}</AlertDescription>
                        </Alert>
                      ) : null}

                      <Button type="submit" className="w-full" disabled={login.isPending}>
                        {login.isPending ? (
                          <>
                            <Spinner data-icon="inline-start" />
                            {t.auth.submitting}
                          </>
                        ) : (
                          t.auth.submit
                        )}
                      </Button>
                    </form>

                    {sso.data?.enabled || sso.data?.feishu?.enabled ? (
                      <>
                        <div className="flex items-center gap-3">
                          <Separator className="flex-1" />
                          <span className="text-muted-foreground text-xs">{t.auth.or}</span>
                          <Separator className="flex-1" />
                        </div>
                        <div
                          className={
                            sso.data.enabled && sso.data.feishu?.enabled
                              ? "grid gap-3 sm:grid-cols-2"
                              : "grid gap-3"
                          }
                        >
                          {sso.data.feishu?.enabled ? (
                            <Button
                              type="button"
                              variant="outline"
                              className="w-full"
                              onClick={() => {
                                // Full navigation: QR / authorize page (or silent login inside Feishu).
                                window.location.href = "/api/auth/feishu/start"
                              }}
                            >
                              {sso.data.feishu.display_name || t.settings.feishuDisplayNamePlaceholder}
                            </Button>
                          ) : null}
                          {sso.data.enabled ? (
                            <Button
                              type="button"
                              variant="outline"
                              className="w-full"
                              onClick={() => {
                                // Full navigation: the server 302s to the identity provider.
                                window.location.href = "/api/auth/sso/start"
                              }}
                            >
                              <KeyRoundIcon aria-hidden="true" data-icon="inline-start" />
                              {sso.data.display_name || t.settings.ssoDisplayNamePlaceholder}
                            </Button>
                          ) : null}
                        </div>
                      </>
                    ) : null}
                  </>
                )}

                {sso.data?.first_run ? (
                  <p className="text-muted-foreground text-center text-xs text-pretty">
                    {t.auth.firstRunHint}
                  </p>
                ) : null}
              </div>
            </div>

            <footer className="flex flex-col-reverse items-center gap-3 px-5 pb-6 sm:flex-row sm:justify-between sm:px-8 lg:px-10 xl:px-12">
              <p className="text-muted-foreground text-xs">
                © {COPYRIGHT_YEAR} {t.auth.company}
              </p>
              <div className="flex items-center gap-2">
                <LocaleSwitch />
                <ThemeSwitch />
              </div>
            </footer>
          </section>

          <ProductPanel />
        </div>
      </div>
    </div>
  )
}

// Page-wide hairline guides with corner squares (ReUI auth-11).
function FrameOverlay() {
  const corner =
    "bg-background absolute z-10 size-1.75 border border-black/10 dark:border-white/10"
  return (
    <div aria-hidden="true" className="pointer-events-none absolute inset-0 overflow-hidden">
      <div className="absolute inset-x-0 top-[var(--frame-pad-y)] h-px bg-black/10 dark:bg-white/10" />
      <div className="absolute inset-x-0 bottom-[var(--frame-pad-y)] h-px bg-black/10 dark:bg-white/10" />
      <div className="absolute inset-y-0 left-[var(--frame-pad-x)] w-px bg-black/10 dark:bg-white/10" />
      <div className="absolute inset-y-0 right-[var(--frame-pad-x)] w-px bg-black/10 dark:bg-white/10" />
      <div className={`${corner} top-[var(--frame-pad-y)] left-[var(--frame-pad-x)] -translate-x-1/2 -translate-y-1/2`} />
      <div className={`${corner} top-[var(--frame-pad-y)] right-[var(--frame-pad-x)] translate-x-1/2 -translate-y-1/2`} />
      <div className={`${corner} bottom-[var(--frame-pad-y)] left-[var(--frame-pad-x)] -translate-x-1/2 translate-y-1/2`} />
      <div className={`${corner} right-[var(--frame-pad-x)] bottom-[var(--frame-pad-y)] translate-x-1/2 translate-y-1/2`} />
    </div>
  )
}

const FEATURES = [
  { icon: NetworkIcon, text: () => t.auth.panel.unified },
  { icon: GaugeIcon, text: () => t.auth.panel.quota },
  { icon: ScrollTextIcon, text: () => t.auth.panel.audit },
  { icon: CpuIcon, text: () => t.auth.panel.gpu },
]

// Right-hand panel over the twinkling dot field. Product copy only (no
// images or external assets): the console runs on air-gapped networks.
// With a brand color set it is filled with it (a gradient made with
// color-mix, as RSTNAV's login card), with the accent strip and the
// inverse logo; without one it stays neutral.
function ProductPanel() {
  const {
    product_name: productName,
    primary_color: primary,
    logo_data_url: logo,
    logo_inverse_data_url: logoInverse,
  } = useBranding()
  const fg = brandForeground(primary)
  const branded = fg !== ""
  const mark = logoInverse || logo
  return (
    <aside
      className={cn("relative hidden min-w-0 overflow-hidden lg:block", branded ? "text-(--brand-foreground)" : "bg-muted/35")}
      style={
        branded
          ? { background: "linear-gradient(150deg, var(--brand), color-mix(in oklch, var(--brand) 70%, black))" }
          : undefined
      }
    >
      <div aria-hidden="true" className="absolute inset-y-0 left-0 w-px bg-black/10 dark:bg-white/10" />
      <div aria-hidden="true" className="absolute inset-0 overflow-hidden">
        <WaveDots
          key={fg || "neutral"}
          color={fg || undefined}
          className="text-muted-foreground [mask-image:radial-gradient(86%_76%_at_50%_46%,black,transparent)]"
        />
      </div>

      {branded && mark ? (
        <img src={mark} alt="" aria-hidden="true" className="absolute top-12 left-10 h-9 w-auto max-w-48 object-contain xl:left-12" />
      ) : null}

      <div className="relative flex h-full flex-col px-10 py-12 xl:px-12">
        <div className="mx-auto flex w-full max-w-md flex-1 flex-col justify-center gap-8">
          <div className="flex flex-col gap-3">
            {branded ? (
              <span aria-hidden="true" className="h-1 w-10 rounded-full bg-(--brand-accent,var(--brand-foreground))" />
            ) : null}
            <span className={cn("text-xs font-medium", branded ? "opacity-80" : "text-muted-foreground")}>{productName}</span>
            <h2 className="text-2xl leading-[1.3] font-semibold tracking-tight text-balance">
              {t.auth.panel.title}
            </h2>
            <p className={cn("text-sm", branded ? "opacity-80" : "text-muted-foreground")}>{t.auth.panel.description}</p>
          </div>

          <ul className="flex flex-col gap-1">
            {FEATURES.map(({ icon: Icon, text }) => (
              <li key={text()}>
                <Item size="sm" className="px-0">
                  <ItemMedia
                    variant="icon"
                    className={cn(
                      "size-8 rounded-md border",
                      branded
                        ? "border-[color-mix(in_oklch,var(--brand-foreground)_24%,transparent)] bg-[color-mix(in_oklch,var(--brand-foreground)_12%,transparent)] text-inherit"
                        : "bg-background"
                    )}
                  >
                    <Icon aria-hidden="true" />
                  </ItemMedia>
                  <ItemContent>
                    <ItemTitle className="font-normal">{text()}</ItemTitle>
                  </ItemContent>
                </Item>
              </li>
            ))}
          </ul>
        </div>
      </div>
    </aside>
  )
}
