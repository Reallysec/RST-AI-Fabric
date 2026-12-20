// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQuery } from "@tanstack/react-query"
import { useEffect, useSyncExternalStore } from "react"

import { DEFAULT_PRODUCT_NAME, api, queryKeys, type Branding } from "@/lib/api"

export const DEFAULT_BRANDING: Branding = {
  product_name: DEFAULT_PRODUCT_NAME,
  logo_data_url: "",
  logo_inverse_data_url: "",
  login_logo_data_url: "",
  login_logo_inverse_data_url: "",
  primary_color: "",
  accent_color: "",
  sidebar_style: "",
}

/**
 * Theme color presets shared with RSTNAV (same names, order and values):
 * Tailwind 600 in the light theme, 500 in the dark theme. primary_color holds
 * the preset name; swatch is the literal class so Tailwind generates it.
 */
export const BRAND_PRESETS = [
  { id: "blue", light: "oklch(0.546 0.245 262.881)", dark: "oklch(0.623 0.214 259.815)", swatch: "bg-blue-600" },
  { id: "indigo", light: "oklch(0.511 0.262 276.966)", dark: "oklch(0.585 0.233 277.117)", swatch: "bg-indigo-600" },
  { id: "violet", light: "oklch(0.541 0.281 293.009)", dark: "oklch(0.606 0.25 292.717)", swatch: "bg-violet-600" },
  { id: "green", light: "oklch(0.627 0.194 149.214)", dark: "oklch(0.723 0.219 149.579)", swatch: "bg-green-600" },
  { id: "teal", light: "oklch(0.6 0.118 184.704)", dark: "oklch(0.704 0.14 182.503)", swatch: "bg-teal-600" },
  { id: "orange", light: "oklch(0.646 0.222 41.116)", dark: "oklch(0.705 0.213 47.604)", swatch: "bg-orange-600" },
  { id: "rose", light: "oklch(0.586 0.253 17.585)", dark: "oklch(0.645 0.246 16.439)", swatch: "bg-rose-600" },
] as const

const PRESET_FOREGROUND = "oklch(0.985 0 0)"


// ---------------------------------------------------------------------------
// Live preview: the settings form shows unsaved branding across the whole
// console; it is cleared on save or when the form unmounts.

let preview: Branding | null = null
const listeners = new Set<() => void>()

export function setBrandingPreview(next: Branding | null) {
  preview = next
  listeners.forEach((l) => l())
}

function usePreview() {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l)
      return () => listeners.delete(l)
    },
    () => preview
  )
}

/** Public branding (no auth), or the unsaved preview; defaults while loading or on error. */
export function useBranding(): Branding {
  const branding = useQuery({
    queryKey: queryKeys.branding,
    queryFn: api.branding.get,
    staleTime: 5 * 60_000,
    retry: 1,
  })
  const data = usePreview() ?? branding.data
  return {
    product_name: data?.product_name?.trim() || DEFAULT_PRODUCT_NAME,
    logo_data_url: data?.logo_data_url ?? "",
    logo_inverse_data_url: data?.logo_inverse_data_url ?? "",
    login_logo_data_url: data?.login_logo_data_url ?? "",
    login_logo_inverse_data_url: data?.login_logo_inverse_data_url ?? "",
    primary_color: data?.primary_color ?? "",
    accent_color: data?.accent_color ?? "",
    sidebar_style: data?.sidebar_style === "brand" ? "brand" : "",
  }
}

// ---------------------------------------------------------------------------
// Colors

const STYLE_ID = "brand-primary"
const HEX_RE = /^#[0-9a-fA-F]{6}$/

function rgb(hex: string): [number, number, number] {
  const n = parseInt(hex.slice(1), 16)
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255]
}

function toHex([r, g, b]: [number, number, number]) {
  return "#" + [r, g, b].map((v) => Math.round(v).toString(16).padStart(2, "0")).join("")
}

