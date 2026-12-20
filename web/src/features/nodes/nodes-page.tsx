// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { KeyRoundIcon, MoreHorizontalIcon, PlusIcon, ServerIcon, Trash2Icon, TriangleAlertIcon } from "lucide-react"
import { useEffect, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { ConfirmDeleteDialog } from "@/components/confirm-delete-dialog"
import { PageHeader } from "@/components/page-header"
import { SegmentedControl } from "@/components/segmented-control"
import { RegionError } from "@/components/region-error"
import { Alert, AlertDescription } from "@/components/reui/alert"
import { Badge } from "@/components/reui/badge"
import {
  CodeBlock,
  CodeBlockCopyButton,
  CodeBlockHeader,
  CodeBlockTitle,
} from "@/components/reui/code-block/code-block"
import {
  Frame,
  FrameDescription,
  FrameHeader,
  FramePanel,
  FrameTitle,
} from "@/components/reui/frame"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty"
import { Field, FieldError, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Spinner } from "@/components/ui/spinner"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { api, queryKeys, type FabricNode } from "@/lib/api"
import { formatRelative } from "@/lib/format"
import { t } from "@/lib/strings"

import { ClusterGpus } from "./cluster-panel"
import { DeploymentsPanel } from "./deployments-panel"
import { GpuLine, gpuNames } from "./gpu-panel"

const copyLabels = { copy: t.common.copy, copied: t.common.copied }

function NodeCard({ node, onDelete, onRegenerate }: { node: FabricNode; onDelete: () => void; onRegenerate: () => void }) {
  const info = node.info ?? ({} as FabricNode["info"])
  const gpus = info.gpus ?? []
  const seen = node.last_seen_at ? t.nodes.lastSeen(formatRelative(node.last_seen_at)) : t.nodes.never
  return (
    <Frame dense className="h-full w-full min-w-0" data-testid="node-card" data-online={node.online} data-manage={Boolean(info.manage)}>
      <FrameHeader className="flex-row items-start justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-0.5">
          <div className="flex items-center gap-2">
            <FrameTitle className="truncate text-base font-semibold">
              <Link to="/nodes/$nodeId" params={{ nodeId: node.id }} className="hover:underline">
                {node.name}
              </Link>
            </FrameTitle>
            {node.online ? (
              <Badge variant="success-light">{t.nodes.online}</Badge>
            ) : (
              <Badge variant="destructive-light">{t.nodes.offline}</Badge>
            )}
            {info.pending ? <Badge variant="warning-light">{t.nodes.pending.badge}</Badge> : null}
          </div>
          <FrameDescription className="truncate text-xs">
            {(info.cluster
              ? [`Kubernetes ${info.cluster.version}`, info.cluster.namespace, node.online ? "" : seen]
              : [gpus.length ? gpuNames(gpus) : t.nodes.noGpus, node.agent_ip, node.online ? "" : seen]
            )
              .filter(Boolean)
              .join(" · ")}
          </FrameDescription>
        </div>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button type="button" variant="ghost" size="icon-sm" aria-label={t.common.actionsFor(node.name)} data-testid="node-actions" />
            }
          >
            <MoreHorizontalIcon aria-hidden="true" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-32">
            <DropdownMenuItem data-testid="node-token" onClick={onRegenerate}>
              <KeyRoundIcon aria-hidden="true" />
              {t.nodes.regenerate.action}
            </DropdownMenuItem>
            <DropdownMenuItem variant="destructive" data-testid="node-delete" onClick={onDelete}>
              <Trash2Icon aria-hidden="true" />
              {t.common.delete}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </FrameHeader>
      <FramePanel className="@container flex flex-col gap-3">
        {info.error ? (
          <Alert variant="warning">
            <TriangleAlertIcon aria-hidden="true" />
            <AlertDescription>{info.error}</AlertDescription>
          </Alert>
        ) : null}
        {!node.online ? <p className="text-muted-foreground text-sm">{t.nodes.noLiveData}</p> : null}
        {node.online && info.cluster ? <ClusterGpus pools={info.cluster.gpus} /> : null}
        {(node.online ? gpus : []).map((gpu) => (
          <GpuLine key={gpu.uuid || gpu.index} gpu={gpu} online showName={new Set(gpus.map((g) => g.name)).size > 1} />
        ))}
      </FramePanel>
    </Frame>
  )
}

