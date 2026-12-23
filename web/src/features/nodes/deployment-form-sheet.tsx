// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useEffect, useMemo, useRef, useState, type FormEvent, type ReactNode } from "react"
import { toast } from "sonner"

import { AdvancedSection } from "@/components/advanced-section"
import { LimitField } from "@/components/limit-field"
import { Alert, AlertDescription } from "@/components/reui/alert"
import { Badge } from "@/components/reui/badge"
import { Button } from "@/components/ui/button"
import { Checkbox } from "@/components/ui/checkbox"
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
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
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { Textarea } from "@/components/ui/textarea"
import {
  api,
  queryKeys,
  type CatalogModel,
  type Deployment,
  type DeploymentInput,
  type Engine,
  type FabricNode,
  type Lora,
  type Placement,
} from "@/lib/api"
import { t } from "@/lib/strings"

import {
  argsToText,
  isPooling,
  kvOffloadGiB,
  kvOffloadSupported,
  perfPreset,
  perfPresetSupported,
  speculative,
  speculativeSupported,
  type PerfPreset,
  type SpecMode,
  labelsToText,
  modelSource,
  modelSourceSupported,
  parseArgs,
  parseLabels,
  toolParser,
  TOOL_PARSERS,
  withKvOffload,
  withPerfPreset,
  withSpeculative,
  withToolParser,
  withModelSource,
  type ModelSource,
} from "./deployment-args"
import { ALL_SIZING_FLAGS, catalogFor, sizeModel, type Sizing } from "./model-sizing"

const DEFAULT_IMAGE: Record<Engine, string> = {
  vllm: "vllm/vllm-openai:latest",
  sglang: "lmsysorg/sglang:latest",
  trtllm: "nvcr.io/nvidia/tensorrt-llm/release:1.3.0",
  custom: "",
}
const ENGINES = Object.keys(DEFAULT_IMAGE) as Engine[]
const ARGS_PLACEHOLDER: Record<Engine, string> = {
  vllm: "--max-model-len 8192\n--gpu-memory-utilization 0.9",
  sglang: "--context-length 8192\n--mem-fraction-static 0.85",
  trtllm: "--max_seq_len 8192\n--max_batch_size 64",
  custom: "my-server --model {model}\n--name {name}\n--port {port}\n--api-key {key}",
}
const NAME_RE = /^[a-z0-9]([a-z0-9-]{0,62}[a-z0-9])?$/
const ENV_RE = /^([A-Za-z_][A-Za-z0-9_]*)=(.*)$/

/** Last path segment of a model id, lowercased: "Qwen/Qwen2.5-7B-Instruct" → "qwen2.5-7b-instruct". */
function servedFromModel(model: string) {
  const seg = model.trim().replace(/\/+$/, "").split("/").pop() ?? ""
  return seg.toLowerCase()
}

function parseEnv(text: string): { env: Record<string, string>; invalid: string | null } {
  const env: Record<string, string> = {}
  for (const raw of text.split("\n")) {
    const line = raw.trim()
    if (!line) continue
    const m = ENV_RE.exec(line)
    if (!m) return { env, invalid: line }
    env[m[1]] = m[2]
  }
  return { env, invalid: null }
}

const flagsOf = (args: string[] = []) => args.filter((a) => a.startsWith("-"))

/**
 * Replace the flags a catalog pick owns (the sizing flags and the extra args of the
 * previous and the new catalog model) and keep every other arg the user wrote.
 * `sizing` is appended only when the model fits; otherwise the owned flags are just removed.
 */
function withSizingArgs(text: string, owned: string[], sizing: string[]) {
  const drop = new Set(owned)
  const kept: string[] = []
  let skipping = false
  for (const a of parseArgs(text)) {
    if (a.startsWith("-")) skipping = drop.has(a.split("=")[0])
    if (!skipping) kept.push(a)
  }
  return argsToText([...kept, ...sizing])
}

/** memory_total_mib of the GPUs a `gpus` value ("all" or "0,2") selects on `node`. */
function selectedGpuMiB(node: FabricNode | undefined, { gpus, gpu_count, gpu_type }: Pick<Form, "gpus" | "gpu_count" | "gpu_type">) {
  if (node?.info?.cluster) {
    // Any kind: it must also fit on the smallest.
    const sizes = node.info.cluster.gpus.filter((p) => !gpu_type || p.type === gpu_type).map((p) => p.memory_mib ?? 0)
    const smallest = sizes.length > 0 ? Math.min(...sizes) : 0
    return smallest > 0 ? Array.from({ length: gpu_count }, () => smallest) : []
  }
  const all = node?.info?.gpus ?? []
  if (gpus === "all") return all.map((g) => g.memory_total_mib)
  const picked = new Set(gpus.split(",").filter(Boolean))
  return all.flatMap((g) => [
    ...(picked.has(String(g.index)) ? [g.memory_total_mib] : []),
    ...(g.mig ?? []).filter((m) => picked.has(m.id)).map((m) => m.memory_mib),
  ])
}

const sum = (xs: number[]) => xs.reduce((a, b) => a + b, 0)

/** For automatic placement, size against the online node with the most memory in `count` GPUs. */
function bestGpuMiB(nodes: FabricNode[], count: number) {
  let best: number[] = []
  for (const n of nodes) {
    if (!n.online || n.info?.cluster) continue
    const mib = (n.info?.gpus ?? [])
      .map((g) => g.memory_total_mib)
      .sort((a, b) => b - a)
      .slice(0, count)
    if (mib.length === count && sum(mib) > sum(best)) best = mib
  }
  return best
}

