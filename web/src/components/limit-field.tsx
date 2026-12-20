// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import {
  NumberField,
  NumberFieldDecrement,
  NumberFieldGroup,
  NumberFieldIncrement,
  NumberFieldInput,
} from "@/components/reui/number-field"
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field"
import { t } from "@/lib/strings"

/**
 * Non-negative integer input on the ReUI NumberField. With `zeroLabel`, 0 shows
 * as that placeholder (for example "不限" or "关闭") instead of a digit, so the
 * form needs no "0 means unlimited" hint.
 */
export function LimitField({
  id,
  label,
  value,
  onChange,
  step = 1,
  min = 0,
  description,
  decimals = false,
  max,
  grouping = true,
  hideLabel = false,
  zeroLabel,
  unit,
}: {
  id: string
  label: string
  value: number
  onChange: (value: number) => void
  step?: number
  min?: number
  description?: string
  decimals?: boolean
  max?: number
  /** false for identifiers such as ports, which must not render as "18,002". */
  grouping?: boolean
  /** The surrounding row already shows the label (kept for screen readers). */
  hideLabel?: boolean
  /** Placeholder shown when the value is 0. */
  zeroLabel?: string
  /** Unit shown inside the field, e.g. "天" or "元". */
  unit?: string
}) {
  // Base UI mirrors min/step onto a hidden <input type="number">, so native validation
  // would reject values between steps (e.g. 150 with step 100). Forms holding a
  // LimitField validate themselves and set noValidate.
  const descId = description ? `${id}-desc` : undefined
  const isZero = Boolean(zeroLabel) && value === 0
  return (
    <Field className="gap-2">
      <FieldLabel htmlFor={id} className={hideLabel ? "sr-only" : undefined}>{label}</FieldLabel>
      <NumberField
        id={id}
        size="sm"
        value={isZero ? null : value}
        min={min}
        max={max}
        step={step}
        smallStep={decimals ? 0.01 : undefined}
        format={{ maximumFractionDigits: decimals ? 4 : 0, useGrouping: grouping }}
        onValueChange={(next, details) => {
          // From an empty field base-ui only seeds 0 instead of stepping, and 0 maps
          // back to empty here, so "+" / ArrowUp would never move off zeroLabel.
          const key = (details.event as KeyboardEvent | undefined)?.key
          const stepUp =
            details.reason === "increment-press" ||
            (details.reason === "keyboard" && (key === "ArrowUp" || key === "PageUp"))
          onChange(isZero && next === 0 && stepUp ? Math.max(min, step) : (next ?? 0))
        }}
      >
        <NumberFieldGroup>
          <NumberFieldDecrement disabled={isZero} aria-label={t.common.decrease} />
          <NumberFieldInput placeholder={zeroLabel} aria-describedby={descId} />
          {unit ? <span className="text-muted-foreground shrink-0 self-center pe-1 text-xs">{unit}</span> : null}
          <NumberFieldIncrement aria-label={t.common.increase} />
        </NumberFieldGroup>
      </NumberField>
      {description ? <FieldDescription id={descId}>{description}</FieldDescription> : null}
    </Field>
  )
}
