// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQueryClient } from "@tanstack/react-query"
import { useEffect, useState } from "react"
import { toast } from "sonner"

import { Alert, AlertDescription } from "@/components/reui/alert"
import { Badge, type BadgeProps } from "@/components/reui/badge"
import { FileDrop } from "@/components/file-drop"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Field, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import { api, queryKeys, type DeploymentImport, type DeploymentImportItem } from "@/lib/api"
import { t } from "@/lib/strings"

import { ConfigChanges } from "./deployment-history"

const ACTION_VARIANT: Record<DeploymentImportItem["action"], BadgeProps["variant"]> = {
  create: "success-light",
  update: "info-light",
  unchanged: "secondary",
}

function PlanItem({ item }: { item: DeploymentImportItem }) {
  return (
    <li className="flex flex-col gap-2 py-3" data-testid="import-item" data-action={item.error ? "error" : item.action}>
      <div className="flex min-w-0 items-center gap-2">
        {item.error ? (
          <Badge variant="destructive-light">{t.deployments.status.error}</Badge>
        ) : (
          <Badge variant={ACTION_VARIANT[item.action]}>{t.deployments.import.actions[item.action]}</Badge>
        )}
        <span className="truncate font-mono text-sm font-medium">{item.name}</span>
        <span className="text-muted-foreground truncate text-xs">{item.node}</span>
        {item.state_change ? (
          <Badge variant="outline" className="ms-auto">
            {item.state_change === "running" ? t.deployments.start : t.deployments.stop}
          </Badge>
        ) : null}
      </div>
      {item.error ? (
        <p className="text-destructive text-xs">{item.error}</p>
      ) : item.action === "unchanged" ? null : (
        <ConfigChanges before={item.before} after={item.after} />
      )}
      {item.missing_env.length > 0 && !item.error ? (
        <Alert variant="warning">
          <AlertDescription>{t.deployments.missingEnv(item.missing_env.join(", "))}</AlertDescription>
        </Alert>
      ) : null}
    </li>
  )
}

/** Paste or pick a YAML file, look at what it changes, then apply it. */
export function ImportDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const queryClient = useQueryClient()
  const [yaml, setYaml] = useState("")
  const [file, setFile] = useState<File | null>(null)
  const [plan, setPlan] = useState<DeploymentImport | null>(null)

  useEffect(() => {
    if (open) {
      setYaml("")
      setFile(null)
      setPlan(null)
    }
  }, [open])

  const run = useMutation({
    mutationFn: (dryRun: boolean) => api.deployments.import(yaml, dryRun),
    onSuccess: (result, dryRun) => {
      if (dryRun || !result.valid) {
        setPlan(result)
        return
      }
      toast.success(t.deployments.import.done(result.applied))
      onOpenChange(false)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
    // Also after an error: the deployments before the failing one were saved.
    onSettled: (_data, _error, dryRun) => {
      if (!dryRun) void queryClient.invalidateQueries({ queryKey: queryKeys.deployments })
    },
  })
  const changes = plan?.items.filter((i) => i.action !== "unchanged" && !i.error).length ?? 0

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl" data-testid="deployment-import">
        <DialogHeader>
          <DialogTitle>{t.deployments.import.title}</DialogTitle>
        </DialogHeader>
        {plan ? (
          <ul className="divide-border max-h-[60vh] divide-y overflow-y-auto">
            {plan.items.map((item, i) => (
              <PlanItem key={i} item={item} />
            ))}
          </ul>
        ) : (
          <FieldGroup className="gap-4">
            <Field className="gap-2">
              <FieldLabel htmlFor="import-file">{t.deployments.import.file}</FieldLabel>
              <FileDrop
                id="import-file"
                accept=".yaml,.yml"
                file={file}
                testId="import-file"
                onFile={async (next) => {
                  setFile(next)
                  setYaml(await next.text())
                }}
              />
            </Field>
            <Field className="gap-2">
              <FieldLabel htmlFor="import-yaml">YAML</FieldLabel>
              <Textarea
                id="import-yaml"
                value={yaml}
                spellCheck={false}
                className="h-72 resize-none font-mono text-xs"
                data-testid="import-yaml"
                onChange={(e) => setYaml(e.target.value)}
              />
            </Field>
          </FieldGroup>
        )}
        <DialogFooter>
          {plan ? (
            <Button type="button" variant="outline" disabled={run.isPending} onClick={() => setPlan(null)}>
              {t.deployments.import.back}
            </Button>
          ) : null}
          <Button
            type="button"
            data-testid="import-submit"
            disabled={run.isPending || (plan ? !plan.valid || changes === 0 : yaml.trim() === "")}
            onClick={() => run.mutate(plan === null)}
          >
            {run.isPending ? <Spinner data-icon="inline-start" /> : null}
            {plan ? t.deployments.import.apply(changes) : t.deployments.import.preview}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
