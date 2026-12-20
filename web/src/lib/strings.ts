// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// All console copy lives in the per-locale dictionaries under ./i18n; this
// module picks one at load time so call sites keep importing `t` from here.

import { en } from "@/lib/i18n/en"
import { locale } from "@/lib/i18n/locale"
import { zh, type Dict } from "@/lib/i18n/zh"

export { locale, setLocale, type Locale } from "@/lib/i18n/locale"
export type { Dict }

export const t: Dict = locale === "en" ? en : zh

/** Labels handed to the ReUI data-grid. */
export const dataGridLabels = t.dataGridLabels

/** Labels handed to the ReUI filters bar. */
export const filterLabels = t.filterLabels

export const filterOperatorLabels = t.filterOperatorLabels
