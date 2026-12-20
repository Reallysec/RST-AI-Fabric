// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useQuery } from "@tanstack/react-query"
import { useTable, type ColumnDef } from "@tanstack/react-table"
import { DownloadIcon, InfoIcon } from "lucide-react"
import { Button } from "@/components/ui/button"
import { useMemo, useState } from "react"

import { PageHeader } from "@/components/page-header"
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
import { Alert, AlertDescription, AlertTitle } from "@/components/reui/alert"
import { Badge } from "@/components/reui/badge"
import {
  DataGrid,
  dataGridFeatures,
  type DataGridFeatures,
} from "@/components/reui/data-grid/data-grid"
import { DataGridColumnHeader } from "@/components/reui/data-grid/data-grid-column-header"
import { DataGridScrollArea } from "@/components/reui/data-grid/data-grid-scroll-area"
import { DataGridTable } from "@/components/reui/data-grid/data-grid-table"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { api, queryKeys } from "@/lib/api"
import { defaultChatModel } from "@/lib/chat-model"
import { dataGridLabels, t } from "@/lib/strings"

type ErrorRow = { code: string; status: string; meaning: string }
const ERROR_ROWS: ErrorRow[] = t.integration.errors.map(([code, status, meaning]) => ({
  code,
  status,
  meaning,
}))

const errorColumns: ColumnDef<DataGridFeatures, ErrorRow>[] = [
  {
    accessorKey: "code",
    id: "code",
    header: ({ column }) => <DataGridColumnHeader column={column} />,
    cell: ({ row }) => <span className="font-mono text-xs">{row.original.code}</span>,
    size: 220,
    meta: { headerTitle: t.integration.errorColumns.code },
  },
  {
    accessorKey: "status",
    id: "status",
    header: ({ column }) => <DataGridColumnHeader column={column} />,
    cell: ({ row }) => (
      <Badge
        variant={row.original.status.startsWith("5") ? "destructive-light" : "warning-light"}
        className="tabular-nums"
      >
        {row.original.status}
      </Badge>
    ),
    size: 110,
    meta: { headerTitle: t.integration.errorColumns.status },
  },
  {
    accessorKey: "meaning",
    id: "meaning",
    header: ({ column }) => <DataGridColumnHeader column={column} />,
    cell: ({ row }) => <span className="text-sm">{row.original.meaning}</span>,
    minSize: 200,
    size: 400,
    meta: { headerTitle: t.integration.errorColumns.meaning },
  },
]

function ErrorTable() {
  const table = useTable({
    features: dataGridFeatures,
    columns: errorColumns,
    data: ERROR_ROWS,
    getRowId: (r) => r.code,
  })
  return (
    <DataGrid
      table={table}
      recordCount={ERROR_ROWS.length}
      i18n={{ labels: dataGridLabels }}
      tableLayout={{ dense: true }}
    >
      <DataGridScrollArea>
        <DataGridTable />
      </DataGridScrollArea>
    </DataGrid>
  )
}

const KEY = "sk-rst-..."
type TabKey = keyof typeof t.integration.tabs

function examples(origin: string, model: string): Record<TabKey, Snippet> {
  const base = `${origin}/v1`
  return {
    curl: {
      language: "bash",
      code: `curl ${base}/chat/completions \\
  -H "Authorization: Bearer ${KEY}" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${model}",
    "messages": [{"role": "user", "content": "${t.integration.sampleHello}"}],
    "stream": false
  }'`,
    },
    python: {
      language: "python",
      code: `from openai import OpenAI

client = OpenAI(base_url="${base}", api_key="${KEY}")

resp = client.chat.completions.create(
    model="${model}",
    messages=[{"role": "user", "content": "${t.integration.sampleHello}"}],
)
print(resp.choices[0].message.content)

# ${t.integration.sampleStreamComment}
for chunk in client.chat.completions.create(
    model="${model}",
    messages=[{"role": "user", "content": "${t.integration.samplePoem}"}],
    stream=True,
):
    print(chunk.choices[0].delta.content or "", end="", flush=True)`,
    },
    node: {
      language: "typescript",
      code: `import OpenAI from "openai"

const client = new OpenAI({ baseURL: "${base}", apiKey: "${KEY}" })

const resp = await client.chat.completions.create({
  model: "${model}",
  messages: [{ role: "user", content: "${t.integration.sampleHello}" }],
})
console.log(resp.choices[0].message.content)`,
    },
  }
}

type MoreKey = keyof typeof t.integration.moreTabs