/** Order GPU ids ("1", "0:2") by GPU, then MIG slice. */
function compareGpuIds(a: string, b: string) {
  const [ga, sa = -1] = a.split(":").map(Number)
  const [gb, sb = -1] = b.split(":").map(Number)
  return ga - gb || sa - sb
}

const ROCM_IMAGE: Partial<Record<Engine, string>> = { vllm: "vllm/vllm-openai-rocm:latest" }

/** The engine's default image for the node's GPUs. */
const defaultImage = (engine: Engine, node: FabricNode | undefined) =>
  (node?.info?.gpu_vendor === "amd" && ROCM_IMAGE[engine]) || DEFAULT_IMAGE[engine]

/** 32768 → "32K". */
function formatContext(tokens: number) {
  return `${Math.round(tokens / 1024)}K`
}

function SizingBadge({ sizing }: { sizing: Sizing }) {
  if (sizing.fits)
    return (
      <Badge variant="success-light" data-fit="fits">
        {t.deployments.form.fits}
      </Badge>
    )
  return (
    <Badge variant={sizing.needGpus ? "warning-light" : "destructive-light"} data-fit={sizing.needGpus ? "needs-gpus" : "no-fit"}>
      {sizing.needGpus ? t.deployments.form.needGpus(sizing.needGpus) : t.deployments.form.noFit}
    </Badge>
  )
}

/** One adapter per line, name=path. */
function parseLoras(text: string): { loras: Lora[]; invalid: string | null } {
  const loras: Lora[] = []
  for (const line of text.split("\n").map((l) => l.trim()).filter(Boolean)) {
    const [, name, path] = line.match(/^([^\s=]+)\s*=\s*(\S+)$/) ?? []
    if (!name || !path) return { loras, invalid: line }
    loras.push({ name, path })
  }
  return { loras, invalid: null }
}

type Form = {
  node_id: string
  name: string
  engine: Engine
  health_path: string
  image: string
  model: string
  served_model_name: string
  port: number
  gpus: string
  /** Used instead of gpus on a cluster. */
  gpu_count: number
  gpu_type: string
  argsText: string
  envText: string
  lorasText: string
  /** Unset until the switch is used: autoscaling may change the state meanwhile. */
  desired_state?: "running" | "stopped"
  /** Automatic placement (node_id NODE_AUTO), and what failover will do. */
  placeGpus: number
  strategy: "binpack" | "spread"
  labelsText: string
  failover: boolean
}

/** node_id that lets the gateway pick the node. */
const NODE_AUTO = "auto"

/** NodePorts come from a range of their own. */
const defaultPort = (node: FabricNode | undefined) => (node?.info?.cluster?.node_port ? 30000 : 8000)

/**
 * Optional fields set away from their defaults (summarised while collapsed).
 * The custom engine shows its image, command and readiness path outside the section.
 */
function countAdvanced(f: Form, node: FabricNode | undefined) {
  const port = f.port !== defaultPort(node)
  if (f.engine === "custom") return [port, f.envText.trim() !== ""].filter(Boolean).length
  return [f.image !== defaultImage(f.engine, node), port, f.argsText.trim() !== "", f.envText.trim() !== "", f.lorasText.trim() !== ""].filter(Boolean).length
}

function toForm(d: Deployment | null, nodeId: string): Form {
  if (!d)
    return {
      node_id: nodeId,
      name: "",
      engine: "vllm",
      health_path: "",
      image: DEFAULT_IMAGE.vllm,
      model: "",
      served_model_name: "",
      port: 8000,
      gpus: "all",
      gpu_count: 1,
      gpu_type: "",
      argsText: "",
      envText: "",
      lorasText: "",
      placeGpus: 1,
      strategy: "binpack",
      labelsText: "",
      failover: true,
    }
  return {
    placeGpus: d.placement?.gpus ?? 1,
    strategy: d.placement?.strategy ?? "binpack",
    labelsText: labelsToText(d.placement?.labels),
    failover: Boolean(d.placement?.failover),
    node_id: d.node_id,
    name: d.name,
    engine: d.engine,
    health_path: d.health_path ?? "",
    image: d.image,
    model: d.model,
    served_model_name: d.served_model_name,
    port: d.port,
    gpus: d.gpus || "all",
    gpu_count: d.gpu_count || 1,
    gpu_type: d.gpu_type ?? "",
    argsText: argsToText(d.args ?? []),
    envText: Object.entries(d.env ?? {})
      .map(([k, v]) => `${k}=${v}`)
      .join("\n"),
    lorasText: (d.loras ?? []).map((l) => `${l.name}=${l.path}`).join("\n"),
  }
}

