// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useEffect, useRef, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { TagInput } from "@/components/tag-input"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import {
  Sheet,
  SheetContent,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { api, queryKeys, type McpServer, type McpServerInput } from "@/lib/api"
import { projectName, t } from "@/lib/strings"

import { mcpEndpoint } from "./mcp-endpoint"

const NAME_RE = /^[a-z0-9][a-z0-9-]{0,62}$/
const AUTH_OPTIONS = (["none", "bearer", "header"] as const).map((value) => ({
  value,
  label: t.mcp.form.authTypes[value],
}))

type Form = Omit<McpServerInput, "allowed_tools" | "credential"> & {
  credential: string
  restrict: boolean
  tools: string[]
}

function toForm(s: McpServer | null): Form {
  return {
    name: s?.name ?? "",
    description: s?.description ?? "",
    url: s?.url ?? "",
    auth_type: s?.auth_type || "none",
    auth_header: s?.auth_header ?? "",
    credential: "",
    enabled: s?.enabled ?? true,
    project_ids: s?.project_ids ?? [],
    restrict: s != null && s.allowed_tools !== null,
    tools: s?.allowed_tools ?? [],
  }
}

/** Scheme and host of an http(s) address, or null. */
function originOf(url: string) {
  try {
    const u = new URL(url.trim())
    return u.protocol === "http:" || u.protocol === "https:" ? u.origin : null
  } catch {
    return null
  }
}

/** The stored credential is only kept for the endpoint it was entered for (the server checks this too). */
function keepsCredential(f: Form, s: McpServer | null) {
  return (
    s !== null &&
    s.has_credential &&
    f.auth_type === s.auth_type &&
    f.auth_header.trim().toLowerCase() === s.auth_header.toLowerCase() &&
    originOf(f.url) === originOf(s.url)
  )
}

function CheckList({
  idPrefix,
  options,
  value,
  onChange,
  mono,
}: {
  idPrefix: string
  options: { value: string; label: string }[]
  value: string[]
  onChange: (value: string[]) => void
  mono?: boolean
}) {
  return (
    <div className="flex max-h-56 flex-col gap-2 overflow-y-auto rounded-md border p-3">
      {options.map((o, i) => (
        <Field key={o.value} orientation="horizontal" className="items-center gap-2">
          <Checkbox
            id={`${idPrefix}-${i}`}
            checked={value.includes(o.value)}
            onCheckedChange={(c) => onChange(c ? [...value, o.value] : value.filter((v) => v !== o.value))}
          />
          <FieldLabel htmlFor={`${idPrefix}-${i}`} className={mono ? "font-mono text-xs font-normal" : "font-normal"}>
            {o.label}
          </FieldLabel>
        </Field>
      ))}
    </div>
  )
}