/** Batch, image and audio samples. All but batch need a model of that kind. */
function moreExamples(origin: string, model: string): Record<MoreKey, string> {
  const client = `from openai import OpenAI

client = OpenAI(base_url="${origin}/v1", api_key="${KEY}")
`
  return {
    batch: `import json, time
${client}
# ${t.integration.sampleBatchInput}
with open("batch.jsonl", "w", encoding="utf-8") as f:
    for i, q in enumerate(["${t.integration.sampleHello}", "${t.integration.samplePoem}"]):
        f.write(json.dumps({
            "custom_id": f"q{i}", "method": "POST", "url": "/v1/chat/completions",
            "body": {"model": "${model}", "messages": [{"role": "user", "content": q}]},
        }, ensure_ascii=False) + "\\n")

file = client.files.create(file=open("batch.jsonl", "rb"), purpose="batch")
batch = client.batches.create(input_file_id=file.id, endpoint="/v1/chat/completions", completion_window="24h")

while batch.status not in ("completed", "failed", "expired", "cancelled"):
    time.sleep(10)
    batch = client.batches.retrieve(batch.id)
# ${t.integration.sampleBatchResults}
for file_id in (batch.output_file_id, batch.error_file_id):
    if file_id:
        print(client.files.content(file_id).text)`,
    image: `import base64
${client}
image = client.images.generate(
    model="your-image-model", prompt="${t.integration.sampleImage}", response_format="b64_json",
)
with open("image.png", "wb") as f:
    f.write(base64.b64decode(image.data[0].b64_json))`,
    transcription: `${client}
with open("meeting.wav", "rb") as f:
    print(client.audio.transcriptions.create(model="your-asr-model", file=f).text)`,
    speech: `${client}
with client.audio.speech.with_streaming_response.create(
    model="your-tts-model", voice="alloy", input="${t.integration.sampleHello}",
) as resp:
    resp.stream_to_file("speech.mp3")`,
  }
}

type ToolKey = keyof typeof t.integration.toolTabs
type Snippet = { code: string; language: string; file?: string }

/** Env var Codex CLI and OpenCode read the key from. */
const KEY_ENV = "RST_API_KEY"

// Formats checked against each tool's docs: code.claude.com/docs/en/llm-gateway-connect,
// learn.chatgpt.com/docs/config-file/config-reference, opencode.ai/docs/providers,
// docs.continue.dev/customize/model-providers/top-level/openai.
function toolSnippets(origin: string, model: string): Record<ToolKey, Snippet[]> {
  const base = `${origin}/v1`
  const q = (s: string) => JSON.stringify(s) // valid quoting in TOML, JSON and YAML
  const sh = (s: string) => `'${s.replaceAll("'", `'\\''`)}'` // no $ or ` expansion in the shell
  const exportKey: Snippet = { language: "bash", code: `export ${KEY_ENV}="${KEY}"` }
  return {
    claudeCode: [
      {
        language: "bash",
        code: `export ANTHROPIC_BASE_URL=${sh(origin)}
export ANTHROPIC_AUTH_TOKEN="${KEY}"
export ANTHROPIC_MODEL=${sh(model)}
export ANTHROPIC_DEFAULT_HAIKU_MODEL=${sh(model)}

claude`,
      },
    ],
    codex: [
      exportKey,
      {
        language: "toml",
        file: "~/.codex/config.toml",
        code: `# ${t.integration.codexTopLevelComment}
model = ${q(model)}
model_provider = "rst"

[model_providers.rst]
name = "RST AI Fabric"
base_url = ${q(base)}
env_key = "${KEY_ENV}"
wire_api = "responses"`,
      },
    ],
    opencode: [
      exportKey,
      {
        language: "jsonc",
        file: "~/.config/opencode/opencode.jsonc",
        code: `{
  "$schema": "https://opencode.ai/config.json",
  "providers": {
    "rst": {
      "name": "RST AI Fabric",
      "env": ["${KEY_ENV}"],
      "package": "@opencode/ai/providers/openai-compatible",
      "settings": { "baseURL": ${q(base)} },
      "models": { ${q(model)}: {} }
    }
  },
  "model": ${q(`rst/${model}`)}
}`,
      },
    ],
    continue: [
      {
        language: "yaml",
        file: "~/.continue/config.yaml",
        code: `name: RST AI Fabric
version: 0.0.1
schema: v1

models:
  - name: ${q(model)}
    provider: openai
    model: ${q(model)}
    apiBase: ${q(base)}
    apiKey: "${KEY}"`,
      },
    ],
  }
}

const HINTS: Partial<Record<TabKey, string>> = {
  python: t.integration.pythonHint,
  node: t.integration.nodeHint,
}

