// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { TriangleAlertIcon } from "lucide-react"
import { useEffect, useRef, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { Alert, AlertDescription } from "@/components/reui/alert"
import { Button } from "@/components/ui/button"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Sheet, SheetContent, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import { api, BatchLinesError, queryKeys, type Batch } from "@/lib/api"
import { formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

import { batchErrorText, keyOptions, SelectField, useBatchKeys } from "./batch-fields"
import { readPreview, tableFields, type TablePreview } from "./table-preview"

/** Matches gateway maxBatchFileBytes. */
const MAX_BYTES = 200 * 1024 * 1024

const EMPTY = { model: "", system: "", keyId: "" }

export function BatchCreateSheet({
  open,
  projectId,
  onOpenChange,
  onCreated,
}: {
  open: boolean
  /** Preselected, "" = none. */
  projectId: string
  onOpenChange: (open: boolean) => void
  onCreated: (batch: Batch) => void
}) {
  const queryClient = useQueryClient()
  const { keys, isPending: keysPending, error: keysError } = useBatchKeys(open)
  const models = useQuery({ queryKey: queryKeys.models, queryFn: api.models.list, enabled: open })
  const [file, setFile] = useState<File | null>(null)
  const [table, setTable] = useState<TablePreview | null>(null)
  const [unreadable, setUnreadable] = useState(false)
  const picked = useRef<File | null>(null)
  const [form, setForm] = useState(EMPTY)
  const [pickedProject, setPickedProject] = useState("")
  const [touched, setTouched] = useState(false)

  const create = useMutation({
    mutationFn: api.batches.create,
    onSuccess: ({ batch, lines, skipped, wide, wide_rows }) => {
      void queryClient.invalidateQueries({ queryKey: ["batches", "list"] })
      const created = t.batches.create.created(formatNumber(lines))
      const skippedText = skipped > 0 ? t.batches.create.skipped(formatNumber(skipped)) : undefined
      // More than the form could warn of: it stays until read, as the job can still be cancelled.
      if (wide > (table?.wide.count ?? 0)) {
        toast.warning(created, {
          description: [t.batches.create.wide(formatNumber(wide), wide_rows, wide > wide_rows.length), skippedText]
            .filter(Boolean)
            .join(" "),
          duration: Infinity,
          closeButton: true,
        })
      } else toast.success(created, { description: skippedText })
      onOpenChange(false)
      onCreated(batch)
    },
  })
  const { reset } = create

  useEffect(() => {
    if (!open) return
    picked.current = null
    setFile(null)
    setTable(null)
    setUnreadable(false)
    setForm(EMPTY)
    setPickedProject(projectId)
    setTouched(false)
    reset()
  }, [open, projectId, reset])

  const projects = [...new Map(keys.map((k) => [k.project_id, k.project_name])).entries()].map(([value, label]) => ({
    value,
    label,
  }))
  // A choice of one needs no choosing.
  const project = projects.some((p) => p.value === pickedProject)
    ? pickedProject
    : projects.length === 1
      ? projects[0].value
      : ""
  const projectKeys = keys.filter((k) => k.project_id === project)
  const key = projectKeys.find((k) => k.id === form.keyId) ?? (projectKeys.length === 1 ? projectKeys[0] : undefined)
  const usableModels = (models.data?.items ?? []).filter(
    (m) => m.enabled && (!key || key.models.length === 0 || [m.name, ...m.aliases].some((n) => key.models.includes(n)))
  )
  // The name the key is allowed to use, which may be an alias.
  const modelOptions = usableModels.map((m) => {
    const name =
      !key || key.models.length === 0 || key.models.includes(m.name)
        ? m.name
        : (m.aliases.find((a) => key.models.includes(a)) ?? m.name)
    return { value: name, label: name }
  })
  const model = modelOptions.some((m) => m.value === form.model) ? form.model : ""

  const isJsonl = file !== null && file.name.toLowerCase().endsWith(".jsonl")
  const columns = table?.rows[0] ?? []
  const firstPrompt = table?.rows[table.header ? 1 : 0]?.[table.promptColumn]?.trim() ?? ""
  const tooLarge = file !== null && file.size > MAX_BYTES
  const reading = file !== null && !isJsonl && !table && !unreadable
  const missing = (value: unknown) => (touched && !value ? t.batches.create.required : null)

  function pick(next: File | null) {
    picked.current = next
    setFile(next)
    setTable(null)
    setUnreadable(false)
    create.reset()
    if (next && !next.name.toLowerCase().endsWith(".jsonl")) {
      // Another file may have been picked meanwhile.
      readPreview(next).then(
        (p) => picked.current === next && setTable(p),
        () => picked.current === next && setUnreadable(true)
      )
    }
  }

  function handleSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    setTouched(true)
    const fields = tableFields(isJsonl, table, model, form.system)
    if (!file || tooLarge || !key || (!isJsonl && !model) || !fields) return
    create.mutate({ file, key_id: key.id, ...fields })
  }

  const lineErrors = create.error instanceof BatchLinesError ? create.error.lines : []

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="w-full gap-0 sm:max-w-md">
        <form noValidate onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col" data-testid="batch-create-form">
          <SheetHeader>
            <SheetTitle>{t.batches.create.title}</SheetTitle>
          </SheetHeader>
          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-2">
            <FieldGroup className="gap-5">
              <Field className="gap-2" data-invalid={tooLarge || unreadable || missing(file) ? true : undefined}>
                <FieldLabel htmlFor="batch-file">{t.batches.create.file}</FieldLabel>
                <Input
                  id="batch-file"
                  type="file"
                  accept=".csv,.txt,.jsonl"
                  aria-describedby="batch-file-desc"
                  aria-invalid={tooLarge || unreadable || missing(file) ? true : undefined}
                  data-testid="batch-file"
                  // So that a corrected file with the same name can be picked again.
                  onClick={(e) => {
                    e.currentTarget.value = ""
                    pick(null)
                  }}
                  onChange={(e) => pick(e.target.files?.[0] ?? null)}
                />
                <FieldDescription id="batch-file-desc" className="text-xs">
                  {t.batches.create.fileHint}
                </FieldDescription>
                {tooLarge ? <FieldError>{t.batches.create.tooLarge}</FieldError> : null}
                {unreadable ? <FieldError>{t.batches.create.unreadable}</FieldError> : null}
                {missing(file) ? <FieldError>{missing(file)}</FieldError> : null}
              </Field>

              {table && file?.name.toLowerCase().endsWith(".csv") ? (
                <Field orientation="horizontal" className="justify-between">
                  <FieldLabel htmlFor="batch-header">{t.batches.create.header}</FieldLabel>
                  <Switch
                    id="batch-header"
                    checked={table.header}
                    onCheckedChange={(header) => setTable({ ...table, header })}
                  />
                </Field>
              ) : null}
              {table && columns.length > 1 ? (
                <SelectField
                  id="batch-prompt-column"
                  label={t.batches.create.promptColumn}
                  value={String(table.promptColumn)}
                  options={columns.map((name, i) => ({
                    value: String(i),
                    label: table.header && name.trim() ? name.trim() : t.batches.create.columnN(i + 1),
                  }))}
                  onChange={(v) => setTable({ ...table, promptColumn: Number(v) })}
                />
              ) : null}
              {firstPrompt ? (
                <p className="text-muted-foreground line-clamp-3 text-xs break-words" data-testid="batch-first-prompt">
                  {t.common.withDetail(t.batches.create.firstPrompt, firstPrompt)}
                </p>
              ) : null}

              {table && table.wide.count > 0 ? (
                <Alert variant="warning" data-testid="batch-wide-rows">
                  <TriangleAlertIcon aria-hidden="true" />
                  <AlertDescription className="break-words">
                    {t.batches.create.wide(
                      formatNumber(table.wide.count) + (table.partial ? "+" : ""),
                      table.wide.rows,
                      table.partial || table.wide.count > table.wide.rows.length
                    )}
                  </AlertDescription>
                </Alert>
              ) : null}

              {!keysPending && !keysError && keys.length === 0 ? (
                <Alert variant="warning">
                  <TriangleAlertIcon aria-hidden="true" />
                  <AlertDescription>
                    <Link to="/keys" className="underline">
                      {t.batches.create.noKey}
                    </Link>
                  </AlertDescription>
                </Alert>
              ) : (
                <>
                  <SelectField
                    id="batch-project"
                    label={t.batches.columns.project}
                    value={project}
                    options={projects}
                    onChange={setPickedProject}
                    error={keysError?.message ?? missing(project)}
                  />
                  <SelectField
                    id="batch-key"
                    label={t.batches.columns.key}
                    value={key?.id ?? ""}
                    options={keyOptions(projectKeys)}
                    onChange={(keyId) => setForm((f) => ({ ...f, keyId }))}
                    error={missing(key)}
                  />
                </>
              )}

              {isJsonl ? null : (
                <>
                  <SelectField
                    id="batch-model"
                    label={t.batches.create.model}
                    value={model}
                    options={modelOptions}
                    onChange={(v) => setForm((f) => ({ ...f, model: v }))}
                    error={models.error?.message ?? missing(model)}
                  />
                  <Field className="gap-2">
                    <FieldLabel htmlFor="batch-system">{t.batches.create.system}</FieldLabel>
                    <Textarea
                      id="batch-system"
                      rows={3}
                      value={form.system}
                      placeholder={t.playground.systemPlaceholder}
                      onChange={(e) => {
                        const system = e.target.value
                        setForm((f) => ({ ...f, system }))
                      }}
                    />
                  </Field>
                </>
              )}

              {create.error ? (
                <Alert variant="destructive" data-testid="batch-create-error">
                  <TriangleAlertIcon aria-hidden="true" />
                  <AlertDescription className="break-words">
                    {create.error.message}
                    {lineErrors.length > 0 ? (
                      <ul className="mt-1 max-h-48 overflow-y-auto">
                        {lineErrors.map((e, i) => (
                          <li key={i}>{batchErrorText(e)}</li>
                        ))}
                      </ul>
                    ) : null}
                  </AlertDescription>
                </Alert>
              ) : null}
            </FieldGroup>
          </div>
          <SheetFooter className="flex-row justify-end gap-2 border-t">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              {t.common.cancel}
            </Button>
            <Button type="submit" disabled={create.isPending || reading} data-testid="batch-create-start">
              {create.isPending || reading ? <Spinner data-icon="inline-start" /> : null}
              {t.batches.create.start}
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}
