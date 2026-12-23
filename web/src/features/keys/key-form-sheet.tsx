// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQueryClient } from "@tanstack/react-query"
import { CalendarIcon, XIcon } from "lucide-react"
import { Fragment, useEffect, useRef, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { AdvancedSection } from "@/components/advanced-section"
import { SegmentedControl } from "@/components/segmented-control"
import { LimitField } from "@/components/limit-field"
import { Button } from "@/components/ui/button"
import { Calendar } from "@/components/ui/calendar"
import { Checkbox } from "@/components/ui/checkbox"
import {
  Combobox,
  ComboboxChip,
  ComboboxChips,
  ComboboxChipsInput,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxItem,
  ComboboxList,
  ComboboxValue,
  useComboboxAnchor,
} from "@/components/ui/combobox"
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
} from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover"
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
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { Spinner } from "@/components/ui/spinner"
import { Textarea } from "@/components/ui/textarea"
import {
  DEFAULT_PROJECT_ID,
  api,
  isLicenseRequired,
  queryKeys,
  type Key,
  type KeyInput,
  type KeyPriority,
  type Project,
} from "@/lib/api"
import { formatDate, formatNumber } from "@/lib/format"
import { projectName, t } from "@/lib/strings"

const EMPTY: KeyInput = {
  name: "",
  group: "",
  note: "",
  project_id: DEFAULT_PROJECT_ID,
  models: [],
  priority: "normal",
  rpm_limit: 0,
  tpm_limit: 0,
  max_concurrency: 0,
  daily_token_limit: 0,
  monthly_token_limit: 0,
  token_quota: 0,
  ip_allowlist: [],
  max_tokens_cap: 0,
  expires_at: null,
}

const IPV4 = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}(\/(3[0-2]|[12]?\d))?$/
const IPV6 = /^[0-9a-fA-F:]+:[0-9a-fA-F:.]*(\/(12[0-8]|1[01]\d|\d?\d))?$/

function parseIpList(text: string) {
  const lines = text
    .split(/[\n,]/)
    .map((l) => l.trim())
    .filter(Boolean)
  const invalid = lines.find((l) => !IPV4.test(l) && !IPV6.test(l)) ?? null
  return { lines, invalid }
}

const PRIORITIES: KeyPriority[] = ["high", "normal", "low"]
const PRIORITY_OPTIONS = PRIORITIES.map((value) => ({ value, label: t.keys.priority[value] }))

function toInput(key: Key | null, defaultProjectId: string): KeyInput {
  if (!key) return { ...EMPTY, project_id: defaultProjectId }
  return {
    name: key.name,
    group: key.group ?? "",
    note: key.note ?? "",
    project_id: key.project_id,
    models: key.models,
    priority: key.priority,
    rpm_limit: key.rpm_limit,
    tpm_limit: key.tpm_limit,
    max_concurrency: key.max_concurrency,
    daily_token_limit: key.daily_token_limit,
    monthly_token_limit: key.monthly_token_limit,
    token_quota: key.token_quota,
    ip_allowlist: key.ip_allowlist ?? [],
    max_tokens_cap: key.max_tokens_cap ?? 0,
    expires_at: key.expires_at,
  }
}

/** How many advanced (folded) settings differ from their defaults. */
function countAdvanced(input: KeyInput, ipText: string, isMember: boolean) {
  const limits = [
    input.rpm_limit,
    input.tpm_limit,
    input.max_concurrency,
    input.daily_token_limit,
    input.monthly_token_limit,
    input.token_quota,
    input.max_tokens_cap,
  ]
  return (
    (input.group.trim() ? 1 : 0) +
    (input.note.trim() ? 1 : 0) +
    limits.filter((n) => n > 0).length +
    (ipText.trim() ? 1 : 0) +
    (!isMember && input.priority !== "normal" ? 1 : 0)
  )
}

/** End of the picked local day, as RFC3339 UTC. */
function endOfDayIso(date: Date) {
  const d = new Date(date)
  d.setHours(23, 59, 59, 0)
  return d.toISOString()
}