/** Adds a node, or with `regenerate` gives an existing one a new token. */
function AddNodeDialog({ open, regenerate, onOpenChange }: { open: boolean; regenerate?: FabricNode | null; onOpenChange: (o: boolean) => void }) {
  const queryClient = useQueryClient()
  const [name, setName] = useState("")
  const [touched, setTouched] = useState(false)
  const [token, setToken] = useState<string | null>(null)
  const [kind, setKind] = useState<"server" | "cluster">("server")

  useEffect(() => {
    if (open) {
      setName("")
      setTouched(false)
      setToken(null)
      setKind(regenerate?.info?.cluster ? "cluster" : "server")
    }
  }, [open, regenerate])

  const create = useMutation({
    mutationFn: (): Promise<{ token: string }> => (regenerate ? api.nodes.regenerateToken(regenerate.id) : api.nodes.create(name.trim())),
    onSuccess: (res) => {
      queryClient.invalidateQueries({ queryKey: queryKeys.nodes })
      setToken(res.token)
      toast.success(regenerate ? t.nodes.regenerate.done : t.nodes.form.created)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    setTouched(true)
    if (regenerate || name.trim()) create.mutate()
  }

  const origin = window.location.origin
  const run = token
    ? `RST_FABRIC_SERVER=${origin} RST_FABRIC_NODE_TOKEN=${token} ./rst-ai-fabric-agent`
    : ""
  // Keep in sync with deploy/rst-ai-fabric-agent.service. StateDirectory is
  // required: the agent stages signed self-updates in $STATE_DIRECTORY and
  // turns auto-update off without it.
  const unit = token
    ? `[Unit]
Description=RST AI Fabric GPU node agent
After=network-online.target
Wants=network-online.target

[Service]
# RST_FABRIC_SERVER and RST_FABRIC_NODE_TOKEN (mode 0600: unit files can be read by everyone)
EnvironmentFile=/etc/rst-ai-fabric-agent.env
# Remote vLLM management (requires Docker + NVIDIA Container Toolkit; the agent user must be in the docker group):
#Environment=RST_FABRIC_AGENT_MANAGE=1
#Environment=RST_FABRIC_ALLOWED_IMAGES=vllm/vllm-openai,vllm/vllm-openai-rocm,lmsysorg/sglang,nvcr.io/nvidia/tensorrt-llm/release
#Environment=RST_FABRIC_HF_CACHE=/data/hf-cache
#Environment=RST_FABRIC_ADVERTISE_HOST=10.0.0.5
# Auto-update from the gateway is on by default (signed binaries only); set to 0 to turn it off.
#Environment=RST_FABRIC_AGENT_AUTO_UPDATE=0
ExecStart=/usr/local/bin/rst-ai-fabric-agent
Restart=always
RestartSec=10
# With remote management, replace DynamicUser with a user in the docker group, e.g. User=fabric-agent
DynamicUser=yes
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
# Writable state directory (/var/lib/rst-ai-fabric-agent, passed as $STATE_DIRECTORY):
# auto-updated agent binaries are staged here; the binary in /usr/local/bin stays read-only
# and execs a newer, signature-verified staged binary on start.
StateDirectory=rst-ai-fabric-agent
StateDirectoryMode=0700

[Install]
WantedBy=multi-user.target`
    : ""
  // The chart's defaults fit a gateway in the same cluster.
  const helm = (outside: boolean) =>
    [
      "helm upgrade --install rst-ai-fabric-models helm/rst-ai-fabric-cluster",
      "-n rst-ai-fabric-models --create-namespace",
      `--set server=${origin}`,
      `--set token=${token}`,
      "--set storage.cacheClaim=MODEL_PVC",
      ...(outside ? ["--set service.type=NodePort", "--set service.address=CLUSTER_NODE_IP"] : []),
    ].join(" \\\n  ")
  const nameError = touched && !name.trim() ? t.nodes.form.nameRequired : null
  const install = `install -m 600 /dev/null /etc/rst-ai-fabric-agent.env
cat > /etc/rst-ai-fabric-agent.env <<'EOF'
RST_FABRIC_SERVER=${origin}
RST_FABRIC_NODE_TOKEN=${token}
EOF
install -m 755 rst-ai-fabric-agent /usr/local/bin/
systemctl daemon-reload
systemctl enable --now rst-ai-fabric-agent`

  return (
    <Dialog open={open} onOpenChange={onOpenChange} disablePointerDismissal={token !== null}>
      <DialogContent className={token ? "sm:max-w-2xl" : "sm:max-w-md"}>
        {token ? (
          <>
            <DialogHeader>
              <DialogTitle>{t.nodes.token.title}</DialogTitle>
              <DialogDescription>{kind === "cluster" ? t.nodes.token.clusterDescription : t.nodes.token.description}</DialogDescription>
            </DialogHeader>
            <div className="flex max-h-[calc(100svh-12rem)] min-w-0 flex-col gap-4 overflow-y-auto">
              <CodeBlock code={token} language="text" highlight={false} wrap>
                <CodeBlockHeader>
                  <CodeBlockTitle>{t.nodes.token.label}</CodeBlockTitle>
                  <CodeBlockCopyButton className="ml-auto" labels={copyLabels} />
                </CodeBlockHeader>
              </CodeBlock>
              {kind === "cluster" ? (
                <Tabs defaultValue="inside" className="min-w-0 gap-3">
                  <TabsList>
                    <TabsTrigger value="inside">{t.nodes.token.gatewayInside}</TabsTrigger>
                    <TabsTrigger value="outside">{t.nodes.token.gatewayOutside}</TabsTrigger>
                  </TabsList>
                  {(["inside", "outside"] as const).map((where) => (
                    <TabsContent key={where} value={where} className="min-w-0">
                      <CodeBlock code={helm(where === "outside")} language="bash" wrap>
                        <CodeBlockCopyButton labels={copyLabels} />
                      </CodeBlock>
                    </TabsContent>
                  ))}
                </Tabs>
              ) : (
                /* systemd is the recommended way, so it comes first. */
                <Tabs defaultValue="systemd" className="min-w-0 gap-3">
                  <TabsList>
                    <TabsTrigger value="systemd">{t.nodes.token.systemd}</TabsTrigger>
                    <TabsTrigger value="run">{t.nodes.token.run}</TabsTrigger>
                  </TabsList>
                  <TabsContent value="systemd" className="flex min-w-0 flex-col gap-3">
                    <CodeBlock code={unit} language="ini">
                      <CodeBlockHeader>
                        <CodeBlockTitle className="font-mono">/etc/systemd/system/rst-ai-fabric-agent.service</CodeBlockTitle>
                        <CodeBlockCopyButton className="ml-auto" labels={copyLabels} />
                      </CodeBlockHeader>
                    </CodeBlock>
                    <CodeBlock code={install} language="bash">
                      <CodeBlockCopyButton labels={copyLabels} />
                    </CodeBlock>
                  </TabsContent>
                  <TabsContent value="run" className="min-w-0">
                    <CodeBlock code={run} language="bash" wrap>
                      <CodeBlockCopyButton labels={copyLabels} />
                    </CodeBlock>
                  </TabsContent>
                </Tabs>
              )}
            </div>
            <DialogFooter>
              <Button type="button" onClick={() => onOpenChange(false)} data-testid="node-token-done">
                {t.nodes.token.done}
              </Button>
            </DialogFooter>
          </>
        ) : (
          <form onSubmit={submit} className="flex flex-col gap-4">
            <DialogHeader>
              <DialogTitle>{regenerate ? t.nodes.regenerate.title(regenerate.name) : t.nodes.form.title}</DialogTitle>
              {regenerate ? <DialogDescription>{t.nodes.regenerate.description}</DialogDescription> : null}
            </DialogHeader>
            {regenerate ? null : (
            <>
            <SegmentedControl
              value={kind}
              onValueChange={setKind}
              options={[
                { value: "server", label: t.nodes.form.kindServer },
                { value: "cluster", label: t.nodes.form.kindCluster },
              ]}
              ariaLabel={t.nodes.form.kind}
              testId="node-kind"
            />
            <Field className="gap-2" data-invalid={nameError ? true : undefined}>
              <FieldLabel htmlFor="node-name">{t.nodes.form.name}</FieldLabel>
              <Input
                id="node-name"
                value={name}
                placeholder={kind === "cluster" ? t.nodes.form.clusterPlaceholder : t.nodes.form.namePlaceholder}
                maxLength={64}
                onChange={(e) => setName(e.target.value)}
                aria-invalid={nameError ? true : undefined}
                autoFocus
              />
              {nameError ? <FieldError>{nameError}</FieldError> : null}
            </Field>
            </>
            )}
            <DialogFooter>
              <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                {t.common.cancel}
              </Button>
              <Button type="submit" disabled={create.isPending}>
                {create.isPending ? <Spinner data-icon="inline-start" /> : null}
                {regenerate ? t.nodes.regenerate.action : t.common.create}
              </Button>
            </DialogFooter>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}

export function NodesPage() {
  const queryClient = useQueryClient()
  const me = useQuery({ queryKey: queryKeys.me, queryFn: api.auth.me })
  const isAdmin = me.data?.user.role === "admin"
  const nodes = useQuery({
    queryKey: queryKeys.nodes,
    queryFn: api.nodes.list,
    enabled: isAdmin,
    refetchInterval: 15_000,
  })
  const [adding, setAdding] = useState(false)
  const [regenerating, setRegenerating] = useState<FabricNode | null>(null)
  const [deleting, setDeleting] = useState<FabricNode | null>(null)

  const remove = useMutation({
    mutationFn: (n: FabricNode) => api.nodes.remove(n.id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.nodes })
      queryClient.invalidateQueries({ queryKey: queryKeys.deployments })
      setDeleting(null)
      toast.success(t.common.deleted)
    },
    onError: (error) => {
      toast.error(t.common.requestFailed, { description: error.message })
      setDeleting(null)
    },
  })

  if (me.isSuccess && !isAdmin) {
    return (
      <Empty className="min-h-[60svh]">
        <EmptyHeader>
          <EmptyTitle>{t.errors.notFoundTitle}</EmptyTitle>
          <EmptyDescription>{t.errors.notFoundDescription}</EmptyDescription>
        </EmptyHeader>
      </Empty>
    )
  }

  const addButton = (
    <Button type="button" size="sm" onClick={() => setAdding(true)}>
      <PlusIcon data-icon="inline-start" aria-hidden="true" />
      {t.nodes.add}
    </Button>
  )
  const items = nodes.data?.items ?? []

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader title={t.nodes.title} actions={items.length > 0 ? addButton : undefined} />

      <Tabs defaultValue="nodes" className="gap-6">
        <TabsList>
          <TabsTrigger value="nodes">{t.nodes.tabNodes}</TabsTrigger>
          <TabsTrigger value="deployments">{t.nodes.tabDeployments}</TabsTrigger>
        </TabsList>
        <TabsContent value="deployments">
          <DeploymentsPanel nodes={items} />
        </TabsContent>
        <TabsContent value="nodes">
      {nodes.isError ? (
        <RegionError error={nodes.error} onRetry={() => nodes.refetch()} />
      ) : nodes.isPending ? (
        <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
          <Skeleton className="h-72 w-full" />
          <Skeleton className="h-72 w-full" />
        </div>
      ) : items.length === 0 ? (
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ServerIcon aria-hidden="true" />
            </EmptyMedia>
            <EmptyTitle>{t.nodes.emptyTitle}</EmptyTitle>
            <EmptyDescription>{t.nodes.emptyDescription}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>{addButton}</EmptyContent>
        </Empty>
      ) : (
        <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
          {items.map((n) => (
            <NodeCard key={n.id} node={n} onDelete={() => setDeleting(n)} onRegenerate={() => setRegenerating(n)} />
          ))}
        </div>
      )}

        </TabsContent>
      </Tabs>

      <AddNodeDialog open={adding} onOpenChange={setAdding} />
      <AddNodeDialog open={regenerating !== null} regenerate={regenerating} onOpenChange={(open) => !open && setRegenerating(null)} />
      <ConfirmDeleteDialog
        open={deleting !== null}
        title={deleting ? t.nodes.deleteTitle(deleting.name) : ""}
        description={t.nodes.deleteDescription}
        pending={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting)}
        onOpenChange={(open) => !open && setDeleting(null)}
      />
    </div>
  )
}
