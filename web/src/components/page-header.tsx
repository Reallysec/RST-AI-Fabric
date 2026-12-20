// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import type { ReactNode } from "react"

import { formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

export function PageHeader({
  title,
  description,
  badge,
  count,
  actions,
}: {
  title: string
  description?: ReactNode
  badge?: ReactNode
  /** Number of items on a list page, shown next to the title. */
  count?: number
  actions?: ReactNode
}) {
  return (
    <div className="flex flex-col gap-3 @4xl:flex-row @4xl:items-center @4xl:justify-between">
      <div className="flex min-w-0 flex-col gap-0.5">
        <div className="flex flex-wrap items-center gap-2">
          <h1 className="text-lg leading-6 font-semibold tracking-tight" data-testid="page-title">
            {title}
          </h1>
          {count != null ? (
            <span className="text-muted-foreground text-sm tabular-nums" data-testid="page-count">
              <span aria-hidden="true">{formatNumber(count)}</span>
              <span className="sr-only">{t.common.count(formatNumber(count))}</span>
            </span>
          ) : null}
          {badge}
        </div>
        {description ? (
          <p className="text-muted-foreground text-xs">{description}</p>
        ) : null}
      </div>
      {actions ? (
        <div className="flex shrink-0 flex-wrap items-center gap-2" data-testid="page-actions">{actions}</div>
      ) : null}
    </div>
  )
}
