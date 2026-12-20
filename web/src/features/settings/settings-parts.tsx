// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Shared settings layout, adapted from the ReUI settings-3 / profile-1 blocks:
// a Frame card whose panel is a stack of rows, each row pairing a title and a
// one-line explanation (left) with its control (right), and an optional footer.
import type { ReactNode } from "react"

import { Frame, FrameDescription, FrameFooter, FrameHeader, FramePanel, FrameTitle } from "@/components/reui/frame"
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldGroup,
  FieldLabel,
  FieldSeparator,
  FieldTitle,
} from "@/components/ui/field"
import { cn } from "@/lib/utils"

export function SettingsCard({
  title,
  description,
  actions,
  footer,
  children,
  plain,
}: {
  title: string
  description?: ReactNode
  /** Rendered on the right of the header. */
  actions?: ReactNode
  /** Right-aligned buttons under the panel (save / reset). */
  footer?: ReactNode
  children?: ReactNode
  /** Panel content is not a list of SettingRow (adds normal padding). */
  plain?: boolean
}) {
  return (
    <Frame className="w-full">
      <FrameHeader className="flex-row items-start justify-between gap-4 px-2! py-2.5!">
        <div className="flex min-w-0 flex-col gap-0.5">
          <FrameTitle>{title}</FrameTitle>
          {description ? <FrameDescription className="text-xs">{description}</FrameDescription> : null}
        </div>
        {actions ? <div className="flex shrink-0 items-center gap-2">{actions}</div> : null}
      </FrameHeader>
      {children ? (
        <FramePanel className={plain ? undefined : "p-0"}>
          {plain ? children : <FieldGroup className="gap-0">{children}</FieldGroup>}
        </FramePanel>
      ) : null}
      {footer ? <FrameFooter className="flex flex-row flex-wrap justify-end gap-2 px-2! py-2.5!">{footer}</FrameFooter> : null}
    </Frame>
  )
}

export function SettingRow({
  title,
  description,
  labelFor,
  children,
  last,
  stacked,
  wide,
}: {
  title: string
  description?: ReactNode
  /** id of the control, so the title becomes its <label>. */
  labelFor?: string
  children: ReactNode
  last?: boolean
  /** Control goes under the title (long inputs, previews). */
  stacked?: boolean
  /** Wider control column. */
  wide?: boolean
}) {
  const descId = description && labelFor ? `${labelFor}-desc` : undefined
  return (
    <>
      {/* The row is a labelled group, so its description is read with the control. */}
      <Field
        orientation={stacked ? "vertical" : "responsive"}
        className="gap-4 px-4 py-4"
        aria-labelledby={labelFor ? `${labelFor}-title` : undefined}
        aria-describedby={descId}
      >
        <div className="flex min-w-0 flex-1 flex-col gap-0.5 @md/field-group:max-w-sm">
          {labelFor ? (
            <FieldLabel htmlFor={labelFor} id={`${labelFor}-title`}>{title}</FieldLabel>
          ) : (
            <FieldTitle>{title}</FieldTitle>
          )}
          {description ? <FieldDescription id={descId} className="text-xs">{description}</FieldDescription> : null}
        </div>
        <FieldContent
          className={cn(
            "min-w-0",
            stacked ? "w-full" : wide ? "@md/field-group:w-[26rem]" : "@md/field-group:w-78"
          )}
        >
          {children}
        </FieldContent>
      </Field>
      {last ? null : <FieldSeparator />}
    </>
  )
}
