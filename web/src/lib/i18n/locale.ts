// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Console locale, chosen once at module load. Switching saves the choice and
// reloads, so strings read at render time never need to re-subscribe.

export type Locale = "zh" | "en"

export const LOCALES: readonly Locale[] = ["zh", "en"]

const STORAGE_KEY = "rst-locale"

// Mirrors the choice for the server, which reads it (before Accept-Language)
// on full-page navigations such as SSO redirects that carry no custom header.
const COOKIE_NAME = "rst_locale"

function writeCookie(value: Locale) {
  try {
    document.cookie = `${COOKIE_NAME}=${value}; Path=/; Max-Age=31536000; SameSite=Lax`
  } catch {
    // cookies blocked: the server falls back to Accept-Language
  }
}

function detectLocale(): Locale {
  try {
    const saved = window.localStorage.getItem(STORAGE_KEY)
    if (saved === "zh" || saved === "en") return saved
  } catch {
    // storage blocked (private mode, sandboxed iframe): fall through
  }
  const lang = typeof navigator !== "undefined" ? navigator.language : ""
  return /^en\b/i.test(lang ?? "") ? "en" : "zh"
}

export const locale: Locale = detectLocale()

/** BCP 47 tag for Intl formatters and <html lang>. */
export const intlLocale = locale === "en" ? "en-US" : "zh-CN"

/** Sent as Accept-Language so the server localizes its error messages. */
export const acceptLanguage = locale === "en" ? "en" : "zh-CN"

if (typeof document !== "undefined") {
  document.documentElement.lang = locale === "en" ? "en" : "zh-CN"
  writeCookie(locale)
}

/** Persists the choice and reloads the page to apply it. */
export function setLocale(next: Locale) {
  if (next === locale) return
  writeCookie(next)
  try {
    window.localStorage.setItem(STORAGE_KEY, next)
  } catch {
    // storage blocked: the reload below falls back to navigator.language
  }
  window.location.reload()
}
