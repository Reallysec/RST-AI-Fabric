// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQuery } from "@tanstack/react-query"

import { Badge } from "@/components/reui/badge"
import { api, queryKeys } from "@/lib/api"
import { t } from "@/lib/strings"

/**
 * The node's agent version, plus a badge when it differs from the signed
 * agent bundled with the gateway (the one nodes auto-update to).
 */
export function AgentVersion({ version, hint = t.nodes.agentBundledHint }: { version?: string; hint?: string }) {
  const system = useQuery({ queryKey: queryKeys.system, queryFn: api.system.get, staleTime: 5 * 60_000 })
  const bundled = system.data?.agent_version
  const differs = !!version && !!bundled && version !== bundled
  return (
    <span className="inline-flex flex-wrap items-center gap-1.5">
      <span>{version || "-"}</span>
      {differs ? (
        <Badge variant="warning-light" title={hint}>
          {t.nodes.agentBundled(bundled)}
        </Badge>
      ) : null}
    </span>
  )
}
