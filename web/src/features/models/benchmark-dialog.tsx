// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

import { useMutation } from "@tanstack/react-query"
import { useEffect, useState, type FormEvent } from "react"
import { toast } from "sonner"

import { AdvancedSection } from "@/components/advanced-section"
import { LimitField } from "@/components/limit-field"
import { Alert, AlertDescription } from "@/components/reui/alert"
import { SegmentedControl } from "@/components/segmented-control"
import { Button } from "@/components/ui/button"
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { InputGroup, InputGroupAddon, InputGroupInput, InputGroupText } from "@/components/ui/input-group"
import { Spinner } from "@/components/ui/spinner"
import { api, type BenchmarkConfig, type BenchmarkMode, type Model } from "@/lib/api"
import { formatNumber } from "@/lib/format"
import { t } from "@/lib/strings"

import { parseRates } from "./benchmark-rates"

const s = t.models.benchmark

/** Matches the server's maxDatasetBytes. */
const MAX_DATASET_BYTES = 20 * 1024 * 1024

const DEFAULTS: BenchmarkConfig = {
  mode: "concurrency",
  input_tokens: 512,
  output_tokens: 256,
  max_concurrency: 64,
  seconds: 20,
  max_ttft_ms: 2000,
  min_speed: 10,
}
const DEFAULT_RATES = [0.5, 1, 2, 4]

type Source = "synthetic" | "dataset"
type Dataset = { id: string; name: string; prompts: number }