export function McpFormSheet({
  open,
  onOpenChange,
  editing,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  editing: McpServer | null
}) {
  const queryClient = useQueryClient()
  const projects = useQuery({ queryKey: queryKeys.projects, queryFn: api.projects.list, enabled: open })
  const [form, setForm] = useState<Form>(() => toForm(null))
  const [touched, setTouched] = useState(false)
  // Tools read from the server; null until loaded, then the list becomes checkboxes.
  const [loaded, setLoaded] = useState<string[] | null>(null)

  // Reset only when the sheet opens or another server is edited, not on refetches.
  const editingRef = useRef(editing)
  useEffect(() => {
    editingRef.current = editing
  })
  const editingId = editing?.id
  useEffect(() => {
    if (!open) return
    setForm(toForm(editingRef.current))
    setTouched(false)
    setLoaded(null)
  }, [open, editingId])

  // A new server for an installation with one project is meant for that project.
  const onlyProject = projects.data?.items.length === 1 ? projects.data.items[0].id : null
  useEffect(() => {
    if (open && !editingId && onlyProject) setForm((f) => ({ ...f, project_ids: [onlyProject] }))
  }, [open, editingId, onlyProject])

  const set = <K extends keyof Form>(key: K, value: Form[K]) => setForm((f) => ({ ...f, [key]: value }))

  const save = useMutation({
    mutationFn: (input: McpServerInput) =>
      editing ? api.mcp.update(editing.id, input) : api.mcp.create(input),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.mcpServers })
      onOpenChange(false)
      toast.success(t.common.saved)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })
  const load = useMutation({
    mutationFn: (serverId: string) => api.mcp.test(serverId),
    onSuccess: (result, serverId) => {
      if (serverId !== editingRef.current?.id) return
      if (result.ok) setLoaded(result.tools.map((tool) => tool.name))
      else toast.error(t.mcp.testFailed, { description: result.error })
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  const kept = keepsCredential(form, editing)
  const problems = {
    name: NAME_RE.test(form.name) ? null : t.mcp.form.nameInvalid,
    url: originOf(form.url) ? null : t.mcp.form.urlInvalid,
    header: form.auth_type !== "header" || form.auth_header.trim() ? null : t.mcp.form.headerRequired,
    credential:
      form.auth_type === "none" || kept || form.credential.trim() ? null : t.mcp.form.credentialRequired,
  }
  const errors = touched ? problems : { name: null, url: null, header: null, credential: null }

  function handleSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    setTouched(true)
    if (Object.values(problems).some(Boolean)) return
    const { restrict, tools, credential, ...rest } = form
    save.mutate({
      ...rest,
      url: form.url.trim(),
      allowed_tools: restrict ? tools : null,
      credential: form.auth_type !== "none" && credential.trim() ? credential.trim() : undefined,
    })
  }

  const projectOptions = (projects.data?.items ?? []).map((p) => ({ value: p.id, label: projectName(p.id, p.name) }))
  const toolOptions = loaded
    ? [...new Set([...loaded, ...form.tools])].map((name) => ({ value: name, label: name }))
    : []

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="w-full gap-0 sm:max-w-xl" data-testid="mcp-form">
        <form noValidate onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col">
          <SheetHeader>
            <SheetTitle>{editing ? t.mcp.form.editTitle : t.mcp.form.createTitle}</SheetTitle>
          </SheetHeader>
          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-2">
            <FieldGroup className="gap-5">
              <Field className="gap-2" data-invalid={errors.name ? true : undefined}>
                <FieldLabel htmlFor="mcp-name">{t.mcp.form.name}</FieldLabel>
                <Input
                  id="mcp-name"
                  value={form.name}
                  placeholder="jira"
                  className="font-mono"
                  maxLength={63}
                  onChange={(e) => set("name", e.target.value.toLowerCase())}
                  aria-invalid={errors.name ? true : undefined}
                />
                {errors.name ? (
                  <FieldError>{errors.name}</FieldError>
                ) : form.name ? (
                  <FieldDescription className="break-all">{t.mcp.form.nameHint(mcpEndpoint(form.name))}</FieldDescription>
                ) : null}
              </Field>

              <Field className="gap-2">
                <FieldLabel htmlFor="mcp-description">{t.mcp.form.description}</FieldLabel>
                <Input
                  id="mcp-description"
                  value={form.description}
                  maxLength={500}
                  onChange={(e) => set("description", e.target.value)}
                />
              </Field>

              <Field className="gap-2" data-invalid={errors.url ? true : undefined}>
                <FieldLabel htmlFor="mcp-url">{t.mcp.form.url}</FieldLabel>
                <Input
                  id="mcp-url"
                  value={form.url}
                  placeholder="http://10.0.0.8:3000/mcp"
                  className="font-mono"
                  onChange={(e) => set("url", e.target.value)}
                  aria-invalid={errors.url ? true : undefined}
                />
                {errors.url ? (
                  <FieldError>{errors.url}</FieldError>
                ) : (
                  <FieldDescription>{t.mcp.form.urlHint}</FieldDescription>
                )}
              </Field>

              <Field className="gap-2">
                <FieldLabel htmlFor="mcp-auth">{t.mcp.form.auth}</FieldLabel>
                <Select
                  value={form.auth_type}
                  onValueChange={(v) => set("auth_type", v as Form["auth_type"])}
                  items={AUTH_OPTIONS}
                >
                  <SelectTrigger id="mcp-auth" size="sm" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {AUTH_OPTIONS.map((o) => (
                      <SelectItem key={o.value} value={o.value}>
                        {o.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>

              {form.auth_type === "header" ? (
                <Field className="gap-2" data-invalid={errors.header ? true : undefined}>
                  <FieldLabel htmlFor="mcp-header">{t.mcp.form.header}</FieldLabel>
                  <Input
                    id="mcp-header"
                    value={form.auth_header}
                    placeholder="X-Api-Key"
                    className="font-mono"
                    onChange={(e) => set("auth_header", e.target.value)}
                    aria-invalid={errors.header ? true : undefined}
                  />
                  {errors.header ? <FieldError>{errors.header}</FieldError> : null}
                </Field>
              ) : null}

              {form.auth_type !== "none" ? (
                <Field className="gap-2" data-invalid={errors.credential ? true : undefined}>
                  <FieldLabel htmlFor="mcp-credential">
                    {form.auth_type === "bearer" ? t.mcp.form.token : t.mcp.form.headerValue}
                  </FieldLabel>
                  <Input
                    id="mcp-credential"
                    type="password"
                    autoComplete="new-password"
                    value={form.credential}
                    placeholder={kept ? t.common.secretKeep : ""}
                    onChange={(e) => set("credential", e.target.value)}
                    aria-invalid={errors.credential ? true : undefined}
                  />
                  {errors.credential ? <FieldError>{errors.credential}</FieldError> : null}
                </Field>
              ) : null}

              <FieldSet className="gap-2" data-testid="mcp-projects">
                <FieldLegend variant="label" className="mb-0">{t.mcp.form.projects}</FieldLegend>
                {projects.isError ? (
                  <FieldError>{projects.error.message}</FieldError>
                ) : projectOptions.length > 0 ? (
                  <CheckList
                    idPrefix="mcp-project"
                    options={projectOptions}
                    value={form.project_ids}
                    onChange={(v) => set("project_ids", v)}
                  />
                ) : null}
                {form.project_ids.length === 0 ? (
                  <FieldDescription className="text-warning-foreground" data-testid="mcp-no-projects">
                    {t.mcp.form.projectsNone}
                  </FieldDescription>
                ) : null}
              </FieldSet>

              <Field orientation="horizontal" className="items-center justify-between gap-4">
                <FieldContent>
                  <FieldLabel htmlFor="mcp-restrict">{t.mcp.form.restrict}</FieldLabel>
                  {form.restrict ? <FieldDescription>{t.mcp.form.restrictHint}</FieldDescription> : null}
                </FieldContent>
                <Switch id="mcp-restrict" checked={form.restrict} onCheckedChange={(c) => set("restrict", c)} />
              </Field>

              {form.restrict ? (
                <FieldSet className="gap-2">
                  <div className="flex items-center justify-between gap-2">
                    <FieldLegend variant="label" className="mb-0">{t.mcp.form.tools}</FieldLegend>
                    {editing ? (
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={load.isPending}
                        onClick={() => load.mutate(editing.id)}
                        data-testid="mcp-load-tools"
                      >
                        {load.isPending ? <Spinner data-icon="inline-start" /> : null}
                        {t.mcp.form.loadTools}
                      </Button>
                    ) : null}
                  </div>
                  {toolOptions.length > 0 ? (
                    <CheckList
                      idPrefix="mcp-tool"
                      options={toolOptions}
                      value={form.tools}
                      onChange={(v) => set("tools", v)}
                      mono
                    />
                  ) : (
                    <>
                      <FieldLabel htmlFor="mcp-tools" className="sr-only">
                        {t.mcp.form.tools}
                      </FieldLabel>
                      <TagInput
                        id="mcp-tools"
                        value={form.tools}
                        onChange={(v) => set("tools", v)}
                        placeholder={t.mcp.form.toolPlaceholder}
                        removeLabel={t.settings.ssoRemoveTag}
                      />
                    </>
                  )}
                  {form.tools.length === 0 ? (
                    <FieldDescription className="text-warning-foreground">{t.mcp.form.toolsNone}</FieldDescription>
                  ) : null}
                </FieldSet>
              ) : null}

              <Field orientation="horizontal" className="items-center justify-between gap-4">
                <FieldContent>
                  <FieldLabel htmlFor="mcp-enabled">{t.mcp.form.enabled}</FieldLabel>
                </FieldContent>
                <Switch id="mcp-enabled" checked={form.enabled} onCheckedChange={(c) => set("enabled", c)} />
              </Field>
            </FieldGroup>
          </div>
          <SheetFooter className="flex-row justify-end gap-2 border-t">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              {t.common.cancel}
            </Button>
            <Button type="submit" disabled={save.isPending} data-testid="mcp-save">
              {save.isPending ? <Spinner data-icon="inline-start" /> : null}
              {editing ? t.common.save : t.common.create}
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}