function GpuPicker({
  node,
  value,
  onChange,
}: {
  node: FabricNode | undefined
  value: string
  onChange: (v: string) => void
}) {
  const gpus = node?.info?.gpus ?? []
  if (gpus.length === 0) {
    return (
      <>
        <Input
          id="dep-gpus"
          value={value}
          placeholder={t.deployments.form.gpusPlaceholder}
          className="font-mono"
          onChange={(e) => onChange(e.target.value.replace(/\s/g, ""))}
        />
      </>
    )
  }
  const all = value === "all"
  const picked = new Set(all ? [] : value.split(",").filter(Boolean))
  const toggle = (idx: string, on: boolean) => {
    const next = new Set(picked)
    if (on) next.add(idx)
    else next.delete(idx)
    onChange(next.size === 0 ? "all" : [...next].sort(compareGpuIds).join(","))
  }
  const option = (id: string, label: ReactNode, testId: string) => (
    <Field key={id} orientation="horizontal" className="items-center gap-2">
      <Checkbox id={testId} checked={picked.has(id)} onCheckedChange={(c) => toggle(id, Boolean(c))} />
      <FieldLabel htmlFor={testId} className="font-normal">
        {label}
      </FieldLabel>
    </Field>
  )
  return (
    <div className="flex flex-col gap-2">
      <Field orientation="horizontal" className="items-center gap-2">
        <Checkbox id="dep-gpu-all" checked={all} onCheckedChange={(c) => c && onChange("all")} />
        <FieldLabel htmlFor="dep-gpu-all" className="font-normal">
          {t.deployments.form.gpusAll}
        </FieldLabel>
      </Field>
      {gpus.map((g) => {
        const idx = String(g.index)
        const name = (
          <>
            <span className="text-muted-foreground font-mono text-xs">#{idx}</span> {g.name}
          </>
        )
        if (!g.mig?.length) return option(idx, name, `dep-gpu-${idx}`)
        // With MIG on, containers get slices, not the whole GPU.
        return (
          <div key={idx} role="group" aria-label={`#${idx} ${g.name}`} className="flex flex-col gap-2">
            <span className="text-sm">{name}</span>
            <div className="flex flex-col gap-2 ps-6">
              {g.mig.map((m) =>
                option(
                  m.id,
                  <>
                    <span className="text-muted-foreground font-mono text-xs">#{m.id}</span> MIG {m.profile}
                  </>,
                  `dep-gpu-${m.id.replace(":", "-")}`,
                ),
              )}
            </div>
          </div>
        )
      })}
    </div>
  )
}