export function IntegrationPage() {
  const models = useQuery({ queryKey: queryKeys.models, queryFn: api.models.list })
  const names = useMemo(
    () => (models.data?.items ?? []).filter((m) => m.enabled).map((m) => m.name),
    [models.data]
  )
  const [picked, setPicked] = useState<string | null>(null)
  const model = picked ?? defaultChatModel(names) ?? "your-model"
  const origin = window.location.origin
  const baseUrl = `${origin}/v1`
  const code = examples(origin, model)
  const tools = toolSnippets(origin, model)
  const more = moreExamples(origin, model)
  const copyLabels = { copy: t.common.copy, copied: t.common.copied }
  const modelOptions = names.map((n) => ({ value: n, label: n }))

  return (
    <div className="flex w-full flex-col gap-6">
      <PageHeader
        title={t.integration.title}
        actions={
          <Button size="sm" variant="outline" nativeButton={false} render={<a href="/api/openapi.yaml" download="rst-ai-fabric-openapi.yaml" />}>
            <DownloadIcon data-icon="inline-start" aria-hidden="true" />
            {t.integration.openapi}
          </Button>
        }
      />

      <Frame dense className="w-full">
        <FrameHeader className="flex-row flex-wrap items-center justify-between gap-3">
          <div className="flex flex-col gap-0.5">
            <FrameTitle className="text-base font-semibold">{t.integration.baseUrl}</FrameTitle>
            <FrameDescription className="text-xs">
              {t.integration.baseUrlDescription}
            </FrameDescription>
          </div>
          {names.length > 0 ? (
            <Select
              value={model}
              onValueChange={(v) => setPicked(String(v))}
              items={modelOptions}
            >
              <SelectTrigger
                size="sm"
                className="w-fit min-w-[180px] font-mono"
                aria-label={t.integration.model}
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false} align="end">
                {modelOptions.map((o) => (
                  <SelectItem key={o.value} value={o.value} className="font-mono">
                    {o.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          ) : models.isSuccess ? (
            <span className="text-muted-foreground text-xs">{t.integration.noModels}</span>
          ) : null}
        </FrameHeader>
        <FramePanel>
          <CodeBlock code={baseUrl} language="text" highlight={false}>
            <CodeBlockCopyButton labels={copyLabels} />
          </CodeBlock>
        </FramePanel>
      </Frame>

      <Frame dense className="w-full">
        <FramePanel>
          <Tabs defaultValue="curl" className="gap-4">
            <TabsList>
              {(Object.keys(t.integration.tabs) as TabKey[]).map((k) => (
                <TabsTrigger key={k} value={k}>
                  {t.integration.tabs[k]}
                </TabsTrigger>
              ))}
            </TabsList>
            {(Object.keys(t.integration.tabs) as TabKey[]).map((k) => (
              <TabsContent key={k} value={k} className="flex flex-col gap-3">
                {HINTS[k] ? (
                  <p className="text-muted-foreground text-xs">{HINTS[k]}</p>
                ) : null}
                <CodeBlock code={code[k].code} language={code[k].language}>
                  <CodeBlockCopyButton labels={copyLabels} />
                </CodeBlock>
                <p className="text-muted-foreground text-xs">{t.integration.keyHint}</p>
              </TabsContent>
            ))}
          </Tabs>
        </FramePanel>
      </Frame>

      <Frame dense className="w-full">
        <FramePanel>
          <Tabs defaultValue="claudeCode" className="gap-4">
            <TabsList>
              {(Object.keys(t.integration.toolTabs) as ToolKey[]).map((k) => (
                <TabsTrigger key={k} value={k}>
                  {t.integration.toolTabs[k]}
                </TabsTrigger>
              ))}
            </TabsList>
            {(Object.keys(t.integration.toolTabs) as ToolKey[]).map((k) => (
              <TabsContent key={k} value={k} className="flex flex-col gap-3">
                {tools[k].map((s) => (
                  <CodeBlock key={s.file ?? s.language} code={s.code} language={s.language}>
                    {s.file ? (
                      <CodeBlockHeader>
                        <CodeBlockTitle>{s.file}</CodeBlockTitle>
                        <CodeBlockCopyButton className="ml-auto" labels={copyLabels} />
                      </CodeBlockHeader>
                    ) : (
                      <CodeBlockCopyButton labels={copyLabels} />
                    )}
                  </CodeBlock>
                ))}
                <p className="text-muted-foreground text-xs">{t.integration.keyHint}</p>
              </TabsContent>
            ))}
          </Tabs>
        </FramePanel>
      </Frame>

      <Frame dense className="w-full">
        <FramePanel>
          <Tabs defaultValue="batch" className="gap-4">
            <TabsList>
              {(Object.keys(t.integration.moreTabs) as MoreKey[]).map((k) => (
                <TabsTrigger key={k} value={k}>
                  {t.integration.moreTabs[k]}
                </TabsTrigger>
              ))}
            </TabsList>
            {(Object.keys(t.integration.moreTabs) as MoreKey[]).map((k) => (
              <TabsContent key={k} value={k} className="flex flex-col gap-3">
                <p className="text-muted-foreground text-xs">
                  {k === "batch" ? t.integration.batchHint : t.integration.mediaHint}
                </p>
                <CodeBlock code={more[k]} language="python">
                  <CodeBlockCopyButton labels={copyLabels} />
                </CodeBlock>
              </TabsContent>
            ))}
          </Tabs>
        </FramePanel>
      </Frame>

      <Alert variant="info">
        <InfoIcon aria-hidden="true" />
        <AlertTitle>{t.integration.requestIdTitle}</AlertTitle>
        <AlertDescription>{t.integration.requestIdNote}</AlertDescription>
      </Alert>

      <Frame dense className="w-full">
        <FrameHeader>
          <div className="flex flex-col gap-0.5">
            <FrameTitle className="text-base font-semibold">{t.integration.errorsTitle}</FrameTitle>
            <FrameDescription className="text-xs">{t.integration.errorsDescription}</FrameDescription>
          </div>
        </FrameHeader>
        <FramePanel className="p-0!">
          <ErrorTable />
        </FramePanel>
      </Frame>
    </div>
  )
}
