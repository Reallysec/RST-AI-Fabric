// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { Radio } from "@base-ui/react/radio"
import { RadioGroup } from "@base-ui/react/radio-group"
import type { ReactNode } from "react"

import { cn } from "@/lib/utils"

export type SegmentedOption<T extends string> = {
  value: T
  label: ReactNode
  /** Accessible name when `label` is only an icon. */
  ariaLabel?: string
  title?: string
  lang?: string
}

/**
 * Single choice among 2–4 options shown side by side, replacing a select or a
 * "choose one" hint. A radio group underneath: arrow keys move the choice,
 * and the selected option carries aria-checked / data-checked.
 */
export function SegmentedControl<T extends string>({
  value,
  onValueChange,
  options,
  ariaLabel,
  ariaLabelledBy,
  id,
  size = "default",
  disabled,
  className,
  testId,
}: {
  value: T
  onValueChange: (value: T) => void
  options: SegmentedOption<T>[]
  ariaLabel?: string
  ariaLabelledBy?: string
  id?: string
  /** "sm": pill toggles in toolbars; "default": form controls, input height. */
  size?: "sm" | "default"
  disabled?: boolean
  className?: string
  testId?: string
}) {
  return (
    <RadioGroup
      id={id}
      value={value}
      onValueChange={(v) => onValueChange(v as T)}
      aria-label={ariaLabel}
      aria-labelledby={ariaLabelledBy}
      disabled={disabled}
      data-testid={testId}
      className={cn(
        "bg-muted/60 inline-flex w-fit items-center gap-0.5 p-0.5",
        size === "sm" ? "rounded-full" : "rounded-md",
        className
      )}
    >
      {options.map((o) => (
        <Radio.Root
          key={o.value}
          value={o.value}
          aria-label={o.ariaLabel}
          title={o.title}
          lang={o.lang}
          className={cn(
            "text-muted-foreground hover:text-foreground inline-flex cursor-pointer items-center justify-center gap-1.5 whitespace-nowrap outline-none transition-colors",
            "focus-visible:ring-ring/50 focus-visible:ring-2",
            "data-checked:bg-background data-checked:text-foreground data-checked:shadow-sm",
            "data-disabled:cursor-not-allowed data-disabled:opacity-50",
            "[&_svg]:size-3.5 [&_svg]:shrink-0",
            size === "sm" ? "h-6 min-w-6 rounded-full px-2 text-xs" : "h-7 rounded-[5px] px-3 text-sm"
          )}
        >
          {o.label}
        </Radio.Root>
      ))}
    </RadioGroup>
  )
}
