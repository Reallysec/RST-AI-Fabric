// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { CircleAlertIcon, RefreshCwIcon } from "lucide-react"

import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/reui/alert"
import { Button } from "@/components/ui/button"
import { t } from "@/lib/strings"

/** Inline error for one data region, with Retry. */
export function RegionError({
  error,
  onRetry,
}: {
  error: unknown
  onRetry?: () => void
}) {
  const message = error instanceof Error ? error.message : String(error)
  return (
    <Alert variant="destructive" data-testid="region-error">
      <CircleAlertIcon aria-hidden="true" />
      <AlertTitle>{t.common.loadFailed}</AlertTitle>
      <AlertDescription>{message}</AlertDescription>
      {onRetry ? (
        <AlertAction>
          <Button size="sm" variant="outline" onClick={onRetry} data-testid="region-retry">
            <RefreshCwIcon data-icon="inline-start" aria-hidden="true" />
            {t.common.retry}
          </Button>
        </AlertAction>
      ) : null}
    </Alert>
  )
}
