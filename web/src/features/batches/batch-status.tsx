// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { Badge } from "@/components/reui/badge"
import type { BatchStatus } from "@/lib/api"
import { t } from "@/lib/strings"

export const STATUS_VARIANT = {
  validating: "info-light",
  in_progress: "info-light",
  finalizing: "info-light",
  completed: "success-light",
  failed: "destructive-light",
  expired: "warning-light",
  cancelling: "secondary",
  cancelled: "secondary",
} as const satisfies Record<BatchStatus, string>

const ACTIVE = new Set<BatchStatus>(["validating", "in_progress", "finalizing", "cancelling"])

export const isActive = (status: BatchStatus) => ACTIVE.has(status)

export function BatchStatusBadge({ status }: { status: BatchStatus }) {
  return (
    <Badge variant={STATUS_VARIANT[status]} data-status={status}>
      {t.batches.status[status]}
    </Badge>
  )
}