function ModelsPicker({
  value,
  onChange,
  options,
}: {
  value: string[]
  onChange: (value: string[]) => void
  options: string[]
}) {
  const anchor = useComboboxAnchor()
  // Keep models that were granted but no longer exist visible, so they can be removed.
  const items = Array.from(new Set([...options, ...value]))

  return (
    <Combobox
      multiple
      autoHighlight
      items={items}
      value={value}
      onValueChange={(next) => onChange(next as string[])}
    >
      <ComboboxChips ref={anchor}>
        <ComboboxValue>
          {(values: string[]) => (
            <Fragment>
              {values.map((v) => (
                <ComboboxChip key={v}>{v}</ComboboxChip>
              ))}
              <ComboboxChipsInput
                id="key-models"
                placeholder={values.length === 0 ? t.keys.form.modelsPlaceholder : ""}
              />
            </Fragment>
          )}
        </ComboboxValue>
      </ComboboxChips>
      <ComboboxContent anchor={anchor}>
        <ComboboxEmpty>{t.keys.form.noModels}</ComboboxEmpty>
        <ComboboxList>
          {(item: string) => (
            <ComboboxItem key={item} value={item}>
              {item}
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  )
}

function ExpiryPicker({
  value,
  onChange,
}: {
  value: string | null
  onChange: (value: string | null) => void
}) {
  const [open, setOpen] = useState(false)
  const selected = value ? new Date(value) : undefined
  const today = new Date()
  today.setHours(0, 0, 0, 0)

  return (
    <div className="flex items-center gap-2">
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger
          render={
            <Button
              id="key-expires"
              type="button"
              variant="outline"
              size="sm"
              className="justify-start font-normal"
            />
          }
        >
          <CalendarIcon data-icon="inline-start" aria-hidden="true" />
          {value ? formatDate(value) : t.keys.form.expiresNever}
        </PopoverTrigger>
        <PopoverContent className="w-auto p-0" align="start">
          <Calendar
            mode="single"
            selected={selected}
            disabled={{ before: today }}
            onSelect={(date) => {
              onChange(date ? endOfDayIso(date) : null)
              setOpen(false)
            }}
          />
        </PopoverContent>
      </Popover>
      {value ? (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          onClick={() => onChange(null)}
        >
          <XIcon data-icon="inline-start" aria-hidden="true" />
          {t.keys.form.clearDate}
        </Button>
      ) : null}
    </div>
  )
}

export function KeyFormSheet({
  open,
  onOpenChange,
  editing,
  modelOptions,
  groupOptions = [],
  projects,
  isMember = false,
  defaultProjectId = DEFAULT_PROJECT_ID,
  onCreated,
  bulk = false,
  onBulkCreated,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  editing: Key | null
  modelOptions: string[]
  /** Existing group labels, offered as suggestions. */
  groupOptions?: string[]
  projects: Project[]
  /** Project members: priority is fixed to normal and the project is required. */
  isMember?: boolean
  /** Pre-selected project for new keys (e.g. the page's project filter). */
  defaultProjectId?: string
  onCreated: (secret: string, key: Key) => void
  /** Bulk mode: the name is a prefix, and count keys are created at once. */
  bulk?: boolean
  onBulkCreated?: (items: { key: Key; secret: string }[], error?: string) => void
}) {
  const queryClient = useQueryClient()
  const [form, setForm] = useState<KeyInput>(EMPTY)
  const [touched, setTouched] = useState(false)
  const [ipText, setIpText] = useState("")
  const [count, setCount] = useState(10)
  const [advancedOpen, setAdvancedOpen] = useState(false)
  // Admins moving a key to another project may take its usage history along.
  const [migrateUsage, setMigrateUsage] = useState(false)

  // The detail page passes a key from a stats query that refetches in the background, so
  // `editing` gets a new identity on every refetch. Reset only when the sheet opens or a
  // different key is edited, reading the latest record through a ref; otherwise a refetch
  // would wipe whatever the user is typing.
  const editingRef = useRef(editing)
  useEffect(() => {
    editingRef.current = editing
  })
  const editingId = editing?.id
  useEffect(() => {
    if (open) {
      const current = editingRef.current
      const initial = toInput(current, defaultProjectId)
      const initialIps = initial.ip_allowlist.join("\n")
      setForm(initial)
      setIpText(initialIps)
      setTouched(false)
      setMigrateUsage(false)
      // New keys start simple; when editing, show limits that are already set.
      setAdvancedOpen(current !== null && countAdvanced(initial, initialIps, isMember) > 0)
    }
  }, [open, editingId, defaultProjectId, isMember])

  // Keep the key's current project selectable even if the list hasn't loaded yet.
  const projectOptions = projects.some((p) => p.id === form.project_id)
    ? projects.map((p) => ({ value: p.id, label: projectName(p.id, p.name) }))
    : [
        { value: form.project_id, label: projectName(form.project_id, editing?.project_name ?? "") || form.project_id },
        ...projects.map((p) => ({ value: p.id, label: projectName(p.id, p.name) })),
      ]

  const bulkSave = useMutation({
    mutationFn: (input: KeyInput) => api.keys.bulkCreate({ ...input, count, name_prefix: input.name }),
    onSuccess: (result) => {
      queryClient.invalidateQueries({ queryKey: queryKeys.keys })
      queryClient.invalidateQueries({ queryKey: queryKeys.projects })
      onOpenChange(false)
      onBulkCreated?.(result.items, result.error)
    },
    onError: (error) => {
      if (isLicenseRequired(error)) return
      toast.error(t.common.requestFailed, { description: error.message })
    },
  })

  const save = useMutation({
    mutationFn: (input: KeyInput): Promise<{ key: Key; secret?: string }> =>
      editing
        ? api.keys.update(editing.id, movingProject && migrateUsage ? { ...input, migrate_usage: true } : input)
        : api.keys.create(input),
    onSuccess: (result) => {
      queryClient.invalidateQueries({ queryKey: queryKeys.keys })
      queryClient.invalidateQueries({ queryKey: queryKeys.projects })
      onOpenChange(false)
      if (result.secret) {
        toast.success(t.keys.form.created)
        onCreated(result.secret, result.key)
      } else {
        toast.success(t.keys.form.updated)
      }
    },
    onError: (error) => {
      if (isLicenseRequired(error)) return
      toast.error(t.common.requestFailed, { description: error.message })
    },
  })

  const nameError = touched && !form.name.trim() ? t.keys.form.nameRequired : null
  const projectMissing = isMember && !projects.some((p) => p.id === form.project_id)
  const projectError = touched && projectMissing ? t.keys.form.projectRequired : null
  const ipParsed = parseIpList(ipText)
  const ipError = touched && ipParsed.invalid ? t.keys.form.ipAllowlistInvalid(ipParsed.invalid) : null
  // With a single possible project there is nothing to choose; hide the picker.
  const showProject = projectOptions.length > 1 || projectMissing
  const movingProject = !!editing && !bulk && !isMember && form.project_id !== editing.project_id
  const set = <K extends keyof KeyInput>(key: K, value: KeyInput[K]) =>
    setForm((prev) => ({ ...prev, [key]: value }))

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setTouched(true)
    // The IP allowlist is in the folded section: open it so the error shows.
    if (ipParsed.invalid) setAdvancedOpen(true)
    if (!form.name.trim() || ipParsed.invalid || projectMissing) return
    ;(bulk ? bulkSave : save).mutate({
      ...form,
      name: form.name.trim(),
      group: form.group.trim(),
      note: form.note.trim(),
      ip_allowlist: ipParsed.lines,
      ...(isMember ? { priority: "normal" as const } : {}),
    })
  }

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="w-full gap-0 sm:max-w-md">
        <form noValidate onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col" data-testid="key-form" data-mode={bulk ? "bulk" : editing ? "edit" : "create"}>
          <SheetHeader>
            <SheetTitle>
              {bulk ? t.bulk.createTitle : editing ? t.keys.form.editTitle : t.keys.form.createTitle}
            </SheetTitle>
            {isMember && editing ? (
              <SheetDescription>{t.keys.form.tightenOnly}</SheetDescription>
            ) : null}
          </SheetHeader>

          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-2">
            <FieldGroup className="gap-5">
              <Field className="gap-2" data-invalid={nameError ? true : undefined}>
                <FieldLabel htmlFor="key-name">{bulk ? t.bulk.namePrefix : t.keys.form.name}</FieldLabel>
                <Input
                  id="key-name"
                  value={form.name}
                  placeholder={t.keys.form.namePlaceholder}
                  onChange={(e) => set("name", e.target.value)}
                  aria-invalid={nameError ? true : undefined}
                  maxLength={bulk ? 56 : 64}
                  autoFocus
                />
                {nameError ? <FieldError>{nameError}</FieldError> : null}
                {bulk && !nameError ? (
                  <FieldDescription>
                    {t.bulk.namePrefixHint(`${form.name.trim() || "team"}-${"1".padStart(Math.max(3, String(count).length), "0")}`)}
                  </FieldDescription>
                ) : null}
              </Field>


              {bulk ? (
                <LimitField
                  id="key-bulk-count"
                  label={t.bulk.count}
                  value={count}
                  min={1}
                  max={500}
                  onChange={(v) => setCount(Math.min(500, Math.max(1, v)))}
                />
              ) : null}

              {showProject ? (
                <Field className="gap-2" data-invalid={projectError ? true : undefined}>
                  <FieldLabel htmlFor="key-project">{t.keys.form.project}</FieldLabel>
                  <Select
                    value={form.project_id}
                    onValueChange={(v) => set("project_id", String(v))}
                    items={projectOptions}
                  >
                    <SelectTrigger id="key-project" size="sm" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {projectOptions.map((o) => (
                        <SelectItem key={o.value} value={o.value}>
                          {o.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  {projectError ? (
                    <FieldError>{projectError}</FieldError>
                  ) : isMember && projects.length === 0 ? (
                    <FieldDescription>{t.keys.form.noProjects}</FieldDescription>
                  ) : movingProject && !migrateUsage ? (
                    <FieldDescription>{t.keys.form.moveKeepsUsage}</FieldDescription>
                  ) : null}
                  {movingProject ? (
                    <Field orientation="horizontal" className="items-start gap-2 pt-1">
                      <Checkbox
                        id="key-migrate-usage"
                        checked={migrateUsage}
                        onCheckedChange={(c) => setMigrateUsage(Boolean(c))}
                      />
                      <div className="flex flex-col gap-1">
                        <FieldLabel htmlFor="key-migrate-usage" className="font-normal">
                          {t.keys.form.migrateUsage}
                        </FieldLabel>
                        {migrateUsage ? <FieldDescription>{t.keys.form.migrateUsageHint}</FieldDescription> : null}
                      </div>
                    </Field>
                  ) : null}
                </Field>
              ) : null}

              <Field className="gap-2">
                <FieldLabel htmlFor="key-models">{t.keys.form.models}</FieldLabel>
                <ModelsPicker
                  value={form.models}
                  onChange={(v) => set("models", v)}
                  options={modelOptions}
                />
              </Field>

              <Field className="gap-2">
                <FieldLabel htmlFor="key-expires">{t.keys.form.expiresAt}</FieldLabel>
                <ExpiryPicker
                  value={form.expires_at}
                  onChange={(v) => set("expires_at", v)}
                />
              </Field>

              <AdvancedSection
                open={advancedOpen}
                onOpenChange={setAdvancedOpen}
                setCount={countAdvanced(form, ipText, isMember)}
              >
                <Field className="gap-2">
                  <FieldLabel htmlFor="key-group">{t.keys.form.group}</FieldLabel>
                  <Input
                    id="key-group"
                    value={form.group}
                    placeholder={t.keys.form.groupPlaceholder}
                    onChange={(e) => set("group", e.target.value)}
                    maxLength={50}
                    list="key-group-options"
                    autoComplete="off"
                  />
                  <datalist id="key-group-options">
                    {groupOptions.map((g) => (
                      <option key={g} value={g} />
                    ))}
                  </datalist>
                </Field>
                <Field className="gap-2">
                  <FieldLabel htmlFor="key-note">{t.keys.form.note}</FieldLabel>
                  <Textarea
                    id="key-note"
                    value={form.note}
                    rows={2}
                    placeholder={t.keys.form.notePlaceholder}
                    onChange={(e) => set("note", e.target.value)}
                    maxLength={500}
                  />
                </Field>

                {isMember ? null : (
                  <Field className="gap-2">
                    <FieldLabel id="key-priority-label">{t.keys.form.priority}</FieldLabel>
                    <SegmentedControl<KeyPriority>
                      value={form.priority}
                      onValueChange={(v) => set("priority", v)}
                      ariaLabelledBy="key-priority-label"
                      options={PRIORITY_OPTIONS}
                    />
                  </Field>
                )}

                <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
                  <LimitField
                    id="key-rpm"
                    label={t.keys.form.rpm}
                    value={form.rpm_limit}
                    onChange={(v) => set("rpm_limit", v)}
                    step={10}
                    zeroLabel={t.common.unlimited}
                  />
                  <LimitField
                    id="key-tpm"
                    label={t.keys.form.tpm}
                    value={form.tpm_limit}
                    onChange={(v) => set("tpm_limit", v)}
                    step={1000}
                    zeroLabel={t.common.unlimited}
                  />
                  <LimitField
                    id="key-concurrency"
                    label={t.keys.form.concurrency}
                    value={form.max_concurrency}
                    onChange={(v) => set("max_concurrency", v)}
                    zeroLabel={t.common.unlimited}
                  />
                  <LimitField
                    id="key-daily"
                    label={t.keys.form.dailyLimit}
                    value={form.daily_token_limit}
                    onChange={(v) => set("daily_token_limit", v)}
                    step={100000}
                    zeroLabel={t.common.unlimited}
                    description={
                      editing ? t.keys.form.quotaHint(formatNumber(editing.tokens_today)) : undefined
                    }
                  />
                  <LimitField
                    id="key-monthly"
                    label={t.keys.form.monthlyLimit}
                    value={form.monthly_token_limit}
                    onChange={(v) => set("monthly_token_limit", v)}
                    step={1000000}
                    zeroLabel={t.common.unlimited}
                    description={
                      editing ? t.keys.form.quotaHint(formatNumber(editing.tokens_month)) : undefined
                    }
                  />
                  <LimitField
                    id="key-quota"
                    label={t.keys.form.quota}
                    value={form.token_quota}
                    onChange={(v) => set("token_quota", v)}
                    step={100000}
                    zeroLabel={t.common.unlimited}
                    description={
                      editing ? t.keys.form.quotaHint(formatNumber(editing.tokens_used)) : undefined
                    }
                  />
                </div>

                <LimitField
                  id="key-max-tokens"
                  label={t.keys.form.maxTokensCap}
                  value={form.max_tokens_cap}
                  onChange={(v) => set("max_tokens_cap", v)}
                  step={256}
                  zeroLabel={t.common.unlimited}
                  description={t.keys.form.maxTokensCapHint}
                />

                <Field className="gap-2" data-invalid={ipError ? true : undefined}>
                  <FieldLabel htmlFor="key-ips">{t.keys.form.ipAllowlist}</FieldLabel>
                  <Textarea
                    id="key-ips"
                    value={ipText}
                    rows={3}
                    placeholder={t.keys.form.ipAllowlistPlaceholder}
                    onChange={(e) => setIpText(e.target.value)}
                    aria-invalid={ipError ? true : undefined}
                    className="font-mono"
                  />
                  {ipError ? <FieldError>{ipError}</FieldError> : null}
                </Field>
              </AdvancedSection>
            </FieldGroup>
          </div>

          <SheetFooter className="flex-row justify-end gap-2 border-t">
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
            >
              {t.common.cancel}
            </Button>
            <Button type="submit" disabled={(save.isPending || bulkSave.isPending)} data-testid="form-submit">
              {(save.isPending || bulkSave.isPending) ? <Spinner data-icon="inline-start" /> : null}
              {editing ? t.common.save : bulk ? t.bulk.createN(formatNumber(count)) : t.common.create}
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}