function ClusterGpuFields({
  node,
  count,
  type,
  onChange,
}: {
  node: FabricNode
  count: number
  type: string
  onChange: (patch: { gpu_count?: number; gpu_type?: string }) => void
}) {
  const labelled = node.info.cluster!.gpus.map((p) => p.type).filter(Boolean)
  const types = type && !labelled.includes(type) ? [...labelled, type] : labelled
  const options = [{ value: "", label: t.deployments.form.gpuTypeAny }, ...types.map((v) => ({ value: v, label: v }))]
  return (
    <div className={types.length > 0 ? "grid grid-cols-1 gap-5 sm:grid-cols-[8rem_1fr]" : "sm:max-w-32"}>
      <LimitField id="dep-gpu-count" label={t.deployments.form.gpuCount} value={count} min={1} max={16} onChange={(v) => onChange({ gpu_count: v })} />
      {types.length > 0 ? (
        <Field className="gap-2">
          <FieldLabel htmlFor="dep-gpu-type">{t.deployments.form.gpuType}</FieldLabel>
          <Select value={type} onValueChange={(v) => onChange({ gpu_type: v ?? "" })} items={options}>
            <SelectTrigger id="dep-gpu-type" size="sm" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {options.map((o) => (
                <SelectItem key={o.value} value={o.value}>
                  {o.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>
      ) : null}
    </div>
  )
}

export function DeploymentFormSheet({
  open,
  onOpenChange,
  editing,
  nodes,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  editing: Deployment | null
  nodes: FabricNode[]
}) {
  const queryClient = useQueryClient()
  const managed = useMemo(() => nodes.filter((n) => n.info?.manage), [nodes])
  const [form, setForm] = useState<Form>(() => toForm(null, ""))
  const [servedTouched, setServedTouched] = useState(false)
  const [touched, setTouched] = useState(false)
  const [advancedOpen, setAdvancedOpen] = useState(false)
  // Args text the catalog last filled in; GPU changes re-size only while it is unedited.
  const [catalogArgs, setCatalogArgs] = useState<string | null>(null)

  // `nodes` (and so `managed`) and `editing` get new identities on every background
  // refetch, so resetting on them would wipe the form while the user types. Reset only
  // when the sheet opens or a different deployment is edited, reading the latest values
  // through refs.
  const editingRef = useRef(editing)
  const defaultNodeId = managed[0]?.id ?? ""
  const defaultNodeRef = useRef(defaultNodeId)
  const nodesRef = useRef(nodes)
  useEffect(() => {
    editingRef.current = editing
    defaultNodeRef.current = defaultNodeId
    nodesRef.current = nodes
  })
  const editingId = editing?.id
  useEffect(() => {
    if (!open) return
    const current = editingRef.current
    const next = toForm(current, defaultNodeRef.current)
    const on = nodesRef.current.find((n) => n.id === next.node_id)
    if (!current) {
      next.port = defaultPort(on)
      next.image = defaultImage(next.engine, on)
    }
    setForm(next)
    setServedTouched(Boolean(current))
    setTouched(false)
    setAdvancedOpen(countAdvanced(next, on) > 0)
    setCatalogArgs(null)
  }, [open, editingId])

  // When creating and the node list arrives after the sheet opened, pick the default
  // node without touching anything the user has already entered (adjusting state
  // during render; it settles once node_id is set).
  if (open && editingId === undefined && defaultNodeId && !form.node_id) {
    setForm((f) =>
      f.node_id
        ? f
        : {
            ...f,
            node_id: defaultNodeId,
            port: defaultPort(managed[0]),
            image: f.image === defaultImage(f.engine, undefined) ? defaultImage(f.engine, managed[0]) : f.image,
          },
    )
  }

  const auto = form.node_id === NODE_AUTO
  const node = nodes.find((n) => n.id === form.node_id)
  const set = <K extends keyof Form>(key: K, value: Form[K]) =>
    setForm((f) => ({ ...f, [key]: value }))
  const gpusFor = (f: Form) =>
    f.node_id === NODE_AUTO ? bestGpuMiB(managed, f.placeGpus) : selectedGpuMiB(nodes.find((n) => n.id === f.node_id), f)

  const catalogData = useQuery({ queryKey: queryKeys.modelCatalog, queryFn: api.modelCatalog.get, enabled: open }).data
  const models = catalogData?.models ?? []
  const catalog = catalogFor(models, form.engine)
  const hasGpus = auto
    ? managed.some((n) => (n.info?.gpus?.length ?? 0) > 0)
    : (node?.info?.gpus?.length ?? 0) > 0 || Boolean(node?.info?.cluster?.gpus.some((p) => p.memory_mib))
  const showCatalog = !editing && catalog.length > 0 && hasGpus
  const size = (gpus: number[], m: CatalogModel, engine = form.engine) =>
    sizeModel(gpus, m, engine === "custom" ? "vllm" : engine)
  const gpuMiB = gpusFor(form)
  const picked: CatalogModel | undefined = showCatalog
    ? catalog.find((m) => m.id === form.model.trim())
    : undefined
  const pickedSizing = picked ? size(gpuMiB, picked) : null
  const catalogOptions = catalog.map((m) => ({ value: m.id, label: m.id }))

  function pickModel(id: string) {
    const m = catalog.find((x) => x.id === id)
    if (!m) return
    const sizing = size(gpuMiB, m)
    const owned = [...ALL_SIZING_FLAGS, ...flagsOf(picked?.extra_args), ...flagsOf(m.extra_args)]
    const argsText = withSizingArgs(form.argsText, owned, sizing.fits ? sizing.args : [])
    setForm((f) => ({ ...f, model: m.id, served_model_name: m.served_model_name, argsText }))
    setServedTouched(false)
    setCatalogArgs(argsText)
    setAdvancedOpen(true)
  }

  /** Change node or GPUs, re-sizing a catalog model whose args are still as filled in. */
  function changeGpus(patch: Partial<Pick<Form, "node_id" | "gpus" | "gpu_count" | "gpu_type" | "placeGpus">>) {
    const next = { ...form, ...patch }
    const on = nodes.find((n) => n.id === next.node_id)
    const port = form.port === defaultPort(node) ? defaultPort(on) : form.port
    const image = form.image === defaultImage(form.engine, node) ? defaultImage(form.engine, on) : form.image
    let argsText = form.argsText
    if (picked && catalogArgs !== null && form.argsText === catalogArgs) {
      const sizing = size(gpusFor(next), picked)
      const owned = [...ALL_SIZING_FLAGS, ...flagsOf(picked.extra_args)]
      argsText = withSizingArgs(form.argsText, owned, sizing.fits ? sizing.args : [])
    }
    setForm((f) => ({ ...f, ...patch, port, image, argsText }))
    if (argsText !== form.argsText) setCatalogArgs(argsText)
  }

  /** Switch the engine: its arguments mean nothing to another one, so only the image and sizing carry over. */
  function changeEngine(engine: Engine) {
    const keep = picked && catalogFor(models, engine).includes(picked) ? size(gpuMiB, picked, engine) : null
    const argsText = keep?.fits ? argsToText(keep.args) : ""
    const image = form.image.trim() === defaultImage(form.engine, node) || engine === "custom" || form.engine === "custom"
    // The ModelScope switch is a variable of the engine's own.
    const envText = withModelSource(engine, form.envText, modelSource(form.engine, form.envText))
    setForm((f) => ({ ...f, engine, argsText, envText, health_path: "", lorasText: engine === "vllm" ? f.lorasText : "", image: image ? defaultImage(engine, node) : f.image }))
    setCatalogArgs(keep ? argsText : null)
  }

  const save = useMutation({
    mutationFn: (input: DeploymentInput) => {
      if (!editing) return api.deployments.create(input)
      const { node_id: _ignored, ...rest } = input
      return api.deployments.update(editing.id, rest)
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.deployments })
      onOpenChange(false)
      toast.success(editing ? t.deployments.form.updated : t.deployments.form.created)
    },
    // 400 node_not_ready / validation: the server explains what's wrong.
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })

  const envParsed = parseEnv(form.envText)
  const lorasParsed = parseLoras(form.lorasText)
  const labelsParsed = parseLabels(form.labelsText)
  const spec = speculative(form.engine, form.argsText)
  const draftMissing = spec.mode === "eagle3" && !spec.draft.trim()
  // Placement settings: when placing now, or what failover of a placed deployment will do.
  const placing = auto || Boolean(editing?.placement)
  const errors = touched
    ? {
        name: NAME_RE.test(form.name) ? null : t.deployments.form.nameInvalid,
        model: form.model.trim() ? null : t.deployments.form.modelRequired,
        port: form.port >= 1024 && form.port <= 65535 ? null : t.deployments.form.portInvalid,
        env: envParsed.invalid ? t.deployments.form.envInvalid(envParsed.invalid) : null,
        loras: lorasParsed.invalid ? t.deployments.form.envInvalid(lorasParsed.invalid) : null,
        image: form.engine !== "custom" || form.image.trim() ? null : t.deployments.form.imageRequired,
        labels: placing && labelsParsed.invalid ? t.deployments.form.envInvalid(labelsParsed.invalid) : null,
        draft: draftMissing ? t.deployments.form.draftRequired : null,
      }
    : { name: null, model: null, port: null, env: null, loras: null, image: null, labels: null, draft: null }
  const advancedSet = countAdvanced(form, node)
  // A failing field inside the collapsed section must be visible.
  useEffect(() => {
    if (errors.port || errors.env || errors.loras || errors.draft) setAdvancedOpen(true)
  }, [errors.port, errors.env, errors.loras, errors.draft])

  function handleSubmit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    setTouched(true)
    if (
      !form.node_id ||
      !NAME_RE.test(form.name) ||
      !form.model.trim() ||
      form.port < 1024 ||
      form.port > 65535 ||
      envParsed.invalid ||
      lorasParsed.invalid ||
      (placing && labelsParsed.invalid) ||
      draftMissing ||
      (form.engine === "custom" && !form.image.trim())
    )
      return
    const placement: Placement | undefined = placing
      ? {
          auto: true,
          gpus: auto ? form.placeGpus : form.gpus === "all" ? (editing?.placement?.gpus ?? 1) : form.gpus.split(",").length,
          // The weights must fit; the engine sizes the KV cache into what is left.
          memory_mib: auto ? Math.ceil((picked?.weight_gb ?? 0) * 1024 * 1.1) : editing?.placement?.memory_mib,
          labels: labelsParsed.labels,
          strategy: form.strategy,
          failover: form.failover,
        }
      : undefined
    save.mutate({
      ...(placement ? { placement } : {}),
      node_id: form.node_id,
      name: form.name,
      engine: form.engine,
      health_path: form.engine === "custom" ? form.health_path.trim() : "",
      image: form.image.trim() || defaultImage(form.engine, node),
      model: form.model.trim(),
      served_model_name: form.served_model_name.trim() || servedFromModel(form.model),
      port: form.port,
      gpus: form.gpus || "all",
      ...(node?.info?.cluster || editing?.gpu_count ? { gpu_count: form.gpu_count, gpu_type: form.gpu_type } : {}),
      args: parseArgs(form.argsText),
      env: envParsed.env,
      loras: lorasParsed.loras,
      desired_state: form.desired_state,
    })
  }

  const nodeOptions = [
    ...(editing ? [] : [{ value: NODE_AUTO, label: t.deployments.form.nodeAuto, disabled: managed.length === 0 }]),
    ...nodes.map((n) => ({
      value: n.id,
      label: n.info?.manage ? n.name : `${n.name}${t.common.parenthetical(t.deployments.form.nodeDisabled)}`,
      disabled: !n.info?.manage,
    })),
  ]
  const specOptions = (["off", "ngram", "eagle3", "mtp", ...(spec.mode === "other" ? ["other" as const] : [])] as const).map((value) => ({
    value,
    label: t.deployments.form.specModes[value],
  }))
  const toolCalls = toolParser(form.engine, form.argsText)
  const toolParsers = isPooling(form.argsText) ? undefined : TOOL_PARSERS[form.engine]
  const toolOptions = ["", ...(toolParsers ?? []), ...(toolCalls && !toolParsers?.includes(toolCalls) ? [toolCalls] : [])].map((value) => ({
    value,
    label: value || t.deployments.form.toolCallsOff,
  }))
  const preset = perfPreset(form.engine, form.argsText)
  const presetOptions = (["default", "latency", "throughput", ...(preset === "custom" ? ["custom" as const] : [])] as const).map((value) => ({
    value,
    label: t.deployments.form.perfPresets[value],
  }))
  const strategyOptions = (["binpack", "spread"] as const).map((value) => ({ value, label: t.deployments.form.strategies[value] }))
  const sourceOptions = (["huggingface", "modelscope"] as const).map((value) => ({
    value,
    label: value === "huggingface" ? "HuggingFace" : "ModelScope",
  }))
  const source = modelSource(form.engine, form.envText)
  const nodeEngines = auto ? [...new Set(managed.flatMap((n) => n.info?.engines ?? ["vllm"]))] : (node?.info?.engines ?? ["vllm"])
  const engineOptions = ENGINES.map((value) => ({
    value,
    label: t.deployments.engines[value],
    disabled: !nodeEngines.includes(value) && value !== form.engine,
  }))
  const engineHint = !auto && !node?.info?.engines
    ? t.deployments.form.engineOldAgent
    : form.engine === "trtllm"
      ? t.deployments.form.engineNoKey
      : null
  const imagesListId = "dep-images"
  // The node's allowed images, then the catalog's versions of the engine for the node's GPUs.
  const vendor = node?.info?.gpu_vendor ?? ""
  const imageSuggestions = [
    ...new Set([
      ...(node?.info?.allowed_images ?? []),
      ...(catalogData?.engines ?? []).filter((e) => e.engine === form.engine && (e.vendor ?? "") === vendor).map((e) => e.image),
    ]),
  ]
  const imageField = (
    <Field className="gap-2" data-invalid={errors.image ? true : undefined}>
      <FieldLabel htmlFor="dep-image">{t.deployments.form.image}</FieldLabel>
      <Input
        id="dep-image"
        value={form.image}
        list={imagesListId}
        className="font-mono"
        onChange={(e) => set("image", e.target.value)}
        aria-invalid={errors.image ? true : undefined}
      />
      <datalist id={imagesListId}>
        {imageSuggestions.map((img) => (
          <option key={img} value={img} />
        ))}
      </datalist>
      {errors.image ? <FieldError>{errors.image}</FieldError> : null}
      {node?.info?.allowed_images?.length ? (
        <FieldDescription>
          {t.common.withDetail(t.nodes.allowedImages, node.info.allowed_images.join(t.common.listSeparator))}
        </FieldDescription>
      ) : null}
    </Field>
  )
  const placementFields = (
    <>
      <div className={auto ? "grid grid-cols-1 gap-5 sm:grid-cols-[8rem_8rem_1fr]" : "grid grid-cols-1 gap-5 sm:grid-cols-[8rem_1fr]"}>
        {auto ? (
          <LimitField id="dep-gpu-count" label={t.deployments.form.gpuCount} value={form.placeGpus} min={1} max={16} onChange={(v) => changeGpus({ placeGpus: v })} />
        ) : null}
        <Field className="gap-2">
          <FieldLabel htmlFor="dep-strategy">{t.deployments.form.strategy}</FieldLabel>
          <Select value={form.strategy} onValueChange={(v) => set("strategy", v as Form["strategy"])} items={strategyOptions}>
            <SelectTrigger id="dep-strategy" size="sm" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {strategyOptions.map((o) => (
                <SelectItem key={o.value} value={o.value}>
                  {o.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>
        <Field className="gap-2" data-invalid={errors.labels ? true : undefined}>
          <FieldLabel htmlFor="dep-labels">{t.deployments.form.nodeLabels}</FieldLabel>
          <Input
            id="dep-labels"
            value={form.labelsText}
            placeholder={t.nodes.labelsPlaceholder}
            className="font-mono"
            onChange={(e) => set("labelsText", e.target.value)}
            aria-invalid={errors.labels ? true : undefined}
          />
          {errors.labels ? <FieldError>{errors.labels}</FieldError> : null}
        </Field>
      </div>
      <Field orientation="horizontal" className="items-center justify-between gap-4">
        <FieldContent>
          <FieldLabel htmlFor="dep-failover">{t.deployments.form.failover}</FieldLabel>
        </FieldContent>
        <Switch id="dep-failover" checked={form.failover} onCheckedChange={(c) => set("failover", c)} />
      </Field>
    </>
  )
  const argsField = (
    <Field className="gap-2">
      <FieldLabel htmlFor="dep-args">
        {form.engine === "custom" ? t.deployments.form.command : t.deployments.form.args}
      </FieldLabel>
      <Textarea
        id="dep-args"
        rows={4}
        value={form.argsText}
        placeholder={ARGS_PLACEHOLDER[form.engine]}
        className="font-mono"
        onChange={(e) => set("argsText", e.target.value)}
      />
    </Field>
  )

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="w-full gap-0 sm:max-w-xl">
        <form noValidate onSubmit={handleSubmit} className="flex min-h-0 flex-1 flex-col">
          <SheetHeader>
            <SheetTitle>
              {editing ? t.deployments.form.editTitle : t.deployments.form.createTitle}
            </SheetTitle>
            {editing ? <SheetDescription>{t.deployments.form.description}</SheetDescription> : null}
          </SheetHeader>
          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-2">
            <FieldGroup className="gap-5">
              {managed.length === 0 && !editing ? (
                <Alert variant="warning">
                  <AlertDescription>{t.deployments.noManagedNodes}</AlertDescription>
                </Alert>
              ) : null}

              <Field className="gap-2">
                <FieldLabel htmlFor="dep-node">{t.deployments.form.node}</FieldLabel>
                <Select
                  value={form.node_id || null}
                  onValueChange={(v) => changeGpus({ node_id: String(v), gpu_type: "" })}
                  items={nodeOptions}
                  disabled={Boolean(editing)}
                >
                  <SelectTrigger id="dep-node" size="sm" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {nodeOptions.map((o) => (
                      <SelectItem key={o.value} value={o.value} disabled={o.disabled}>
                        {o.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>

              <Field className="gap-2">
                <FieldLabel htmlFor="dep-engine">{t.deployments.form.engine}</FieldLabel>
                <Select value={form.engine} onValueChange={(v) => changeEngine(v as Engine)} items={engineOptions}>
                  <SelectTrigger id="dep-engine" size="sm" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {engineOptions.map((o) => (
                      <SelectItem key={o.value} value={o.value} disabled={o.disabled}>
                        {o.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                {engineHint ? <FieldDescription>{engineHint}</FieldDescription> : null}
              </Field>

              <Field className="gap-2" data-invalid={errors.name ? true : undefined}>
                <FieldLabel htmlFor="dep-name">{t.deployments.form.name}</FieldLabel>
                <Input
                  id="dep-name"
                  value={form.name}
                  placeholder={t.deployments.form.namePlaceholder}
                  className="font-mono"
                  maxLength={64}
                  onChange={(e) => set("name", e.target.value.toLowerCase())}
                  aria-invalid={errors.name ? true : undefined}
                />
                {errors.name ? <FieldError>{errors.name}</FieldError> : null}
              </Field>

              {showCatalog ? (
                <Field className="gap-2">
                  <FieldLabel htmlFor="dep-catalog">{t.deployments.form.catalog}</FieldLabel>
                  <Select
                    value={picked?.id ?? null}
                    onValueChange={(v) => {
                      if (v) pickModel(String(v))
                    }}
                    items={catalogOptions}
                  >
                    <SelectTrigger id="dep-catalog" size="sm" className="w-full">
                      <SelectValue placeholder={t.deployments.form.catalogPlaceholder} />
                    </SelectTrigger>
                    <SelectContent>
                      {catalog.map((m) => (
                        <SelectItem key={m.id} value={m.id}>
                          <span className="flex-1 font-mono text-xs">{m.id}</span>
                          <span className="text-muted-foreground text-xs tabular-nums">
                            {m.dtype} · {m.weight_gb} GB
                          </span>
                          <SizingBadge sizing={size(gpuMiB, m)} />
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  {pickedSizing ? (
                    <div className="flex items-center gap-2" data-testid="dep-catalog-fit">
                      <SizingBadge sizing={pickedSizing} />
                      {pickedSizing.fits ? (
                        <span className="text-muted-foreground font-mono text-xs">
                          {t.deployments.form.fitDetail(pickedSizing.tp, formatContext(pickedSizing.maxModelLen))}
                        </span>
                      ) : null}
                    </div>
                  ) : null}
                </Field>
              ) : null}

              <div className={modelSourceSupported(form.engine) ? "grid grid-cols-1 gap-5 sm:grid-cols-[9rem_1fr]" : "contents"}>
                {modelSourceSupported(form.engine) ? (
                  <Field className="gap-2">
                    <FieldLabel htmlFor="dep-source">{t.deployments.form.modelSource}</FieldLabel>
                    <Select
                      value={source}
                      onValueChange={(v) => set("envText", withModelSource(form.engine, form.envText, v as ModelSource))}
                      items={sourceOptions}
                    >
                      <SelectTrigger id="dep-source" size="sm" className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {sourceOptions.map((o) => (
                          <SelectItem key={o.value} value={o.value}>
                            {o.label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </Field>
                ) : null}
                <Field className="gap-2" data-invalid={errors.model ? true : undefined}>
                  <FieldLabel htmlFor="dep-model">{t.deployments.form.model}</FieldLabel>
                  <Input
                    id="dep-model"
                    value={form.model}
                    placeholder={t.deployments.form.modelPlaceholder}
                    className="font-mono"
                    onChange={(e) => {
                      const model = e.target.value
                      setForm((f) => ({
                        ...f,
                        model,
                        served_model_name: servedTouched ? f.served_model_name : servedFromModel(model),
                      }))
                    }}
                    aria-invalid={errors.model ? true : undefined}
                  />
                  {errors.model ? <FieldError>{errors.model}</FieldError> : null}
                  {toolParsers && form.model.trim() && !toolCalls ? (
                    <div className="text-muted-foreground flex items-center gap-2 text-xs" data-testid="dep-tools-off">
                      {t.deployments.form.toolCallsOffHint}
                      {advancedOpen ? null : (
                        <button
                          type="button"
                          className="text-foreground underline underline-offset-2"
                          onClick={() => setAdvancedOpen(true)}
                        >
                          {t.deployments.form.toolCallsSet}
                        </button>
                      )}
                    </div>
                  ) : null}
                </Field>
              </div>

              {auto ? (
                placementFields
              ) : node?.info?.cluster ? (
                <ClusterGpuFields node={node} count={form.gpu_count} type={form.gpu_type} onChange={changeGpus} />
              ) : (
                <Field className="gap-2">
                  <FieldLabel htmlFor="dep-gpus">{t.deployments.form.gpus}</FieldLabel>
                  <GpuPicker node={node} value={form.gpus} onChange={(v) => changeGpus({ gpus: v })} />
                </Field>
              )}

              {!auto && editing?.placement ? placementFields : null}

              {form.engine === "custom" ? (
                <>
                  {imageField}
                  {argsField}
                  <Field className="gap-2">
                    <FieldLabel htmlFor="dep-health">{t.deployments.form.healthPath}</FieldLabel>
                    <Input
                      id="dep-health"
                      value={form.health_path}
                      placeholder="/health"
                      className="font-mono"
                      onChange={(e) => set("health_path", e.target.value)}
                    />
                  </Field>
                </>
              ) : null}

              <Field orientation="horizontal" className="items-center justify-between gap-4">
                <FieldContent>
                  <FieldLabel htmlFor="dep-desired">{t.deployments.form.desired}</FieldLabel>
                </FieldContent>
                <Switch
                  id="dep-desired"
                  checked={(form.desired_state ?? editing?.desired_state ?? "running") === "running"}
                  onCheckedChange={(c) => set("desired_state", c ? "running" : "stopped")}
                />
              </Field>

              <AdvancedSection open={advancedOpen} onOpenChange={setAdvancedOpen} setCount={advancedSet}>
                {form.engine === "custom" ? null : imageField}

                <div className="grid grid-cols-1 gap-5 sm:grid-cols-[1fr_8rem]">
                  <Field className="gap-2">
                    <FieldLabel htmlFor="dep-served">{t.deployments.form.served}</FieldLabel>
                    <Input
                      id="dep-served"
                      value={form.served_model_name}
                      className="font-mono"
                      onChange={(e) => {
                        setServedTouched(true)
                        set("served_model_name", e.target.value)
                      }}
                    />
                  </Field>
                  <div className="flex flex-col gap-2">
                    <LimitField
                      id="dep-port"
                      label={t.deployments.form.port}
                      value={form.port}
                      min={1024}
                      max={65535}
                      grouping={false}
                      onChange={(v) => set("port", v)}
                    />
                    {errors.port ? <FieldError>{errors.port}</FieldError> : null}
                  </div>
                </div>

                {form.engine === "custom" ? null : argsField}

                {toolParsers ? (
                  <Field className="gap-2 sm:max-w-56">
                    <FieldLabel htmlFor="dep-tools">{t.deployments.form.toolCalls}</FieldLabel>
                    <Select
                      value={toolCalls}
                      items={toolOptions}
                      onValueChange={(v) => set("argsText", withToolParser(form.engine, form.argsText, String(v ?? "")))}
                    >
                      <SelectTrigger id="dep-tools" size="sm" className="w-full" data-testid="dep-tools">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {toolOptions.map((o) => (
                          <SelectItem key={o.value} value={o.value}>
                            {o.label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </Field>
                ) : null}

                {kvOffloadSupported(form.engine) && !node?.info?.cluster ? (
                  <div className="sm:max-w-56">
                    <LimitField
                      id="dep-kv-offload"
                      label={t.deployments.form.kvOffload}
                      value={kvOffloadGiB(form.engine, form.argsText)}
                      // vLLM keeps it in /dev/shm, which is half the host's memory; more and the engine does not start.
                      max={
                        node?.info?.mem_total_mib
                          ? Math.max(Math.floor(node.info.mem_total_mib / (form.engine === "vllm" ? 2048 : 1024)), kvOffloadGiB(form.engine, editing?.args ? argsToText(editing.args) : ""))
                          : undefined
                      }
                      zeroLabel={t.deployments.form.kvOffloadOff}
                      unit="GiB"
                      onChange={(v) => set("argsText", withKvOffload(form.engine, form.argsText, v))}
                    />
                  </div>
                ) : null}

                {speculativeSupported(form.engine) ? (
                  <div className="grid grid-cols-1 gap-5 sm:grid-cols-2">
                    <Field className="gap-2">
                      <FieldLabel htmlFor="dep-spec">{t.deployments.form.speculative}</FieldLabel>
                      <Select
                        value={spec.mode}
                        items={specOptions}
                        onValueChange={(v) => set("argsText", withSpeculative(form.engine, form.argsText, v as SpecMode, spec.draft))}
                      >
                        <SelectTrigger id="dep-spec" size="sm" className="w-full">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          {specOptions.map((o) => (
                            <SelectItem key={o.value} value={o.value}>
                              {o.label}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    </Field>
                    {perfPresetSupported(form.engine) ? (
                      <Field className="gap-2">
                        <FieldLabel htmlFor="dep-perf">{t.deployments.form.perfPreset}</FieldLabel>
                        <Select
                          value={preset}
                          items={presetOptions}
                          onValueChange={(v) => set("argsText", withPerfPreset(form.engine, form.argsText, v as PerfPreset))}
                        >
                          <SelectTrigger id="dep-perf" size="sm" className="w-full">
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
                      </Field>
                    ) : null}
                    {spec.mode === "eagle3" ? (
                      <Field className="gap-2 sm:col-span-2" data-invalid={errors.draft ? true : undefined}>
                        <FieldLabel htmlFor="dep-draft">{t.deployments.form.draftModel}</FieldLabel>
                        <Input
                          id="dep-draft"
                          value={spec.draft}
                          placeholder="org/model-eagle3"
                          className="font-mono"
                          aria-invalid={errors.draft ? true : undefined}
                          onChange={(e) => set("argsText", withSpeculative(form.engine, form.argsText, "eagle3", e.target.value))}
                        />
                        {errors.draft ? <FieldError>{errors.draft}</FieldError> : null}
                      </Field>
                    ) : null}
                  </div>
                ) : null}

                {form.engine === "vllm" && (node?.info?.loras || form.lorasText) ? (
                  <Field className="gap-2" data-invalid={errors.loras ? true : undefined}>
                    <FieldLabel htmlFor="dep-loras">{t.deployments.form.loras}</FieldLabel>
                    <Textarea
                      id="dep-loras"
                      rows={2}
                      value={form.lorasText}
                      placeholder={"legal=org/legal-lora\nmedical=/models/medical-lora"}
                      className="font-mono"
                      onChange={(e) => set("lorasText", e.target.value)}
                      aria-invalid={errors.loras ? true : undefined}
                    />
                    {errors.loras ? <FieldError>{errors.loras}</FieldError> : null}
                  </Field>
                ) : null}

                <Field className="gap-2" data-invalid={errors.env ? true : undefined}>
                  <FieldLabel htmlFor="dep-env">{t.deployments.form.env}</FieldLabel>
                  <Textarea
                    id="dep-env"
                    rows={3}
                    value={form.envText}
                    placeholder="HF_ENDPOINT=https://hf-mirror.com"
                    className="font-mono"
                    onChange={(e) => set("envText", e.target.value)}
                    aria-invalid={errors.env ? true : undefined}
                  />
                  {errors.env ? <FieldError>{errors.env}</FieldError> : null}
                </Field>
              </AdvancedSection>
            </FieldGroup>
          </div>
          <SheetFooter className="flex-row justify-end gap-2 border-t">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              {t.common.cancel}
            </Button>
            <Button type="submit" disabled={save.isPending || (!editing && !form.node_id)}>
              {save.isPending ? <Spinner data-icon="inline-start" /> : null}
              {editing ? t.common.save : t.common.create}
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  )
}
