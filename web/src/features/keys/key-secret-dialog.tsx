// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { InfoIcon, TriangleAlertIcon } from "lucide-react"

import { Alert, AlertDescription } from "@/components/reui/alert"
import {
  CodeBlock,
  CodeBlockCopyButton,
  CodeBlockHeader,
  CodeBlockTitle,
} from "@/components/reui/code-block/code-block"
import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { t } from "@/lib/strings"

const copyLabels = { copy: t.common.copy, copied: t.common.copied }

function snippets(secret: string, model: string) {
  const base = `${window.location.origin}/v1`
  return {
    curl: `curl ${base}/chat/completions \\
  -H "Authorization: Bearer ${secret}" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${model}",
    "messages": [{"role": "user", "content": "${t.integration.sampleHello}"}]
  }'`,
    python: `from openai import OpenAI

client = OpenAI(
    base_url="${base}",
    api_key="${secret}",
)

resp = client.chat.completions.create(
    model="${model}",
    messages=[{"role": "user", "content": "${t.integration.sampleHello}"}],
)
print(resp.choices[0].message.content)`,
  }
}

export function KeySecretDialog({
  secret,
  model,
  onClose,
  mode = "created",
  revealable = false,
}: {
  secret: string | null
  model: string
  onClose: () => void
  /** "created": just made; "revealed": viewed again from the list. */
  mode?: "created" | "revealed"
  /** An encrypted copy is stored, so the key can be viewed again later. */
  revealable?: boolean
}) {
  const again = mode === "revealed" || revealable
  const code = secret ? snippets(secret, model) : null

  return (
    <Dialog
      open={secret !== null}
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
      disablePointerDismissal
    >
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>
            {mode === "revealed" ? t.keys.secret.revealedTitle : t.keys.secret.title}
          </DialogTitle>
        </DialogHeader>

        {secret && code ? (
          <div className="flex min-w-0 flex-col gap-4">
            <CodeBlock code={secret} language="text" highlight={false} wrap>
              <CodeBlockHeader>
                <CodeBlockTitle>{t.keys.secret.label}</CodeBlockTitle>
                <CodeBlockCopyButton className="ml-auto" labels={copyLabels} />
              </CodeBlockHeader>
            </CodeBlock>

            {mode === "revealed" ? null : again ? (
              <Alert variant="info">
                <InfoIcon aria-hidden="true" />
                <AlertDescription>{t.keys.secret.descriptionAgain}</AlertDescription>
              </Alert>
            ) : (
              <Alert variant="warning">
                <TriangleAlertIcon aria-hidden="true" />
                <AlertDescription>{t.keys.secret.description}</AlertDescription>
              </Alert>
            )}

            <div className="flex min-w-0 flex-col gap-2">
              <span className="text-sm font-medium">{t.keys.secret.usage}</span>
              <Tabs defaultValue="curl" className="min-w-0">
                <TabsList>
                  <TabsTrigger value="curl">cURL</TabsTrigger>
                  <TabsTrigger value="python">Python</TabsTrigger>
                </TabsList>
                <TabsContent value="curl" className="min-w-0">
                  <CodeBlock code={code.curl} language="bash">
                    <CodeBlockCopyButton labels={copyLabels} />
                  </CodeBlock>
                </TabsContent>
                <TabsContent value="python" className="min-w-0">
                  <CodeBlock code={code.python} language="python">
                    <CodeBlockCopyButton labels={copyLabels} />
                  </CodeBlock>
                </TabsContent>
              </Tabs>
            </div>
          </div>
        ) : null}

        <DialogFooter>
          <Button type="button" onClick={onClose}>
            {again ? t.keys.secret.close : t.keys.secret.done}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
