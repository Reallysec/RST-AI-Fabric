// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQuery } from "@tanstack/react-query"

import { RegionError } from "@/components/region-error"
import { Alert, AlertDescription, AlertTitle } from "@/components/reui/alert"
import { Badge } from "@/components/reui/badge"
import { CodeBlock, CodeBlockCopyButton } from "@/components/reui/code-block/code-block"
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { api, type McpServer } from "@/lib/api"
import { formatMs } from "@/lib/format"
import { t } from "@/lib/strings"

import { mcpEndpoint } from "./mcp-endpoint"

const KEY = "sk-rst-..."
const copyLabels = { copy: t.common.copy, copied: t.common.copied }

export function McpConnectDialog({ server, onClose }: { server: McpServer | null; onClose: () => void }) {
  const url = mcpEndpoint(server?.name ?? "")
  const claude = `claude mcp add --transport http ${server?.name} ${url} \\
  --header "Authorization: Bearer ${KEY}"`
  const generic = JSON.stringify(
    { mcpServers: { [server?.name ?? ""]: { type: "http", url, headers: { Authorization: `Bearer ${KEY}` } } } },
    null,
    2
  )
  return (
    <Dialog open={server !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-2xl" data-testid="mcp-connect">
        <DialogHeader>
          <DialogTitle>{server ? t.mcp.connectTitle(server.name) : ""}</DialogTitle>
          <DialogDescription>{t.integration.keyHint}</DialogDescription>
        </DialogHeader>
        <Tabs defaultValue="claude" className="min-w-0 gap-3">
          <TabsList>
            <TabsTrigger value="claude">Claude Code</TabsTrigger>
            <TabsTrigger value="generic">{t.mcp.generic}</TabsTrigger>
          </TabsList>
          <TabsContent value="claude" className="min-w-0">
            <CodeBlock code={claude} language="bash" wrap>
              <CodeBlockCopyButton labels={copyLabels} />
            </CodeBlock>
          </TabsContent>
          <TabsContent value="generic" className="flex min-w-0 flex-col gap-2">
            <CodeBlock code={generic} language="json" wrap>
              <CodeBlockCopyButton labels={copyLabels} />
            </CodeBlock>
            <p className="text-muted-foreground text-xs">{t.mcp.genericHint}</p>
          </TabsContent>
        </Tabs>
      </DialogContent>
    </Dialog>
  )
}

export function McpTestDialog({ server, onClose }: { server: McpServer | null; onClose: () => void }) {
  return (
    <Dialog open={server !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-2xl" data-testid="mcp-test">
        <DialogHeader>
          <DialogTitle>{server ? t.mcp.testTitle(server.name) : ""}</DialogTitle>
        </DialogHeader>
        {server ? <TestResult server={server} /> : null}
      </DialogContent>
    </Dialog>
  )
}

function TestResult({ server }: { server: McpServer }) {
  // Runs once each time the dialog opens.
  const test = useQuery({
    queryKey: ["mcp", "test", server.id],
    queryFn: () => api.mcp.test(server.id),
    gcTime: 0,
    staleTime: Infinity,
    retry: false,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
  })
  if (test.isError) return <RegionError error={test.error} onRetry={() => test.refetch()} />
  if (test.isPending) return <Skeleton className="h-32 w-full" />
  const result = test.data
  if (!result.ok) {
    return (
      <Alert variant="destructive">
        <AlertTitle>{t.mcp.testFailed}</AlertTitle>
        <AlertDescription className="break-words">{result.error}</AlertDescription>
      </Alert>
    )
  }
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <p className="text-muted-foreground text-sm">
        {t.mcp.testOk(formatMs(result.latency_ms))}
        {result.protocol_version ? ` · MCP ${result.protocol_version}` : ""}
      </p>
      {result.tools.length === 0 ? (
        <p className="text-sm">{t.mcp.noTools}</p>
      ) : (
        <ul className="flex max-h-[50svh] flex-col divide-y overflow-y-auto rounded-md border">
          {result.tools.map((tool) => (
            <li key={tool.name} className="flex flex-col gap-0.5 px-3 py-2">
              <span className="flex items-center gap-2">
                <span className="font-mono text-xs font-medium break-all">{tool.name}</span>
                {server.allowed_tools && !server.allowed_tools.includes(tool.name) ? (
                  <Badge variant="secondary">{t.mcp.notAllowed}</Badge>
                ) : null}
              </span>
              {tool.description ? (
                <span className="text-muted-foreground line-clamp-2 text-xs">{tool.description}</span>
              ) : null}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}
