// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQueryClient } from "@tanstack/react-query"
import { PlusIcon, Trash2Icon } from "lucide-react"
import { useEffect, useRef, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { AdvancedSection } from "@/components/advanced-section"
import { EngineStats } from "@/components/engine-stats"
import { LimitField } from "@/components/limit-field"
import { SegmentedControl } from "@/components/segmented-control"
import { TagInput } from "@/components/tag-input"
import { Frame, FrameHeader, FramePanel, FrameTitle } from "@/components/reui/frame"
import { Button } from "@/components/ui/button"
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
} from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select"
import {
  Sheet,
  SheetContent,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import {
  MASKED_SECRET,
  api,
  isLicenseRequired,
  queryKeys,
  type Model,
  type ModelInput,
  type ModelThinking,
  type Upstream,
  type UpstreamInput,
} from "@/lib/api"
import { t } from "@/lib/strings"
import {
  PRESETS,
  PRESET_ORDER,
  presetOf,
  urlForPreset,
  type UpstreamPreset,
} from "./providers"

import { CacheFields } from "./cache-fields"
import { RoutingFields } from "./routing-fields"

/** Form row: `keyKept` marks an existing key the admin did not retype. */
type UpstreamRow = UpstreamInput & { rowId: string; keyKept: boolean; preset: UpstreamPreset }

type Form = Omit<ModelInput, "upstreams"> & { upstreams: UpstreamRow[] }

let rowSeq = 0
const newRowId = () => `row-${++rowSeq}`

function emptyUpstream(): UpstreamRow {
  return {
    rowId: newRowId(),
    url: "",
    upstream_model: "",
    api_key: "",
    weight: 1,
    enabled: true,
    keyKept: false,
    provider: "openai",
    preset: "openai",
  }
}

const EMPTY: Form = {
  name: "",
  enabled: true,
  input_price: 0,
  output_price: 0,
  max_concurrency: 0,
  priority_scheduling: false,
  aliases: [],
  fallback_models: [],
  context_window: 0,
  long_context_model: "",
  ref_input_price: 0,
  ref_output_price: 0,
  ref_label: "",
  thinking: "",
  max_tokens_cap: 0,
  block_image: false,
  block_audio: false,
  request_price: 0,
  cache_mode: "",
  cache_ttl: 3600,
  upstreams: [],
}

const ALIAS_RE = /^[A-Za-z0-9._:/-]{1,100}$/

const THINKING_OPTIONS = (["", "off", "on"] as const).map((value) => ({
  value: value as ModelThinking,
  label: t.models.form.thinkingMode[value],
}))


function toForm(model: Model | null): Form {
  if (!model) return { ...EMPTY, upstreams: [emptyUpstream()] }
  return {
    name: model.name,
    enabled: model.enabled,
    input_price: model.input_price,
    output_price: model.output_price,
    max_concurrency: model.max_concurrency,
    priority_scheduling: model.priority_scheduling,
    aliases: model.aliases ?? [],
    fallback_models: model.fallback_models ?? [],
    context_window: model.context_window ?? 0,
    long_context_model: model.long_context_model ?? "",
    ref_input_price: model.ref_input_price ?? 0,
    ref_output_price: model.ref_output_price ?? 0,
    ref_label: model.ref_label ?? "",
    thinking: model.thinking ?? "",
    max_tokens_cap: model.max_tokens_cap ?? 0,
    block_image: model.block_image ?? false,
    block_audio: model.block_audio ?? false,
    request_price: model.request_price ?? 0,
    cache_mode: model.cache_mode ?? "",
    cache_ttl: model.cache_ttl || EMPTY.cache_ttl,
    upstreams: model.upstreams.map((u) => ({
      rowId: newRowId(),
      id: u.id,
      url: u.url,
      upstream_model: u.upstream_model,
      // The server never returns the real key; an empty field means "keep".
      api_key: "",
      weight: u.weight,
      enabled: u.enabled,
      keyKept: u.api_key !== "",
      provider: u.provider ?? "openai",
      preset: presetOf(u.provider, u.url),
    })),
  }
}

/** How many advanced (folded) settings differ from their defaults. */
function countAdvanced(form: Form) {
  return [
    form.input_price > 0,
    form.output_price > 0,
    form.request_price > 0,
    form.aliases.length > 0,
    form.fallback_models.length > 0 || form.context_window > 0 || form.long_context_model !== "",
    form.max_concurrency > 0,
    form.priority_scheduling,
    form.ref_input_price > 0 || form.ref_output_price > 0,
    form.thinking !== "",
    form.max_tokens_cap > 0,
    form.block_image || form.block_audio,
    form.cache_mode !== "",
  ].filter(Boolean).length
}

type Errors = {
  name?: string
  upstreams?: string
  rows: Record<string, { url?: string; upstream_model?: string }>
}

function validate(form: Form): Errors {
  const errors: Errors = { rows: {} }
  if (!form.name.trim()) errors.name = t.models.form.nameRequired
  if (form.upstreams.length === 0) errors.upstreams = t.models.form.upstreamsRequired
  for (const u of form.upstreams) {
    const row: { url?: string; upstream_model?: string } = {}
    if (!/^https?:\/\/\S+$/i.test(u.url.trim())) row.url = t.models.form.upstreamUrlInvalid
    if (!u.upstream_model.trim()) row.upstream_model = t.models.form.upstreamModelRequired
    if (row.url || row.upstream_model) errors.rows[u.rowId] = row
  }
  return errors
}

function hasErrors(e: Errors) {
  return Boolean(e.name || e.upstreams || Object.keys(e.rows).length > 0)
}

function toPayload(form: Form): ModelInput {
  return {
    name: form.name.trim(),
    enabled: form.enabled,
    input_price: form.input_price,
    output_price: form.output_price,
    max_concurrency: form.max_concurrency,
    priority_scheduling: form.priority_scheduling,
    aliases: form.aliases,
    fallback_models: form.fallback_models,
    context_window: form.context_window,
    long_context_model: form.long_context_model,
    ref_input_price: form.ref_input_price,
    ref_output_price: form.ref_output_price,
    ref_label: form.ref_label.trim(),
    thinking: form.thinking,
    max_tokens_cap: form.max_tokens_cap,
    block_image: form.block_image,
    block_audio: form.block_audio,
    request_price: form.request_price,
    cache_mode: form.cache_mode,
    cache_ttl: form.cache_ttl,
    upstreams: form.upstreams.map((u) => {
      const typed = u.api_key.trim()
      return {
        ...(u.id ? { id: u.id } : {}),
        url: u.url.trim().replace(/\/+$/, ""),
        upstream_model: u.upstream_model.trim(),
        api_key: typed !== "" ? typed : u.keyKept ? MASKED_SECRET : "",
        weight: Math.max(1, Math.round(u.weight)),
        enabled: u.enabled,
        provider: PRESETS[u.preset].provider,
      }
    }),
  }
}

function UpstreamEditor({
  index,
  row,
  errors,
  canRemove,
  showWeight,
  engine,
  onChange,
  onRemove,
}: {
  index: number
  row: UpstreamRow
  /** Live stats for an existing upstream; undefined for new rows. */
  engine?: Upstream["engine"]
  errors?: { url?: string; upstream_model?: string }
  canRemove: boolean
  /** Weight only matters with several upstreams. */
  showWeight: boolean
  onChange: (patch: Partial<UpstreamRow>) => void
  onRemove: () => void
}) {
  const base = `upstream-${row.rowId}`
  const preset = PRESETS[row.preset]
  const presetOptions = PRESET_ORDER.map((p) => ({ value: p, label: t.models.form.providers[p] }))
  return (
    <Frame dense spacing="sm" className="w-full">
      <FrameHeader className="flex-row items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <FrameTitle className="text-sm font-medium">{t.models.form.upstreamN(index + 1)}</FrameTitle>
          {engine !== undefined ? <EngineStats engine={engine} /> : null}
        </div>
        <div className="flex items-center gap-2">
          <Switch
            id={`${base}-enabled`}
            size="sm"
            checked={row.enabled}
            onCheckedChange={(checked) => onChange({ enabled: checked })}
            aria-label={t.models.form.upstreamEnabled}
          />
          <Button
            type="button"
            variant="ghost"
            size="icon-sm"
            disabled={!canRemove}
            onClick={onRemove}
            aria-label={t.models.form.removeUpstream}
          >
            <Trash2Icon aria-hidden="true" />
          </Button>
        </div>
      </FrameHeader>
      <FramePanel>
        <FieldGroup className="gap-4">
          <Field className="gap-2">
            <FieldLabel htmlFor={`${base}-provider`}>{t.models.form.provider}</FieldLabel>
            <Select
              value={row.preset}
              onValueChange={(v) => {
                const next = String(v) as UpstreamPreset
                onChange({
                  preset: next,
                  provider: PRESETS[next].provider,
                  url: urlForPreset(row.url, next),
                })
              }}
              items={presetOptions}
            >
              <SelectTrigger id={`${base}-provider`} size="sm" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {presetOptions.map((o) => (
                  <SelectItem key={o.value} value={o.value}>
                    {o.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <FieldDescription>{t.models.form.providerHints[row.preset]}</FieldDescription>
          </Field>
          <Field className="gap-2" data-invalid={errors?.url ? true : undefined}>
            <FieldLabel htmlFor={`${base}-url`}>{t.models.form.upstreamUrl}</FieldLabel>
            <Input
              id={`${base}-url`}
              value={row.url}
              placeholder={preset.placeholder}
              onChange={(e) => onChange({ url: e.target.value })}
              aria-invalid={errors?.url ? true : undefined}
              inputMode="url"
              className="font-mono"
            />
            {errors?.url ? <FieldError>{errors.url}</FieldError> : null}
          </Field>
          <div
            className={
              showWeight ? "grid grid-cols-1 gap-4 sm:grid-cols-[1fr_7rem]" : "grid grid-cols-1 gap-4"
            }
          >
            <Field className="gap-2" data-invalid={errors?.upstream_model ? true : undefined}>
              <FieldLabel htmlFor={`${base}-model`}>{t.models.form.upstreamModel}</FieldLabel>
              <Input
                id={`${base}-model`}
                value={row.upstream_model}
                placeholder={t.models.form.providerModelPlaceholders[row.preset]}
                onChange={(e) => onChange({ upstream_model: e.target.value })}
                aria-invalid={errors?.upstream_model ? true : undefined}
                className="font-mono"
              />
              {errors?.upstream_model ? <FieldError>{errors.upstream_model}</FieldError> : null}
            </Field>
            {showWeight ? (
              <LimitField
                id={`${base}-weight`}
                label={t.models.form.weight}
                value={row.weight}
                min={1}
                onChange={(v) => onChange({ weight: v })}
              />
            ) : null}
          </div>
          <Field className="gap-2">
            <FieldLabel htmlFor={`${base}-key`}>{t.models.form.upstreamKey}</FieldLabel>
            <Input
              id={`${base}-key`}
              type="password"
              autoComplete="off"
              value={row.api_key}
              placeholder={
                row.keyKept
                  ? t.models.form.upstreamKeyKeep
                  : row.preset === "openai"
                    ? t.models.form.upstreamKeyPlaceholder
                    : row.preset === "bedrock"
                      ? t.models.form.upstreamKeyBedrock
                      : t.models.form.upstreamKeyCloud
              }
              onChange={(e) => onChange({ api_key: e.target.value })}
            />
          </Field>
        </FieldGroup>
      </FramePanel>
    </Frame>
  )
}

export function ModelFormSheet({
  open,
  onOpenChange,
  editing,
  models,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  editing: Model | null
  /** All models, for the fallback choice (the edited one is excluded). */
  models: Model[]
}) {
  const queryClient = useQueryClient()
  const [form, setForm] = useState<Form>(EMPTY)
  const [touched, setTouched] = useState(false)
  const [advancedOpen, setAdvancedOpen] = useState(false)

  // The detail page passes a model from a query that refetches in the background, so
  // `editing` gets a new identity every few seconds. Reset only when the sheet opens or
  // a different model is edited, reading the latest record through a ref; otherwise a
  // refetch would wipe whatever the user is typing.
  const editingRef = useRef(editing)
  useEffect(() => {
    editingRef.current = editing
  })
  const editingId = editing?.id
  useEffect(() => {
    if (open) {
      const current = editingRef.current
      const initial = toForm(current)
      setForm(initial)
      setTouched(false)
      // New models start simple; when editing, show settings that are already set.
      setAdvancedOpen(current !== null && countAdvanced(initial) > 0)
    }
  }, [open, editingId])

  const save = useMutation({
    mutationFn: (input: ModelInput) =>
      editing ? api.models.update(editing.id, input) : api.models.create(input),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.models })
      onOpenChange(false)
      toast.success(editing ? t.models.form.updated : t.models.form.created)
    },
    onError: (error) => {
      if (!isLicenseRequired(error))
        toast.error(t.common.requestFailed, { description: error.message })
    },
  })

  const otherModels = models.filter((m) => m.id !== editing?.id).map((m) => m.name)

  const errors = touched ? validate(form) : { rows: {} as Errors["rows"] }
  const set = <K extends keyof Form>(key: K, value: Form[K]) =>
    setForm((prev) => ({ ...prev, [key]: value }))
  const patchRow = (rowId: string, patch: Partial<UpstreamRow>) =>
    setForm((prev) => ({
      ...prev,
      upstreams: prev.upstreams.map((u) => (u.rowId === rowId ? { ...u, ...patch } : u)),
    }))

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setTouched(true)
    if (hasErrors(validate(form))) return
    save.mutate(toPayload(form))
  }

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="w-full gap-0 sm:max-w-xl">
        <form noValidate onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col">
          <SheetHeader>
            <SheetTitle>
              {editing ? t.models.form.editTitle : t.models.form.createTitle}
            </SheetTitle>
          </SheetHeader>

          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-2">
            <FieldGroup className="gap-5">
              <Field className="gap-2" data-invalid={errors.name ? true : undefined}>
                <FieldLabel htmlFor="model-name">{t.models.form.name}</FieldLabel>
                <Input
                  id="model-name"
                  value={form.name}
                  placeholder={t.models.form.namePlaceholder}
                  onChange={(e) => set("name", e.target.value)}
                  aria-invalid={errors.name ? true : undefined}
                  className="font-mono"
                  autoFocus
                />
                {errors.name ? <FieldError>{errors.name}</FieldError> : null}
              </Field>

              <div className="flex flex-col gap-3">
                <div className="flex items-end justify-between gap-3">
                  <span className="text-sm font-medium">{t.models.form.upstreams}</span>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => set("upstreams", [...form.upstreams, emptyUpstream()])}
                  >
                    <PlusIcon data-icon="inline-start" aria-hidden="true" />
                    {t.models.form.addUpstream}
                  </Button>
                </div>
                {form.upstreams.map((row, i) => (
                  <UpstreamEditor
                    key={row.rowId}
                    index={i}
                    row={row}
                    errors={errors.rows[row.rowId]}
                    canRemove={form.upstreams.length > 1}
                    showWeight={form.upstreams.length > 1 || row.weight !== 1}
                    engine={
                      row.id ? editing?.upstreams.find((u) => u.id === row.id)?.engine : undefined
                    }
                    onChange={(patch) => patchRow(row.rowId, patch)}
                    onRemove={() =>
                      set(
                        "upstreams",
                        form.upstreams.filter((u) => u.rowId !== row.rowId)
                      )
                    }
                  />
                ))}
                {errors.upstreams ? <FieldError>{errors.upstreams}</FieldError> : null}
              </div>

              <Field orientation="horizontal" className="items-center justify-between gap-4">
                <FieldLabel htmlFor="model-enabled">{t.models.form.enabled}</FieldLabel>
                <Switch
                  id="model-enabled"
                  checked={form.enabled}
                  onCheckedChange={(checked) => set("enabled", checked)}
                />
              </Field>

              <AdvancedSection
                open={advancedOpen}
                onOpenChange={setAdvancedOpen}
                setCount={countAdvanced(form)}
              >
                <fieldset className="flex flex-col gap-2">
                  <legend className="mb-2 text-sm font-medium">{t.models.form.priceGroup}</legend>
                  <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
                    <LimitField
                      id="model-input-price"
                      label={t.models.form.inputPrice}
                      value={form.input_price}
                      onChange={(v) => set("input_price", v)}
                      step={0.1}
                      decimals
                    />
                    <LimitField
                      id="model-output-price"
                      label={t.models.form.outputPrice}
                      value={form.output_price}
                      onChange={(v) => set("output_price", v)}
                      step={0.1}
                      decimals
                    />
                  </div>
                </fieldset>

                <LimitField
                  id="model-request-price"
                  label={t.models.form.requestPrice}
                  value={form.request_price}
                  onChange={(v) => set("request_price", v)}
                  step={0.01}
                  decimals
                  description={t.models.form.requestPriceHint}
                />

                <div className="flex flex-col gap-2">
                  <Field className="gap-2">
                    <FieldLabel htmlFor="model-ref-label">{t.models.form.refLabel}</FieldLabel>
                    <Input
                      id="model-ref-label"
                      value={form.ref_label}
                      maxLength={100}
                      placeholder={t.models.form.refLabelPlaceholder}
                      onChange={(e) => set("ref_label", e.target.value)}
                    />
                  </Field>
                  <fieldset className="flex flex-col gap-2">
                  <legend className="mb-2 text-sm font-medium">{t.models.form.refPriceGroup}</legend>
                  <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
                    <LimitField
                      id="model-ref-input-price"
                      label={t.models.form.refInputPrice}
                      value={form.ref_input_price}
                      onChange={(v) => set("ref_input_price", v)}
                      step={0.1}
                      decimals
                    />
                    <LimitField
                      id="model-ref-output-price"
                      label={t.models.form.refOutputPrice}
                      value={form.ref_output_price}
                      onChange={(v) => set("ref_output_price", v)}
                      step={0.1}
                      decimals
                    />
                  </div>
                  <FieldDescription>{t.models.form.refPriceNote}</FieldDescription>
                  </fieldset>
                </div>

                <Field className="gap-2">
                  <FieldLabel htmlFor="model-aliases">{t.models.form.aliases}</FieldLabel>
                  <TagInput
                    id="model-aliases"
                    value={form.aliases}
                    onChange={(v) => set("aliases", v)}
                    placeholder={t.models.form.aliasesPlaceholder}
                    removeLabel={t.models.form.removeAlias}
                    pattern={ALIAS_RE}
                  />
                </Field>

                <RoutingFields
                  value={form}
                  onChange={(patch) => setForm((prev) => ({ ...prev, ...patch }))}
                  candidates={otherModels}
                />

                <LimitField
                  id="model-concurrency"
                  label={t.models.form.maxConcurrency}
                  value={form.max_concurrency}
                  onChange={(v) => set("max_concurrency", v)}
                  zeroLabel={t.common.unlimited}
                  description={t.models.form.maxConcurrencyHint}
                />

                <Field orientation="horizontal" className="items-center justify-between gap-4">
                  <FieldContent>
                    <FieldLabel htmlFor="model-priority">
                      {t.models.form.priorityScheduling}
                    </FieldLabel>
                    <FieldDescription>{t.models.form.priorityHint}</FieldDescription>
                  </FieldContent>
                  <Switch
                    id="model-priority"
                    checked={form.priority_scheduling}
                    onCheckedChange={(checked) => set("priority_scheduling", checked)}
                  />
                </Field>

                <fieldset className="flex flex-col gap-5" data-testid="model-request-options">
                  <legend className="mb-2 text-sm font-medium">{t.models.form.requestGroup}</legend>
                  <Field className="gap-2">
                    <FieldLabel id="model-thinking-label">{t.models.form.thinking}</FieldLabel>
                    <SegmentedControl<ModelThinking>
                      value={form.thinking}
                      onValueChange={(v) => set("thinking", v)}
                      ariaLabelledBy="model-thinking-label"
                      options={THINKING_OPTIONS}
                    />
                    <FieldDescription>{t.models.form.thinkingHint}</FieldDescription>
                  </Field>
                  <LimitField
                    id="model-max-tokens"
                    label={t.models.form.maxTokensCap}
                    value={form.max_tokens_cap}
                    onChange={(v) => set("max_tokens_cap", v)}
                    step={256}
                    zeroLabel={t.common.unlimited}
                    description={t.models.form.maxTokensCapHint}
                  />
                  <Field orientation="horizontal" className="items-center justify-between gap-4">
                    <FieldLabel htmlFor="model-image-input">{t.models.form.imageInput}</FieldLabel>
                    <Switch
                      id="model-image-input"
                      checked={!form.block_image}
                      onCheckedChange={(checked) => set("block_image", !checked)}
                    />
                  </Field>
                  <Field orientation="horizontal" className="items-center justify-between gap-4">
                    <FieldLabel htmlFor="model-audio-input">{t.models.form.audioInput}</FieldLabel>
                    <Switch
                      id="model-audio-input"
                      checked={!form.block_audio}
                      onCheckedChange={(checked) => set("block_audio", !checked)}
                    />
                  </Field>
                </fieldset>

                <CacheFields
                  value={form}
                  onChange={(patch) => setForm((prev) => ({ ...prev, ...patch }))}
                  editing={editing}
                />
              </AdvancedSection>
            </FieldGroup>
          </div>

          <SheetFooter className="flex-row justify-end gap-2 border-t">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              {t.common.cancel}
            </Button>
            <Button type="submit" disabled={save.isPending}>
              {save.isPending ? <Spinner data-icon="inline-start" /> : null}
              {editing ? t.common.save : t.common.create}
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}
