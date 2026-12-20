// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { MonitorIcon, MoonIcon, SunIcon } from "lucide-react"
import { useTheme } from "next-themes"

import { SegmentedControl } from "@/components/segmented-control"
import { t } from "@/lib/strings"

export const THEMES = [
  { value: "light", label: t.user.themeLight, Icon: SunIcon },
  { value: "dark", label: t.user.themeDark, Icon: MoonIcon },
  { value: "system", label: t.user.themeSystem, Icon: MonitorIcon },
]

/** Light / dark / system toggle (login page; the user menu uses a submenu). */
export function ThemeSwitch({ className }: { className?: string }) {
  const { theme, setTheme } = useTheme()
  return (
    <SegmentedControl
      size="sm"
      value={theme ?? "system"}
      onValueChange={setTheme}
      ariaLabel={t.user.theme}
      className={className}
      options={THEMES.map(({ value, label, Icon }) => ({
        value,
        label: <Icon aria-hidden="true" />,
        ariaLabel: label,
        title: label,
      }))}
    />
  )
}