export function BenchmarkDialog({
  open,
  onOpenChange,
  model,
  initial,
  onStarted,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  model: Model
  /** Settings of an earlier benchmark to start from. */
  initial?: BenchmarkConfig
  onStarted: () => void
}) {
  const [form, setForm] = useState<BenchmarkConfig>(DEFAULTS)
  const [ratesText, setRatesText] = useState(DEFAULT_RATES.join(", "))
  const [source, setSource] = useState<Source>("synthetic")
  const [dataset, setDataset] = useState<Dataset | null>(null)
  const [fileError, setFileError] = useState("")
  const [touched, setTouched] = useState(false)
  const [advanced, setAdvanced] = useState(false)

  useEffect(() => {
    if (!open) return
    const c = { ...DEFAULTS, ...initial, mode: initial?.mode ?? "concurrency" }
    setForm(c)
    setRatesText((c.rates?.length ? c.rates : DEFAULT_RATES).join(", "))
    const d = c.dataset_id ? { id: c.dataset_id, name: c.dataset_name ?? "", prompts: c.dataset_prompts ?? 0 } : null
    setDataset(d)
    setSource(d ? "dataset" : "synthetic")
    setFileError("")
    setTouched(false)
    setAdvanced(false)
  }, [open, initial])

  const field = (key: "input_tokens" | "output_tokens" | "max_concurrency" | "seconds" | "max_ttft_ms" | "min_speed") => ({
    id: `bench-${key}`,
    value: form[key],
    onChange: (value: number) => setForm((f) => ({ ...f, [key]: value })),
  })
  const rate = form.mode === "rate"
  const rates = parseRates(ratesText)
  const ratesBad = rate && rates === null
  const datasetMissing = source === "dataset" && dataset === null

  const upload = useMutation({
    mutationFn: api.models.uploadBenchmarkDataset,
    onSuccess: (d) => setDataset(d),
    onError: (error) => setFileError(error.message),
  })
  function pickFile(file: File | undefined) {
    setDataset(null)
    setFileError("")
    if (!file) return
    if (file.size > MAX_DATASET_BYTES) {
      setFileError(s.datasetTooLarge)
      return
    }
    upload.mutate(file)
  }

  const start = useMutation({
    // dataset_name and dataset_prompts are ignored: the server sets them.
    mutationFn: () =>
      api.models.startBenchmark(model.id, {
        ...form,
        rates: rate ? (rates ?? undefined) : undefined,
        dataset_id: source === "dataset" ? dataset?.id : undefined,
      }),
    onSuccess: () => {
      onStarted()
      onOpenChange(false)
    },
    onError: (error) => toast.error(t.common.requestFailed, { description: error.message }),
  })
  function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    setTouched(true)
    if (ratesBad || datasetMissing || upload.isPending) return
    start.mutate()
  }

  const datasetInvalid = Boolean(fileError) || (touched && datasetMissing)
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <form noValidate onSubmit={submit} className="flex flex-col gap-5" data-testid="benchmark-form">
          <DialogHeader>
            <DialogTitle>{s.dialogTitle(model.name)}</DialogTitle>
          </DialogHeader>
          <fieldset className="flex flex-col gap-3">
            <legend className="mb-3 text-sm font-medium">{s.target}</legend>
            <div className="grid gap-4 sm:grid-cols-2">
              <LimitField {...field("max_ttft_ms")} label={s.ttftMax} step={100} min={1} unit="ms" />
              <LimitField {...field("min_speed")} label={s.speedMin} step={1} unit="Token/s" />
            </div>
          </fieldset>
          <fieldset className="flex flex-col gap-4">
            <legend className="mb-3 text-sm font-medium">{s.load}</legend>
            <SegmentedControl<BenchmarkMode>
              value={form.mode ?? "concurrency"}
              onValueChange={(mode) => setForm((f) => ({ ...f, mode }))}
              ariaLabel={s.mode}
              testId="benchmark-mode"
              options={[
                { value: "concurrency", label: s.modes.concurrency },
                { value: "rate", label: s.modes.rate },
              ]}
            />
            <Field className="gap-2">
              <FieldLabel id="bench-source-label">{s.source}</FieldLabel>
              <SegmentedControl<Source>
                value={source}
                onValueChange={setSource}
                ariaLabelledBy="bench-source-label"
                testId="benchmark-source"
                options={[
                  { value: "synthetic", label: s.sources.synthetic },
                  { value: "dataset", label: s.sources.dataset },
                ]}
              />
            </Field>
            {source === "dataset" ? (
              <Field className="gap-2" data-invalid={datasetInvalid || undefined}>
                <FieldLabel htmlFor="bench-dataset" className="sr-only">
                  {s.datasetFile}
                </FieldLabel>
                <Input
                  id="bench-dataset"
                  type="file"
                  accept=".json,application/json"
                  aria-invalid={datasetInvalid || undefined}
                  data-testid="benchmark-dataset"
                  disabled={upload.isPending}
                  onClick={(e) => {
                    e.currentTarget.value = "" // so that a fixed file with the same name can be picked again
                  }}
                  onChange={(e) => pickFile(e.currentTarget.files?.[0])}
                />
                {upload.isPending ? (
                  <Spinner className="size-4" />
                ) : fileError || (touched && datasetMissing) ? (
                  <FieldError>{fileError || s.datasetMissing}</FieldError>
                ) : dataset ? (
                  <FieldDescription data-testid="benchmark-dataset-name">
                    {s.datasetValue(dataset.name, formatNumber(dataset.prompts))}
                  </FieldDescription>
                ) : null}
              </Field>
            ) : null}
            <div className="grid gap-4 sm:grid-cols-2">
              {source === "synthetic" ? (
                <LimitField {...field("input_tokens")} label={s.input} step={256} min={1} max={200_000} unit="Token" />
              ) : null}
              <LimitField {...field("output_tokens")} label={s.output} step={64} min={2} max={8192} unit="Token" />
              {rate ? (
                <Field className="gap-2" data-invalid={(touched && ratesBad) || undefined}>
                  <FieldLabel htmlFor="bench-rates">{s.rates}</FieldLabel>
                  <InputGroup className="h-8">
                    <InputGroupInput
                      id="bench-rates"
                      value={ratesText}
                      inputMode="decimal"
                      aria-invalid={(touched && ratesBad) || undefined}
                      data-testid="benchmark-rates"
                      onChange={(e) => setRatesText(e.target.value)}
                    />
                    <InputGroupAddon align="inline-end">
                      <InputGroupText className="text-xs">req/s</InputGroupText>
                    </InputGroupAddon>
                  </InputGroup>
                  {touched && ratesBad ? <FieldError>{s.ratesInvalid}</FieldError> : null}
                </Field>
              ) : (
                <LimitField {...field("max_concurrency")} label={s.maxConcurrency} step={8} min={1} max={512} />
              )}
              <LimitField {...field("seconds")} label={s.seconds} step={5} min={5} max={300} unit={s.secondsUnit} />
            </div>
            {rate ? (
              <AdvancedSection open={advanced} onOpenChange={setAdvanced} setCount={form.max_concurrency !== DEFAULTS.max_concurrency ? 1 : 0}>
                <div className="grid gap-4 sm:grid-cols-2">
                  <LimitField {...field("max_concurrency")} label={s.maxInFlight} step={8} min={1} max={512} />
                </div>
              </AdvancedSection>
            ) : null}
          </fieldset>
          <Alert variant="warning">
            <AlertDescription>{s.warning}</AlertDescription>
          </Alert>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              {t.common.cancel}
            </Button>
            <Button type="submit" disabled={start.isPending || upload.isPending} data-testid="benchmark-start">
              {start.isPending ? <Spinner data-icon="inline-start" /> : null}
              {s.start}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
