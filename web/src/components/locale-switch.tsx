// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { SegmentedControl } from "@/components/segmented-control"
import { LOCALES, locale, setLocale, type Locale } from "@/lib/i18n/locale"
import { t } from "@/lib/strings"

// Each option is labelled in its own language so it is recognizable from either locale.
const LABEL_LANG = { zh: "zh-CN", en: "en" } as const

/** Chinese / English toggle; choosing a language saves it and reloads. */
export function LocaleSwitch({ className }: { className?: string }) {
  return (
    <SegmentedControl<Locale>
      size="sm"
      value={locale}
      onValueChange={setLocale}
      ariaLabel={t.locale.label}
      className={className}
      options={LOCALES.map((value) => ({ value, label: t.locale[value], lang: LABEL_LANG[value] }))}
    />
  )
}