/** WCAG relative luminance, 0 (black) to 1 (white). */
function luminance(hex: string) {
  const [r, g, b] = rgb(hex).map((v) => {
    const c = v / 255
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

/**
 * The primary color for the dark theme: mixed towards white in 10% steps
 * until it stands out on the dark background (luminance >= 0.12), so a navy
 * or black brand color still gives visible buttons.
 */
function darkVariant(hex: string) {
  let c = rgb(hex)
  for (let i = 0; i < 10 && luminance(toHex(c)) < 0.12; i++) {
    c = c.map((v) => v + (255 - v) * 0.1) as [number, number, number]
  }
  return toHex(c)
}

/** Text color on a background, as RSTNAV's readableOn: dark text above luminance 0.4. */
function fgOn(hex: string) {
  return luminance(hex) > 0.4 ? "oklch(0.205 0 0)" : "oklch(0.985 0 0)"
}

/** Text color on the brand color (presets: white), or "" when no brand color is set. */
export function brandForeground(primary: string) {
  if (BRAND_PRESETS.some((p) => p.id === primary)) return PRESET_FOREGROUND
  return HEX_RE.test(primary) ? fgOn(primary) : ""
}

function primaryVars(c: string, fg: string) {
  return `--primary: ${c}; --primary-foreground: ${fg}; --ring: ${c}; --sidebar-primary: ${c}; --sidebar-primary-foreground: ${fg};`
}

/** CSS custom properties for the branding; "" when nothing is customized. */
function brandingCss(b: Pick<Branding, "primary_color" | "accent_color">) {
  const rules: string[] = []
  const light: string[] = []
  const preset = BRAND_PRESETS.find((p) => p.id === b.primary_color)
  if (preset) {
    // Presets have tuned values per theme; the brand sidebar follows the theme (as in RSTNAV).
    const fg = PRESET_FOREGROUND
    light.push(primaryVars(preset.light, fg), `--brand: ${preset.light}; --brand-foreground: ${fg};`)
    rules.push(`html.dark { ${primaryVars(preset.dark, fg)} --brand: ${preset.dark}; }`)
  } else if (HEX_RE.test(b.primary_color)) {
    const c = b.primary_color
    const fg = fgOn(c)
    const d = darkVariant(c)
    light.push(primaryVars(c, fg))
    // A custom color stays exactly as given for the brand sidebar, in both themes.
    light.push(`--brand: ${c}; --brand-foreground: ${fg};`)
    rules.push(`html.dark { ${primaryVars(d, fgOn(d))} }`)
  }
  if (HEX_RE.test(b.accent_color)) {
    light.push(`--brand-accent: ${b.accent_color};`)
  }
  if (light.length === 0) return ""
  // html:root outranks the :root/.dark defaults in index.css whatever the load order.
  return [`html:root { ${light.join(" ")} }`, ...rules].join("\n")
}

/** Applies the product name to the tab title and the branding to the theme. */
export function BrandingEffects() {
  const {
    product_name: productName,
    primary_color: primary,
    accent_color: accent,
    sidebar_style: sidebarStyle,
    logo_data_url: logo,
  } = useBranding()

  useEffect(() => {
    document.title = productName // the name only, as the sidebar (no "Console" suffix)
  }, [productName])

  // Browser tab icon: the uploaded logo (the square mark of the sidebar), else the bundled one.
  useEffect(() => {
    const link = document.querySelector<HTMLLinkElement>("link[rel~='icon']")
    if (!link) return
    link.dataset.defaultHref ??= link.getAttribute("href") ?? ""
    link.dataset.defaultType ??= link.getAttribute("type") ?? ""
    if (logo) {
      link.href = logo
      link.type = logo.slice(5, logo.indexOf(";")) // data:<mime>;base64,...
    } else {
      link.setAttribute("href", link.dataset.defaultHref)
      link.type = link.dataset.defaultType
    }
  }, [logo])

  useEffect(() => {
    const root = document.documentElement
    if (sidebarStyle === "brand") root.dataset.sidebarStyle = "brand"
    else delete root.dataset.sidebarStyle
    if (HEX_RE.test(accent)) root.dataset.brandAccent = ""
    else delete root.dataset.brandAccent

    const css = brandingCss({ primary_color: primary, accent_color: accent })
    let el = document.getElementById(STYLE_ID) as HTMLStyleElement | null
    if (!css) {
      el?.remove()
      return
    }
    if (!el) {
      el = document.createElement("style")
      el.id = STYLE_ID
      document.head.appendChild(el)
    }
    el.textContent = css
  }, [primary, accent, sidebarStyle])

  return null
}
