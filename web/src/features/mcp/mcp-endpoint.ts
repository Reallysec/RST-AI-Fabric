// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

/** Address clients use to reach a registered MCP server through the gateway. */
export function mcpEndpoint(name: string) {
  return `${window.location.origin}/mcp/${name}`
}
