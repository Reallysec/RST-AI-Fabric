// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Typed client for the RST AI Fabric console API. The contract lives in docs/api.md.

import { acceptLanguage } from "@/lib/i18n/locale"

export type Role = "admin" | "viewer" | "auditor" | "member"

export type ProjectRole = "owner" | "member"

export type Member = {
  project_id: string
  user_id: string
  username: string
  role: ProjectRole
  created_at: string
}

export type User = {
  id: string
  username: string
  role: Role
  disabled: boolean
  auth_source: AuthSource
  /** Feishu name, synced on each login. */
  display_name?: string
  mfa_enabled: boolean
  /** Admin without 2FA while require_mfa_for_admins is on: must set it up first. */
  mfa_setup_required?: boolean
  /** Bootstrap admin still on the generated password: must change it before anything else. */
  must_change_password?: boolean
  last_login_at: string | null
  created_at: string
}

export type AuthSource = "local" | "oidc" | "feishu" | "ldap"

/** Accounts owned by an external IdP: no local password or local 2FA. */
export function isExternalAccount(user: Pick<User, "auth_source"> | null | undefined) {
  return !!user && !!user.auth_source && user.auth_source !== "local"
}

export type LoginResult = { user: User } | { mfa_required: true; mfa_token: string }

export type UserCreateInput = { username: string; password: string; role: Role }
export type UserUpdateInput = {
  role?: Role
  disabled?: boolean
  password?: string
  mfa_reset?: boolean
}

export type Project = {
  id: string
  name: string
  description: string
  is_default: boolean
  daily_token_budget: number
  monthly_token_budget: number
  key_count: number
  tokens_today: number
  tokens_month: number
  cost_month: number
  record_content: boolean
  billing_mode: BillingMode
  /** Yuan, read-only; meaningful for prepaid projects. */
  balance: number
  created_at: string
}

export type BillingMode = "none" | "prepaid"

export type ProjectInput = Pick<
  Project,
  | "name"
  | "description"
  | "daily_token_budget"
  | "monthly_token_budget"
  | "record_content"
  | "billing_mode"
>

export type WalletTx = {
  id: number
  project_id: string
  amount: number
  balance_after: number
  note: string
  created_by: string
  created_at: string
}

export const DEFAULT_PROJECT_ID = "prj_default"

export type KeyStatus = "active" | "disabled"
export type KeyPriority = "high" | "normal" | "low"

export type Key = {
  id: string
  name: string
  /** Free-form group label; "" = ungrouped. */
  group: string
  note: string
  prefix: string
  project_id: string
  project_name: string
  status: KeyStatus
  models: string[]
  priority: KeyPriority
  rpm_limit: number
  tpm_limit: number
  max_concurrency: number
  daily_token_limit: number
  monthly_token_limit: number
  token_quota: number
  tokens_used: number
  tokens_today: number
  tokens_month: number
  ip_allowlist: string[]
  max_tokens_cap: number
  /** Creator's user id. */
  created_by: string
  expires_at: string | null
  last_used_at: string | null
  created_at: string
  /** An encrypted copy of the secret is stored, so it can be viewed again. */
  revealable: boolean
}

export type BatchAction = "enable" | "disable" | "delete"
export type BatchResult = { succeeded: string[]; failed: { id: string; code: string; error: string }[] }

export type KeyInput = Pick<
  Key,
  | "name"
  | "group"
  | "note"
  | "project_id"
  | "models"
  | "priority"
  | "rpm_limit"
  | "tpm_limit"
  | "max_concurrency"
  | "daily_token_limit"
  | "monthly_token_limit"
  | "token_quota"
  | "ip_allowlist"
  | "max_tokens_cap"
  | "expires_at"
>

/**
 * How the gateway talks to an upstream. DeepSeek, Qwen (DashScope) and GLM
 * use their official OpenAI-compatible endpoints, so they are "openai".
 */
export type UpstreamProvider = "openai" | "azure" | "anthropic" | "gemini" | "bedrock"

export type Upstream = {
  id: string
  url: string
  upstream_model: string
  api_key: string
  weight: number
  enabled: boolean
  provider: UpstreamProvider
  healthy: boolean
  inflight: number
  /** Live vLLM stats; null when no metrics arrived in the last 10s. */
  engine: { running: number; waiting: number; kv_cache_usage: number } | null
  /** Why autoscaling keeps it out of rotation; "" = in rotation. */
  auto_state: "" | "starting" | "draining" | "stopped"
}

export type AutoscaleConfig = {
  enabled: boolean
  min_replicas: number
  max_replicas: number
  /** Running + queued requests per replica that count as pressure. */
  scale_up_load: number
  scale_up_seconds: number
  scale_down_seconds: number
  /** Waiting times that count as pressure too; 0 = not used. */
  scale_up_queue_ms: number
  scale_up_ttft_ms: number
  schedule: AutoscaleWindow[]
  /** How long before a window its replicas are started. */
  schedule_lead_minutes: number
}

/** A higher minimum in a weekly time window, in the server's time zone. */
export type AutoscaleWindow = {
  /** Weekdays on which it begins, 1 = Monday. */
  days: number[]
  from: string
  /** Not after `from`: on the next day. */
  to: string
  min_replicas: number
}

export type AutoscaleDecision = {
  id: number
  deployment_id: string
  deployment: string
  node: string
  action: "start" | "stop" | "restore"
  reason: string
  /** What was measured, and the limit it was compared with. */
  value: number | null
  limit: number | null
  outcome: "pending" | "done" | "failed" | "cancelled"
  outcome_reason: string
  message: string
  created_at: string
  finished_at: string | null
}

/** A deployment registered for the model; state "" = not managed (off, or shared). */
export type AutoscaleReplica = {
  deployment_id: string
  name: string
  node_name: string
  status: DeploymentStatus
  status_message: string
  state: "" | "active" | "starting" | "draining" | "stopped"
  /** Registered for several models (or twice), so never scaled. */
  shared: boolean
  /** Started or stopped by hand: autoscaling leaves it alone. */
  manual: boolean
  state_since: string | null
  failures: number
  retry_at: string | null
  note: string
}

export type Autoscale = {
  config: AutoscaleConfig
  /** null while off or not evaluated yet. */
  status: {
    serving: number
    starting: number
    draining: number
    load: number
    queued: number
    load_per_replica: number
    /** Why nothing more is started although it is needed. */
    note: string
    /** With note "no_replica": what keeps each deployment from being started. */
    blocked: { deployment_id: string; reason: string }[]
    /** The minimum that applies now; `scheduled`: raised by a time window. */
    min_replicas: number
    scheduled: boolean
    /** null without enough recent requests. */
    queue_ms: number | null
    ttft_ms: number | null
    /** The limit that is reached now ("" = none), and for how long. */
    busy: string
    busy_seconds: number
  } | null
  replicas: AutoscaleReplica[]
  events: Audit[]
  /** Longest of the last five successful starts, 0 = none yet. */
  slowest_start_seconds: number
}

export type UpstreamInput = Pick<
  Upstream,
  "url" | "upstream_model" | "api_key" | "weight" | "enabled" | "provider"
> & { id?: string }

export type Model = {
  id: string
  name: string
  upstreams: Upstream[]
  enabled: boolean
  input_price: number
  output_price: number
  max_concurrency: number
  priority_scheduling: boolean
  aliases: string[]
  /** Ordered backup models (busy / upstream down / 5xx). */
  fallback_models: string[]
  /** Context length in tokens; 0 = unknown. */
  context_window: number
  /** Takes requests too long for this model; "" = none. */
  long_context_model: string
  /** Reference (public cloud) price per million tokens, value report only. */
  ref_input_price: number
  ref_output_price: number
  ref_label: string
  /** "" follows the request; "off" / "on" forces enable_thinking on vLLM chat requests. */
  thinking: ModelThinking
  /** Output tokens per request when this model serves it; 0 = no cap. */
  max_tokens_cap: number
  /** Refuse requests with image/video (block_image) or audio (block_audio) parts. */
  block_image: boolean
  block_audio: boolean
  /** CNY per generated image or audio call, on top of the token prices. */
  request_price: number
  /** Response cache: "" = off; ttl in seconds. */
  cache_mode: ModelCacheMode
  cache_ttl: number
  created_at: string
}

export type ModelCacheMode = "" | "exact" | "reworded"

export type ModelThinking = "" | "off" | "on"

export type ModelInput = Pick<
  Model,
  | "name"
  | "enabled"
  | "input_price"
  | "output_price"
  | "max_concurrency"
  | "priority_scheduling"
  | "aliases"
  | "fallback_models"
  | "context_window"
  | "long_context_model"
  | "ref_input_price"
  | "ref_output_price"
  | "ref_label"
  | "thinking"
  | "max_tokens_cap"
  | "block_image"
  | "block_audio"
  | "request_price"
  | "cache_mode"
  | "cache_ttl"
> & { upstreams: UpstreamInput[] }

/** Write-only marker: send back to keep an upstream's stored API key. */
export const MASKED_SECRET = "****"

export type UpstreamTestResult = {
  upstream_id: string
  url: string
  ok: boolean
  latency_ms: number
  error?: string
  /** vLLM max_model_len, a context_window suggestion. */
  max_model_len?: number
}

export type Log = {
  id: number
  created_at: string
  key_id: string
  key_name: string
  project_id: string
  project_name: string
  model: string
  upstream: string
  stream: boolean
  status_code: number
  prompt_tokens: number
  completion_tokens: number
  cost: number
  latency_ms: number
  ttft_ms: number | null
  queue_ms: number
  error: string | null
  client_ip: string
  /** Why the request left the model it asked for, e.g. "fallback:upstream_unavailable from a"; null = not routed. */
  route_note: string | null
  /** Content-safety findings that did not stop the request, e.g. "injection:reveal_prompt"; null = none. */
  safety_note: string | null
  /** Answered from the response cache; cache_tokens is what that saved (not charged). */
  cache: "" | "hit" | "reworded-hit"
  cache_tokens: number
  has_content: boolean
}

export type LogContent = { request: string; response: string; truncated: boolean }

export type LogQuery = {
  page: number
  page_size: number
  key_id?: string
  project_id?: string
  model?: string
  status?: "success" | "error"
  from?: string
  to?: string
}

/** Aggregates over every log matching a LogQuery (paging ignored). Latency
 * and TTFT cover successful requests only; 0 when there are none. */
export type LogSummary = {
  requests: number
  errors: number
  rejected: number
  prompt_tokens: number
  completion_tokens: number
  cost: number
  avg_latency_ms: number
  p50_latency_ms: number
  p95_latency_ms: number
  avg_ttft_ms: number
  cache_hits: number
  cache_tokens: number
}

/** Requests over time, by outcome; bars without requests are left out. */
export type LogHistogram = {
  from: string
  to: string
  step_seconds: number
  items: { t: string; success: number; client_error: number; server_error: number }[]
}

export type StatsRange = "24h" | "7d" | "30d"
/** Overview period: a preset range, or the days from..to (YYYY-MM-DD, inclusive). */
export type OverviewPeriod = { range: StatsRange } | { from: string; to: string }

export type OverviewFigures = {
  totals: {
    requests: number
    errors: number
    rejected: number
    prompt_tokens: number
    completion_tokens: number
    cost: number
    active_keys: number
    avg_latency_ms: number
  }
  series: {
    t: string
    requests: number
    errors: number
    tokens: number
    cost: number
    active_keys: number
    /** Null when no request in the bucket succeeded. */
    avg_latency_ms: number | null
  }[]
}

export type Overview = OverviewFigures & {
  /** The period of the same length before; absent when log retention trimmed it. */
  previous?: OverviewFigures
  top_models: { model: string; requests: number; tokens: number }[]
  top_keys: {
    key_id: string
    key_name: string
    requests: number
    tokens: number
  }[]
  /** Set when log retention trimmed the requested range: figures start on this day (YYYY-MM-DD). */
  data_since?: string
}

/** Totals on the key / model detail pages. */
export type DetailTotals = {
  requests: number
  errors: number
  rejected: number
  prompt_tokens: number
  completion_tokens: number
  cost: number
  avg_latency_ms: number
  avg_ttft_ms: number
}

export type DetailSeriesPoint = {
  bucket: string
  requests: number
  errors: number
  tokens: number
  cost: number
  avg_latency_ms: number | null
  avg_ttft_ms: number | null
}

export type DetailFigures = { totals: DetailTotals; series: DetailSeriesPoint[] }

export type KeyStats = {
  previous?: DetailFigures
  key: Key
  totals: DetailTotals
  series: DetailSeriesPoint[]
  top_models: { model: string; requests: number; tokens: number; cost: number }[]
}

export type ModelStats = {
  previous?: DetailFigures
  model: Model
  totals: DetailTotals
  series: DetailSeriesPoint[]
  /** Traffic per upstream host:port (empty for project members). */
  upstreams: { upstream: string; requests: number; errors: number; avg_latency_ms: number }[]
  top_keys: { key_id: string; key_name: string; requests: number; tokens: number; cost: number }[]
}

export type UsageGroup = "project" | "key" | "model" | "day"

export type UsageQuery = {
  from: string
  to: string
  group: UsageGroup
  project_id?: string
}

export type UsageTotals = {
  requests: number
  errors: number
  prompt_tokens: number
  completion_tokens: number
  cost: number
}

export type UsageRow = UsageTotals & { id: string; name: string }

/** Grouping of the daily usage trend (every group but "day"). */
export type UsageTrendGroup = Exclude<UsageGroup, "day">

export type UsageTrendQuery = Omit<UsageQuery, "group"> & { group: UsageTrendGroup }

/** One day of usage for one project, key or model (YYYY-MM-DD local day). */
export type UsageTrendRow = UsageRow & { day: string }

export type Statement = {
  project: Project
  month: string
  by_model: UsageRow[]
  by_day: UsageRow[]
  by_key: UsageRow[]
  transactions: WalletTx[]
  total_cost: number
  recharged: number
}

export type Audit = {
  id: number
  created_at: string
  username: string
  action: string
  target_type: string
  target_id: string
  /** Absent when the target was deleted or has no name. */
  target_name?: string
  detail: Record<string, unknown>
  ip: string
}

export type AuditQuery = {
  page: number
  page_size: number
  username?: string
  action?: string
  from?: string
  to?: string
}

export type SystemInfo = {
  version: string
  timezone: string
  log_retention_days: number
  queue_timeout_seconds: number
  /** Signed agent bundled for node auto-update; absent when none is bundled. */
  agent_version?: string
  /** Active/standby pair; admins only, absent without one. */
  ha?: HaInfo
}

export type HaGateway = {
  name: string
  version: string
  role: "active" | "standby" | "offline"
  since: string
  /** Last contact. */
  seen_at: string
  /** State of the license on its host; absent while offline. */
  license?: LicenseState
}

export type HaInfo = {
  /** The active gateway. */
  name: string
  active_since: string
  gateways: HaGateway[]
  /** Standby a switch-over would go to; otherwise switch_blocked says why not. */
  switch_to?: string
  switch_blocked?: "no_standby" | "standby_unlicensed" | "standby_older" | "switchover_running"
  /** A standby takes over by itself when the active gateway fails (needs a license). */
  failover: boolean
  /** Major version of PostgreSQL. */
  database: number
  kubernetes?: boolean
}

export type UpdateErrorCode =
  | "no_keys"
  | "signature_invalid"
  | "manifest_invalid"
  | "fetch_failed"
  | "dev_build"
  | "bad_url"

/** Release notes of one version in the request language, plain text. */
export type ReleaseNotes = {
  version: string
  /** What to read before upgrading. */
  attention?: string
  /** Empty when the notes are not available. */
  notes: string
}

/** GET /api/system/update (admins). */
export type UpdateStatus = {
  /** False when RST_FABRIC_UPDATE_URL is empty: no online checks at all. */
  enabled: boolean
  current: string
  latest?: string
  update_available: boolean
  /** Release notes in the request language. */
  notes: string
  /** Every version after the current one, newest first. */
  versions?: ReleaseNotes[]
  published_at?: string
  /** Offline package for this server's architecture. */
  download_url?: string
  min_upgrade_from?: string
  direct_upgrade: boolean
  checked_at?: string
  error?: string
  error_code?: UpdateErrorCode
}

export type UpgradeStepKey = "verify" | "download" | "load" | "backup" | "switch" | "health" | "rollback"
export type UpgradeStepState = "pending" | "running" | "done" | "failed" | "skipped"
export type UpgradeJobState = "running" | "succeeded" | "failed" | "rolled_back" | "rollback_failed" | "interrupted"

export type UpgradeJob = {
  id: string
  source: "online" | "offline"
  from: string
  to: string
  requested_by: string
  state: UpgradeJobState
  steps: { key: UpgradeStepKey; state: UpgradeStepState; detail?: string; started_at?: string; finished_at?: string }[]
  error?: string
  /** Database backup file name under <install>/backups. */
  backup?: string
  downloaded?: number
  started_at: string
  finished_at?: string
}

/** GET /api/system/upgrade (admins): host updater + current/last one-click upgrade. */
export type UpgradeStatus = {
  configured: boolean
  /** Active/standby pair: upgraded by hand, host by host. */
  ha?: boolean
  current: string
  pending: boolean
  updater: { available: boolean; version: string; heartbeat_at: string } | null
  online: { version: string; direct: boolean } | null
  upload: { version: string; arch: string; size: number; uploaded_at: string; uploaded_by: string; versions?: ReleaseNotes[] } | null
  job: UpgradeJob | null
}

/** GET /api/system/upgrade/history (admins). */
export type UpgradeHistory = {
  /** The last three upgrades, newest first. */
  items: {
    id: string
    from: string
    to: string
    state: UpgradeJobState
    /** manual: docker compose or Helm. */
    source: "online" | "offline" | "manual"
    requested_by: string
    started_at: string
    finished_at: string | null
    error: string
    /** Version running after the upgrade had ended. */
    running: string
    versions: ReleaseNotes[]
  }[]
  /** This version and the two before it, while there are no upgrades. */
  recent: ReleaseNotes[]
  /** Set until an administrator confirms it. */
  notice: { from: string; to: string; versions: ReleaseNotes[] } | null
}

/** Multipart upload with progress (fetch cannot report upload progress). */
function uploadUpgradePackage(pkg: File, sig: File, onProgress: (fraction: number) => void): Promise<UpgradeStatus> {
  return new Promise((resolve, reject) => {
    const form = new FormData()
    form.append("signature", sig)
    form.append("package", pkg)
    const xhr = new XMLHttpRequest()
    xhr.open("POST", "/api/system/upgrade/package")
    xhr.withCredentials = true
    xhr.setRequestHeader("Accept-Language", acceptLanguage)
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress(e.loaded / e.total)
    }
    xhr.onerror = () => reject(new ApiError(0, "network", "Upload failed"))
    xhr.onload = () => {
      let data: unknown = null
      try {
        data = JSON.parse(xhr.responseText)
      } catch {
        data = null
      }
      if (xhr.status >= 200 && xhr.status < 300 && data) {
        resolve(data as UpgradeStatus)
        return
      }
      const err = (data as { error?: { code?: string; message?: string } } | null)?.error
      reject(new ApiError(xhr.status, err?.code ?? `http_${xhr.status}`, err?.message ?? xhr.statusText))
    }
    xhr.send(form)
  })
}

export type Branding = {
  product_name: string
  logo_data_url: string
  primary_color: string
  /** "" or #rrggbb: marks the active navigation item. */
  accent_color: string
  /** "" = light sidebar, "brand" = filled with the primary color. */
  sidebar_style: "" | "brand"
  /** Logo for dark backgrounds; "" falls back to logo_data_url. */
  logo_inverse_data_url: string
  /** Login page logo (e.g. wide, with the company name); "" falls back to logo_data_url. */
  login_logo_data_url: string
  /** Login page logo for the dark theme. */
  login_logo_inverse_data_url: string
}

export const DEFAULT_PRODUCT_NAME = "RST AI Fabric"

export type SmtpSettings = {
  host: string
  port: number
  username: string
  password: string
  from: string
  tls: boolean
}

export type Settings = {
  require_mfa_for_admins: boolean
  smtp: SmtpSettings
  /** Effective request-log retention in days (0 = forever). */
  log_retention_days: number
  /** True while the value comes from RST_FABRIC_LOG_RETENTION_DAYS (never saved in the console). */
  log_retention_from_env: boolean
  cost: CostAccounting
  /** Viewing API keys again: turned on, and the encryption key loaded. */
  key_reveal: { enabled: boolean; available: boolean }
}

/** Local operating cost for the value report. */
export type CostAccounting = {
  /** Hardware depreciation, hosting, maintenance; prorated per day. */
  monthly_fixed_cost: number
}

export type SettingsUpdate = {
  require_mfa_for_admins?: boolean
  smtp?: Partial<SmtpSettings>
  log_retention_days?: number
  cost?: CostAccounting
  /** Turning it off deletes every stored encrypted key copy. */
  key_reveal_enabled?: boolean
}

export type UsageValue = {
  from: string
  to: string
  equivalent_cost: number
  charged_cost: number
  priced_tokens: number
  unpriced_tokens: number
  items: {
    model: string
    model_id: string
    ref_label: string
    ref_input_price: number
    ref_output_price: number
    requests: number
    prompt_tokens: number
    completion_tokens: number
    equivalent_cost: number
    priced: boolean
  }[]
  series: { day: string; equivalent_cost: number; operating_cost: number | null }[]
  /** Null when the caller is scoped to projects or filters by project. */
  operating: {
    total: number
    monthly_fixed_cost: number
    configured: boolean
  } | null
  net_savings: number | null
}

export type UsageValueQuery = { from?: string; to?: string; project_id?: string }

export type ChannelType = "webhook" | "feishu" | "wecom" | "dingtalk" | "email"

export type Channel = {
  id: string
  name: string
  type: ChannelType
  target: string
  secret: string
  enabled: boolean
  created_at: string
}

export type ChannelInput = Pick<Channel, "name" | "type" | "target" | "secret" | "enabled">

export type AlertRules = {
  budget_warn_percent: number
  budget_exhausted: boolean
  upstream_down: boolean
  license_expiring_days: number
  license_invalid: boolean
  node_offline: boolean
  standby_offline: boolean
  gpu_temp_celsius: number
  balance_low_cny: number
  batch_ended: boolean
}

export type AlertEvent = {
  id: number
  created_at: string
  kind: string
  title: string
  message: string
  channels: string[]
  error: string | null
}

export type ContentSafety = {
  enabled: boolean
  action: "block" | "mask"
  words: string[]
  /** Omitted on PUT keeps the stored section, like the ones below. */
  pii?: PIIConfig
  output?: OutputScreening
  injection?: InjectionConfig
  moderation?: ModerationConfig
}

/** The keyword list applied to model replies. */
export type OutputScreening = { enabled: boolean; action: "mask" | "block" }

export type InjectionConfig = { enabled: boolean; action: "log" | "block" }

export type ModerationConfig = {
  enabled: boolean
  url: string
  input: boolean
  output: boolean
  timeout_ms: number
  on_error: "allow" | "block"
  /** Write-only: omitted keeps the stored token, "" removes it. */
  token?: string
  /** Read-only. */
  token_set?: boolean
}

export type PIIType = "phone" | "id_card" | "bank_card" | "email"

export const PII_TYPES: PIIType[] = ["phone", "id_card", "bank_card", "email"]

export type PIIConfig = {
  enabled: boolean
  types: PIIType[]
  action: "mask" | "block"
  mask_style: "placeholder" | "partial"
  mask_output: boolean
}

export type PIITestResult = {
  masked: string
  counts: Partial<Record<PIIType, number>>
}

export const CONTENT_SAFETY_MAX_WORDS = 10000

export type ApiToken = {
  id: string
  name: string
  prefix: string
  role: Role
  created_by: string
  last_used_at: string | null
  expires_at: string | null
  created_at: string
  /** False once expired or when the creator is deleted, disabled or no longer an admin. */
  active: boolean
}

export type ApiTokenInput = { name: string; role: Role; expires_at: string | null }

export type SSOInfo = {
  enabled: boolean
  display_name: string
  feishu?: { enabled: boolean; display_name: string }
  /** True until anyone has logged in; the login page shows the first-boot password hint only then. */
  first_run?: boolean
}

export type FeishuDomain = "feishu" | "lark" | "custom"

export type FeishuConfig = {
  enabled: boolean
  display_name: string
  domain: FeishuDomain
  base_url: string
  app_id: string
  app_secret: string
  redirect_url: string
  tenant_keys: string[]
  admin_emails: string[]
  admin_user_ids: string[]
  default_role: Role
  auto_create: boolean
}

export type LDAPConfig = {
  enabled: boolean
  url: string
  start_tls: boolean
  insecure_skip_verify: boolean
  ca_cert: string
  bind_dn: string
  bind_password: string
  base_dn: string
  user_filter: string
  username_attr: string
  display_name_attr: string
  email_attr: string
  group_base_dn: string
  group_filter: string
  allowed_groups: string[]
  admin_groups: string[]
  default_role: Role
  auto_create: boolean
}

export type LDAPTestResult =
  | { ok: true; user: { dn: string; username: string; name: string; email: string; groups: string[] }; role: Role; password_checked: boolean }
  | { ok: false; error: string }

/** Log forwarding to a syslog collector or SIEM. */
export type SiemConfig = {
  enabled: boolean
  protocol: "udp" | "tcp" | "tls"
  /** host:port */
  address: string
  ca_cert: string
  include_calls: boolean
}

export type SiemSettings = {
  config: SiemConfig
  status: { last_success_at: string | null; last_error: string; last_error_at: string | null }
  /** After an update that turned forwarding off or changed its target. */
  previous_target?: { notified: boolean; error?: string }
}

export type SSOConfig = {
  enabled: boolean
  display_name: string
  issuer: string
  client_id: string
  client_secret: string
  scopes: string[]
  username_claim: string
  groups_claim: string
  admin_groups: string[]
  default_role: Role
  auto_create: boolean
  /** Fixed callback URL; "" = derived from the request host. */
  redirect_url: string
}

export type GPU = {
  index: number
  name: string
  uuid: string
  utilization: number
  memory_used_mib: number
  memory_total_mib: number
  temperature_c: number
  power_w: number
  power_limit_w?: number
  fan_pct?: number
  ecc_errors?: number
  sm_clock_mhz?: number
  sm_clock_max_mhz?: number
  mem_clock_mhz?: number
  pstate?: string
  pcie?: string
  processes?: { pid: number; name: string; memory_mib: number }[]
  /** NVIDIA MIG slices; a GPU with any is deployed to by its slices only. */
  mig?: { id: string; profile: string; uuid: string; memory_mib: number }[]
}

/** A cluster's GPUs of one kind. */
export type ClusterGpuPool = { type: string; memory_mib?: number; nodes: number; count: number; per_node: number }

export type FabricNode = {
  id: string
  name: string
  hostname: string
  agent_ip: string
  /** Where the gateway reaches the models; "*" stands for a deployment's service in a cluster. */
  address: string
  info: {
    os: string
    arch: string
    agent_version: string
    driver_version: string
    cpus: number
    load1: number
    mem_total_mib: number
    mem_available_mib: number
    gpus: GPU[]
    error?: string
    /** Agent started with RST_FABRIC_AGENT_MANAGE=1. */
    manage?: boolean
    /** Docker version; "" = unavailable. */
    docker?: string
    allowed_images?: string[]
    advertise_host?: string
    /** Remote management or another address the agent asks for; an admin has to accept it. */
    pending?: { address: string }
    /** Engines the agent can run; absent on older agents, which run vLLM only. */
    engines?: Engine[]
    /** The agent can start LoRA adapters. */
    loras?: boolean
    /** The agent reports its model cache and runs model file tasks. */
    model_files?: boolean
    /** Set when the node is a Kubernetes cluster. */
    cluster?: {
      version: string
      namespace: string
      /** Reached on advertise_host; otherwise by service name, inside the cluster only. */
      node_port?: boolean
      cache: "pvc" | "host" | "none"
      /** Empty when the agent may not list the cluster's nodes. */
      gpus: ClusterGpuPool[]
    }
    os_name?: string
    kernel?: string
    cpu_model?: string
    cuda_version?: string
    gpu_vendor?: "amd"
    rocm_version?: string
    uptime_seconds?: number
    load5?: number
    load15?: number
    disks?: { path: string; total_bytes: number; free_bytes: number }[]
  }
  last_seen_at: string | null
  online: boolean
  created_at: string
  /** Set by the admin; automatic placement can require them. */
  labels?: Record<string, string>
}

export type NodeRange = "1h" | "24h" | "7d"

export type ModelFileSource = "huggingface" | "modelscope"
export type ModelFileTaskState = "queued" | "downloading" | "deleting" | "done" | "failed" | "canceled"

/** A model found in a node's cache. */
export type CachedModel = {
  source: ModelFileSource
  model: string
  bytes: number
  /** false: a download is unfinished or was interrupted. */
  complete: boolean
  modified_at?: string
}

export type ModelFileTask = {
  id: string
  node_id: string
  action: "download" | "delete"
  source: ModelFileSource
  model: string
  revision: string
  image: string
  hf_endpoint: string
  state: ModelFileTaskState
  /** Size of the model in the cache, as last reported. */
  bytes: number
  message: string
  created_by: string
  created_at: string
  updated_at: string
  finished_at: string | null
}

export type ModelFiles = {
  /** false: management off, a Kubernetes cluster, or an older agent. */
  supported: boolean
  cache: { models: CachedModel[]; scanned_at: string } | null
  tasks: ModelFileTask[]
}

export type ModelDownloadInput = {
  node_ids: string[]
  source: ModelFileSource
  model: string
  revision?: string
  image?: string
  hf_endpoint?: string
  hf_token?: string
}

export type NodeGpuPoint = {
  index: number
  utilization: number
  memory_used_mib: number
  memory_total_mib: number
  temperature_c: number
  power_w: number
}

export type NodeDetail = {
  node: FabricNode
  metrics: { bucket: string; load1: number | null; mem_used_mib: number | null; gpus: NodeGpuPoint[] }[]
  deployments: Deployment[]
  upstreams: {
    model_id: string
    model_name: string
    upstream: Upstream
    host: string
    requests: number
    errors: number
    tokens: number
    avg_latency_ms: number
  }[]
  traffic: { requests: number; errors: number; tokens: number; avg_latency_ms: number }
}

export type DeploymentStatus = "pending" | "starting" | "running" | "stopped" | "error"

export type Engine = "vllm" | "sglang" | "trtllm" | "custom"

/** An adapter served next to the base model under its own name. */
export type Lora = { name: string; path: string }

export type Deployment = {
  id: string
  node_id: string
  node_name: string
  name: string
  image: string
  model: string
  served_model_name: string
  port: number
  gpus: string
  args: string[]
  env: Record<string, string>
  desired_state: "running" | "stopped"
  engine: Engine
  /** Custom engine only; absent = /health. */
  health_path?: string
  loras?: Lora[]
  /** On a cluster, instead of gpus. */
  gpu_count?: number
  gpu_type?: string
  status: DeploymentStatus
  status_message: string
  logs_tail: string
  container_id: string
  status_at: string | null
  created_at: string
  /** Set when the gateway chose the node. */
  placement?: Placement
}

/** How the gateway places a deployment itself (node_id "auto"). */
export type Placement = {
  auto: true
  gpus: number
  /** GPU memory the model needs in all; 0 = any GPU. */
  memory_mib?: number
  labels?: Record<string, string>
  strategy?: "binpack" | "spread"
  /** Move to another node once the node has been offline for 5 minutes. */
  failover?: boolean
  /** Set on replicas: the id of the deployment they copy. */
  group?: string
}

export type BenchmarkMode = "concurrency" | "rate"

export type BenchmarkConfig = {
  /** Missing in benchmarks from before rate mode: concurrency. */
  mode?: BenchmarkMode
  /** Length of the random prompts; not used with a dataset. */
  input_tokens: number
  output_tokens: number
  /** Concurrency mode: highest step. Rate mode: most requests in flight. */
  max_concurrency: number
  /** Rate mode: requests per second of each step. */
  rates?: number[]
  /** An uploaded ShareGPT dataset as the prompts. */
  dataset_id?: string
  /** Set by the server. */
  dataset_name?: string
  dataset_prompts?: number
  /** Per step. */
  seconds: number
  max_ttft_ms: number
  min_speed: number
}

export type BenchmarkLevel = {
  /** Rate mode: most requests in flight at once. */
  concurrency: number
  /** Rate mode: requests per second. */
  rate?: number
  /** Rate mode: arrivals not sent, too many in flight. */
  skipped?: number
  requests: number
  errors: number
  error?: string
  input_tokens: number
  output_tokens: number
  output_tps: number
  rps: number
  ttft_p50_ms: number
  ttft_p95_ms: number
  speed_p50: number
  speed_p5: number
  passed: boolean
}

export type Benchmark = {
  id: string
  config: BenchmarkConfig
  upstreams: number
  status: "running" | "done" | "stopped" | "failed" | "interrupted"
  error: string
  levels: BenchmarkLevel[]
  /** Highest concurrency that met the target, 0 if none did. */
  best: number
  /** Rate mode: highest requests per second that met the target, 0 if none did. */
  best_rate: number
  started_by: string
  created_at: string
  finished_at: string | null
}

/** A model offered for new deployments; see internal/modelcatalog for the fields. */
export type CatalogModel = {
  id: string
  served_model_name: string
  kind: "chat" | "embed" | "rerank"
  dtype: string
  params_b?: number
  weight_gb: number
  native_context: number
  kv_layers: number
  kv_heads: number
  head_dim: number
  tp: number[]
  extra_args?: string[]
}

export type ModelCatalog = {
  /** yyyymmdd */
  revision: number
  /** Models added or replaced by administrators. */
  custom: number
  online: boolean
  models: CatalogModel[]
  /** Engine versions offered for a deployment's image, newest first; vendor "" is NVIDIA. */
  engines: { engine: string; vendor?: string; image: string }[]
}

/** A deployment's configuration with secrets shown as ******. */
export type DeploymentConfig = Pick<
  Deployment,
  "engine" | "image" | "model" | "served_model_name" | "port" | "gpus" | "args" | "env"
> & Pick<Deployment, "loras" | "gpu_count" | "gpu_type"> & { health_path: string }

export type DeploymentRevision = {
  number: number
  spec: DeploymentConfig
  changed_by: string
  /** 0 = not a restore. */
  restored_from: number
  created_at: string
}

export type DeploymentImportItem = {
  name: string
  node: string
  action: "create" | "update" | "unchanged"
  before: DeploymentConfig | null
  after: DeploymentConfig
  /** Set when the import starts or stops the deployment. */
  state_change: "" | Deployment["desired_state"]
  missing_env: string[]
  error: string
}

export type DeploymentImport = { items: DeploymentImportItem[]; valid: boolean; applied: number }

export type DeploymentInput = Pick<
  Deployment,
  | "node_id"
  | "name"
  | "image"
  | "model"
  | "served_model_name"
  | "port"
  | "gpus"
  | "args"
  | "env"
  | "engine"
  | "health_path"
  | "loras"
  | "gpu_count"
  | "gpu_type"
> & {
  placement?: Placement | null
  /** Only to start or stop: autoscaling treats it as a manual action. */
  desired_state?: Deployment["desired_state"]
}

/** Members get the servers of their projects only, without url and auth fields. */
export type McpServer = {
  id: string
  /** Slug in the gateway address: /mcp/{name}. */
  name: string
  description: string
  url: string
  auth_type: "none" | "bearer" | "header"
  auth_header: string
  has_credential: boolean
  enabled: boolean
  /** null = every tool. */
  allowed_tools: string[] | null
  /** Empty = no project may use it. */
  project_ids: string[]
  created_at: string
}

export type McpServerInput = Pick<
  McpServer,
  "name" | "description" | "url" | "auth_type" | "auth_header" | "enabled" | "allowed_tools" | "project_ids"
> & {
  /** Write-only; leave out to keep the stored one. */
  credential?: string
}

export type McpTestResult = {
  ok: boolean
  error?: string
  latency_ms: number
  protocol_version: string
  tools: { name: string; description: string }[]
}

export type McpCallStatus = "ok" | "tool_error" | "error" | "denied" | "canceled"

export type McpCall = {
  id: number
  created_at: string
  request_id: string
  key_id: string
  key_name: string
  project_id: string
  project_name: string
  server_id: string
  server_name: string
  tool: string
  status: McpCallStatus
  error: string
  duration_ms: number
  request_bytes: number
  response_bytes: number
  client_ip: string
  has_arguments: boolean
}

export type McpCallQuery = {
  page: number
  page_size: number
  server_id?: string
  status?: McpCallStatus
}

export type BatchStatus =
  | "validating"
  | "in_progress"
  | "finalizing"
  | "completed"
  | "failed"
  | "expired"
  | "cancelling"
  | "cancelled"

export type Batch = {
  id: string
  project_id: string
  project_name: string
  key_id: string
  key_name: string
  endpoint: string
  status: BatchStatus
  input_file_id: string
  /** "" once the input file is deleted. */
  input_filename: string
  /** The first validation errors of a failed batch. */
  errors: { code: string; message: string; param: string | null; line: number | null }[]
  total: number
  completed: number
  failed: number
  prompt_tokens: number
  completion_tokens: number
  cost: number
  /** The batch whose failed requests this one runs again. */
  retry_of: string | null
  /** Why a running batch stands still; "" when it does not. */
  waiting: string
  /** null when waiting or not known yet. */
  eta_seconds: number | null
  created_at: string
  expires_at: string
  completed_at: string | null
  failed_at: string | null
  expired_at: string | null
  cancelled_at: string | null
  can_cancel: boolean
}

export type BatchFile = "csv" | "output" | "errors"

export type BatchDetail = Batch & {
  files: Record<BatchFile, boolean>
  results_expire_at: string | null
  can_download: boolean
  can_retry: boolean
  /** The batch that runs the failed requests again, or "". */
  retried_by: string
}

export type BatchInput = {
  file: File
  key_id: string
  /** The rest is for .csv and .txt files. */
  model?: string
  system?: string
  header?: boolean
  prompt_column?: number
}

export type BatchQuery = { page: number; page_size: number; project_id?: string; status?: BatchStatus }

export type BatchSettings = {
  enabled: boolean
  /** "HH:MM" in the gateway's time zone; both "" = always. */
  window_start: string
  window_end: string
  concurrency: number
}

export type ChatMessage = { role: "system" | "user" | "assistant"; content: string }

export type LicenseState =
  | "community"
  | "unlicensed"
  | "active"
  | "grace"
  | "expired"
  | "revoked"
  | "invalid"

export type LicenseStatus = {
  state: LicenseState
  mode: "online" | "offline" | null
  license_id: string | null
  license_type: string | null
  email: string | null
  expires_at: string | null
  days_remaining: number | null
  max_inference_nodes: number | null
  features: string[]
  last_contact_at: string | null
  message: string | null
  fingerprint: string
  /** Install response only: the .lic was stored for this other gateway host. */
  installed_for?: string
}

export class ApiError extends Error {
  status: number
  code: string

  constructor(status: number, code: string, message: string) {
    super(message)
    this.name = "ApiError"
    this.status = status
    this.code = code
  }
}

/** A batch file with wrong lines. */
export class BatchLinesError extends ApiError {
  lines: Batch["errors"]

  constructor(status: number, code: string, message: string, lines: Batch["errors"]) {
    super(status, code, message)
    this.lines = lines
  }
}

export type BenchmarkDataset = { id: string; name: string; prompts: number; created_at: string }

/** The ShareGPT file goes as the JSON body; the server keeps its first questions. */
async function uploadBenchmarkDataset(file: File) {
  const res = await fetch(`/api/benchmark-datasets?name=${encodeURIComponent(file.name)}`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "Accept-Language": acceptLanguage, "Content-Type": "application/json" },
    body: file,
  })
  const data = await res.json().catch(() => null)
  if (res.ok && data) return (data as { dataset: BenchmarkDataset }).dataset
  const err = data?.error
  throw new ApiError(res.status, err?.code ?? `http_${res.status}`, err?.message ?? res.statusText)
}

async function createBatch({ file, ...fields }: BatchInput) {
  const form = new FormData()
  for (const [name, value] of Object.entries(fields)) form.append(name, String(value))
  form.append("file", file) // last: the server needs the fields to read it
  const res = await fetch("/api/batches", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Accept-Language": acceptLanguage },
    body: form,
  })
  const data = await res.json().catch(() => null)
  if (res.ok && data)
    return data as { batch: Batch; lines: number; skipped: number; wide: number; wide_rows: number[] }
  const err = data?.error
  const code = err?.code ?? `http_${res.status}`
  const message = err?.message ?? res.statusText
  if (err?.lines) throw new BatchLinesError(res.status, code, message, err.lines)
  throw new ApiError(res.status, code, message)
}

export function isLicenseRequired(error: unknown) {
  return (
    error instanceof ApiError &&
    error.status === 403 &&
    error.code === "license_required"
  )
}

export function isUnauthorized(error: unknown) {
  return error instanceof ApiError && error.status === 401
}

async function request<T>(
  method: string,
  path: string,
  body?: unknown
): Promise<T> {
  const res = await fetch(`/api${path}`, {
    method,
    credentials: "same-origin",
    headers:
      body !== undefined
        ? { "Accept-Language": acceptLanguage, "Content-Type": "application/json" }
        : { "Accept-Language": acceptLanguage },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })

  if (res.status === 204) return undefined as T

  const text = await res.text()
  let data: unknown = null
  if (text) {
    try {
      data = JSON.parse(text)
    } catch {
      data = null
    }
  }

  if (!res.ok) {
    const err = (data as { error?: { code?: string; message?: string } })
      ?.error
    throw new ApiError(
      res.status,
      err?.code ?? `http_${res.status}`,
      err?.message ?? res.statusText ?? "Request failed"
    )
  }

  if (data === null) {
    if (method === "GET") {
      throw new ApiError(res.status, "bad_response", "Invalid server response")
    }
    return text as T
  }

  return data as T
}

async function requestText(path: string): Promise<string> {
  const res = await fetch(`/api${path}`, {
    credentials: "same-origin",
    headers: { "Accept-Language": acceptLanguage },
  })
  const text = await res.text()
  if (!res.ok) {
    let code = `http_${res.status}`
    let message = res.statusText
    try {
      const err = JSON.parse(text)?.error
      code = err?.code ?? code
      message = err?.message ?? message
    } catch {
      // body was not JSON
    }
    throw new ApiError(res.status, code, message)
  }
  return text
}

/** Raw POST for streaming endpoints; throws ApiError on non-2xx. */
export async function postStream(path: string, body: unknown, signal?: AbortSignal) {
  const res = await fetch(`/api${path}`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "Accept-Language": acceptLanguage, "Content-Type": "application/json" },
    body: JSON.stringify(body),
    signal,
  })
  if (!res.ok) {
    const text = await res.text()
    let code = `http_${res.status}`
    let message = res.statusText
    try {
      const err = JSON.parse(text)?.error
      code = err?.code ?? code
      message = err?.message ?? message
    } catch {
      // body was not JSON
    }
    throw new ApiError(res.status, code, message)
  }
  return res
}

/** Raw multipart POST (playground uploads); throws ApiError on non-2xx. */
export async function postForm(path: string, form: FormData, signal?: AbortSignal) {
  const res = await fetch(`/api${path}`, {
    method: "POST",
    credentials: "same-origin",
    headers: { "Accept-Language": acceptLanguage },
    body: form,
    signal,
  })
  if (!res.ok) {
    const err = await res
      .json()
      .then((data) => data?.error)
      .catch(() => null)
    throw new ApiError(res.status, err?.code ?? `http_${res.status}`, err?.message ?? res.statusText)
  }
  return res
}

function query(params: Record<string, string | number | undefined>) {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") search.set(key, String(value))
  }
  const s = search.toString()
  return s ? `?${s}` : ""
}

const id = (value: string) => encodeURIComponent(value)

export const api = {
  auth: {
    login: (username: string, password: string) =>
      request<LoginResult>("POST", "/auth/login", { username, password }),
    mfaVerify: (mfa_token: string, code: string) =>
      request<{ user: User }>("POST", "/auth/mfa/verify", { mfa_token, code }),
    mfaSetup: () => request<{ secret: string; otpauth_url: string }>("POST", "/auth/mfa/setup"),
    mfaEnable: (code: string) => request<void>("POST", "/auth/mfa/enable", { code }),
    /** Local accounts confirm with their password; SSO / Feishu / LDAP accounts with a TOTP code. */
    mfaDisable: (confirm: { password: string } | { code: string }) =>
      request<void>("POST", "/auth/mfa/disable", confirm),
    logout: () => request<void>("POST", "/auth/logout"),
    me: () => request<{ user: User }>("GET", "/auth/me"),
    changePassword: (old_password: string, new_password: string) =>
      request<void>("POST", "/auth/password", { old_password, new_password }),
  },
  users: {
    list: () => request<{ items: User[] }>("GET", "/users"),
    create: (input: UserCreateInput) =>
      request<{ user: User }>("POST", "/users", input),
    update: (userId: string, input: UserUpdateInput) =>
      request<{ user: User }>("PATCH", `/users/${id(userId)}`, input),
    remove: (userId: string) => request<void>("DELETE", `/users/${id(userId)}`),
    batch: (action: BatchAction, ids: string[]) => request<BatchResult>("POST", "/users/batch", { action, ids }),
  },
  projects: {
    list: () => request<{ items: Project[] }>("GET", "/projects"),
    create: (input: ProjectInput) =>
      request<{ project: Project }>("POST", "/projects", input),
    update: (projectId: string, input: Partial<ProjectInput>) =>
      request<{ project: Project }>("PATCH", `/projects/${id(projectId)}`, input),
    remove: (projectId: string) =>
      request<void>("DELETE", `/projects/${id(projectId)}`),
    members: (projectId: string) =>
      request<{ items: Member[] }>("GET", `/projects/${id(projectId)}/members`),
    putMember: (projectId: string, username: string, role: ProjectRole) =>
      request<{ items: Member[] }>("PUT", `/projects/${id(projectId)}/members`, {
        username,
        role,
      }),
    removeMember: (projectId: string, userId: string) =>
      request<void>("DELETE", `/projects/${id(projectId)}/members/${id(userId)}`),
    recharge: (projectId: string, amount: number, note: string) =>
      request<{ transaction: WalletTx }>("POST", `/projects/${id(projectId)}/recharge`, {
        amount,
        note,
      }),
    transactions: (projectId: string, page: number, page_size: number) =>
      request<{ items: WalletTx[]; total: number }>(
        "GET",
        `/projects/${id(projectId)}/transactions${query({ page, page_size })}`
      ),
    statement: (projectId: string, month: string) =>
      request<Statement>("GET", `/projects/${id(projectId)}/statement${query({ month })}`),
  },
  keys: {
    list: (projectId?: string) =>
      request<{ items: Key[] }>("GET", `/keys${query({ project_id: projectId })}`),
    create: (input: KeyInput) =>
      request<{ key: Key; secret: string }>("POST", "/keys", input),
    update: (keyId: string, input: (Partial<KeyInput> & { migrate_usage?: boolean }) | { status: KeyStatus }) =>
      request<{ key: Key }>("PATCH", `/keys/${id(keyId)}`, input),
    remove: (keyId: string) => request<void>("DELETE", `/keys/${id(keyId)}`),
    batch: (action: BatchAction, ids: string[]) => request<BatchResult>("POST", "/keys/batch", { action, ids }),
    bulkCreate: (input: KeyInput & { count: number; name_prefix: string }) =>
      request<{ items: { key: Key; secret: string }[]; error?: string }>("POST", "/keys/bulk", input),
    stats: (keyId: string, range: StatsRange) =>
      request<KeyStats>("GET", `/keys/${id(keyId)}/stats${query({ range })}`),
    reveal: (keyId: string, proof: { password?: string; code?: string }) =>
      request<{ secret: string }>("POST", `/keys/${id(keyId)}/reveal`, proof),
    regenerate: (keyId: string) =>
      request<{ key: Key; secret: string }>("POST", `/keys/${id(keyId)}/regenerate`),
  },
  models: {
    list: () => request<{ items: Model[] }>("GET", "/models"),
    create: (input: ModelInput) =>
      request<{ model: Model }>("POST", "/models", input),
    update: (modelId: string, input: Partial<ModelInput>) =>
      request<{ model: Model }>("PATCH", `/models/${id(modelId)}`, input),
    remove: (modelId: string) =>
      request<void>("DELETE", `/models/${id(modelId)}`),
    clearCache: (modelId: string) =>
      request<{ cleared: number }>("DELETE", `/models/${id(modelId)}/cache`),
    stats: (modelId: string, range: StatsRange) =>
      request<ModelStats>("GET", `/models/${id(modelId)}/stats${query({ range })}`),
    test: (modelId: string) =>
      request<{ results: UpstreamTestResult[] }>(
        "POST",
        `/models/${id(modelId)}/test`
      ),
    benchmarks: (modelId: string) => request<{ items: Benchmark[] }>("GET", `/models/${id(modelId)}/benchmarks`),
    startBenchmark: (modelId: string, input: BenchmarkConfig) =>
      request<{ benchmark: Benchmark }>("POST", `/models/${id(modelId)}/benchmarks`, input),
    stopBenchmark: (benchmarkId: string) => request<void>("POST", `/benchmarks/${id(benchmarkId)}/stop`),
  uploadBenchmarkDataset,
    autoscale: (modelId: string) => request<Autoscale>("GET", `/models/${id(modelId)}/autoscale`),
    updateAutoscale: (modelId: string, input: AutoscaleConfig) =>
      request<Autoscale>("PUT", `/models/${id(modelId)}/autoscale`, input),
    autoscaleHistory: (modelId: string, page: number, page_size: number) =>
      request<{ items: AutoscaleDecision[]; total: number }>(
        "GET",
        `/models/${id(modelId)}/autoscale/history${query({ page, page_size })}`
      ),
    resumeAutoscale: (modelId: string) =>
      request<Autoscale>("POST", `/models/${id(modelId)}/autoscale/resume`),
  },
  logs: {
    list: (q: LogQuery) =>
      request<{ items: Log[]; total: number }>("GET", `/logs${query(q)}`),
    content: (logId: number) => request<LogContent>("GET", `/logs/${logId}/content`),
    summary: ({ page: _p, page_size: _s, ...q }: LogQuery) =>
      request<LogSummary>("GET", `/logs/summary${query(q)}`),
    histogram: ({ page: _p, page_size: _s, ...q }: LogQuery) =>
      request<LogHistogram>("GET", `/logs/histogram${query(q)}`),
    // Same filters as list, without paging; the server caps exports at 100k rows.
    exportUrl: ({ page: _p, page_size: _s, ...q }: LogQuery) => `/api/logs/export${query(q)}`,
  },
  sso: {
    info: () => request<SSOInfo>("GET", "/sso/info"),
    get: () => request<{ config: SSOConfig; redirect_uri: string }>("GET", "/sso"),
    update: (input: SSOConfig) =>
      request<{ config: SSOConfig; redirect_uri: string }>("PUT", "/sso", input),
    feishu: () => request<{ config: FeishuConfig; redirect_uri: string }>("GET", "/sso/feishu"),
    updateFeishu: (input: FeishuConfig) =>
      request<{ config: FeishuConfig; redirect_uri: string }>("PUT", "/sso/feishu", input),
    ldap: () => request<{ config: LDAPConfig }>("GET", "/sso/ldap"),
    updateLdap: (input: LDAPConfig) => request<{ config: LDAPConfig }>("PUT", "/sso/ldap", input),
    testLdap: (input: LDAPConfig & { test_username: string; test_password: string }) =>
      request<LDAPTestResult>("POST", "/sso/ldap/test", input),
  },
  siem: {
    get: () => request<SiemSettings>("GET", "/siem"),
    update: (input: SiemConfig) => request<SiemSettings>("PUT", "/siem", input),
    test: (input: SiemConfig) => request<{ ok: boolean; error?: string }>("POST", "/siem/test", input),
  },
  contentSafety: {
    get: () => request<ContentSafety>("GET", "/content-safety"),
    update: (input: ContentSafety) => request<ContentSafety>("PUT", "/content-safety", input),
    testPii: (input: { text: string; types: PIIType[]; mask_style: PIIConfig["mask_style"] }) =>
      request<PIITestResult>("POST", "/content-safety/test", input),
  },
  mcp: {
    list: () => request<{ items: McpServer[] }>("GET", "/mcp/servers"),
    create: (input: McpServerInput) => request<{ server: McpServer }>("POST", "/mcp/servers", input),
    update: (serverId: string, input: Partial<McpServerInput>) =>
      request<{ server: McpServer }>("PATCH", `/mcp/servers/${id(serverId)}`, input),
    remove: (serverId: string) => request<void>("DELETE", `/mcp/servers/${id(serverId)}`),
    test: (serverId: string) =>
      request<McpTestResult>("POST", `/mcp/servers/${id(serverId)}/test`),
    calls: (q: McpCallQuery) =>
      request<{ items: McpCall[]; total: number }>("GET", `/mcp/calls${query(q)}`),
    callArguments: (callId: number) =>
      request<{ arguments: string; truncated: boolean }>("GET", `/mcp/calls/${callId}/arguments`),
  },
  deployments: {
    list: (nodeId?: string) =>
      request<{ items: Deployment[] }>("GET", `/deployments${query({ node_id: nodeId })}`),
    create: (input: DeploymentInput) =>
      request<{ deployment: Deployment }>("POST", "/deployments", input),
    update: (deploymentId: string, input: Partial<Omit<DeploymentInput, "node_id">>) =>
      request<{ deployment: Deployment }>("PATCH", `/deployments/${id(deploymentId)}`, input),
    remove: (deploymentId: string) =>
      request<void>("DELETE", `/deployments/${id(deploymentId)}`),
    register: (deploymentId: string, input: { model_name?: string; host?: string; lora?: string }) =>
      request<unknown>("POST", `/deployments/${id(deploymentId)}/register`, input),
    setReplicas: (deploymentId: string, replicas: number) =>
      request<{ items: Deployment[]; registered: number }>("POST", `/deployments/${id(deploymentId)}/replicas`, { replicas }),
    revisions: (deploymentId: string) =>
      request<{ items: DeploymentRevision[] }>("GET", `/deployments/${id(deploymentId)}/revisions`),
    restore: (deploymentId: string, number: number) =>
      request<{ deployment: Deployment; missing_env: string[] }>(
        "POST",
        `/deployments/${id(deploymentId)}/revisions/${number}/restore`
      ),
    exportUrl: (deploymentId?: string) => `/api/deployments/export${query({ id: deploymentId })}`,
    import: (yaml: string, dryRun: boolean) =>
      request<DeploymentImport>("POST", "/deployments/import", { yaml, dry_run: dryRun }),
  },
  modelCatalog: {
    get: () => request<ModelCatalog>("GET", "/model-catalog"),
    downloadUrl: "/api/model-catalog",
    refresh: () => request<ModelCatalog>("POST", "/model-catalog/refresh"),
    setCustom: (catalog: unknown) => request<ModelCatalog>("PUT", "/model-catalog/custom", catalog),
    clearCustom: () => request<ModelCatalog>("DELETE", "/model-catalog/custom"),
  },
  nodes: {
    list: () => request<{ items: FabricNode[] }>("GET", "/nodes"),
    get: (nodeId: string, range: NodeRange) =>
      request<NodeDetail>("GET", `/nodes/${id(nodeId)}?range=${range}`),
    create: (name: string) =>
      request<{ node: FabricNode; token: string }>("POST", "/nodes", { name }),
    remove: (nodeId: string) => request<void>("DELETE", `/nodes/${id(nodeId)}`),
    approve: (nodeId: string, address: string) =>
      request<{ node: FabricNode }>("POST", `/nodes/${id(nodeId)}/approve`, { address }),
    regenerateToken: (nodeId: string) => request<{ token: string }>("POST", `/nodes/${id(nodeId)}/token`),
    setLabels: (nodeId: string, labels: Record<string, string>) =>
      request<{ node: FabricNode }>("PATCH", `/nodes/${id(nodeId)}`, { labels }),
    modelFiles: (nodeId: string) => request<ModelFiles>("GET", `/nodes/${id(nodeId)}/model-files`),
    deleteModelFile: (nodeId: string, source: ModelFileSource, model: string) =>
      request<{ task: ModelFileTask }>("DELETE", `/nodes/${id(nodeId)}/model-files${query({ source, model })}`),
  },
  modelFiles: {
    download: (input: ModelDownloadInput) =>
      request<{ tasks: ModelFileTask[]; skipped: string[] }>("POST", "/model-files/downloads", input),
    cancel: (taskId: string) => request<{ task: ModelFileTask }>("POST", `/model-files/tasks/${id(taskId)}/cancel`),
  },
  tokens: {
    list: () => request<{ items: ApiToken[] }>("GET", "/tokens"),
    create: (input: ApiTokenInput) =>
      request<{ token: ApiToken; secret: string }>("POST", "/tokens", input),
    remove: (tokenId: string) => request<void>("DELETE", `/tokens/${id(tokenId)}`),
  },
  batches: {
    list: (q: BatchQuery) =>
      request<{ items: Batch[]; total: number }>("GET", `/batches${query(q)}`),
    get: (batchId: string) => request<{ batch: BatchDetail }>("GET", `/batches/${id(batchId)}`),
    create: createBatch,
    retry: (batchId: string, keyId: string) =>
      request<{ batch: Batch }>("POST", `/batches/${id(batchId)}/retry`, { key_id: keyId }),
    downloadUrl: (batchId: string, file: BatchFile) => `/api/batches/${id(batchId)}/download?file=${file}`,
    cancel: (batchId: string) =>
      request<{ batch: Batch }>("POST", `/batches/${id(batchId)}/cancel`),
    settings: () => request<BatchSettings>("GET", "/batches/settings"),
    updateSettings: (input: BatchSettings) =>
      request<BatchSettings>("PUT", "/batches/settings", input),
  },
  stats: {
    overview: (period: OverviewPeriod) =>
      request<Overview>("GET", `/stats/overview${query(period)}`),
  },
  usage: {
    list: (q: UsageQuery) =>
      request<{ items: UsageRow[]; totals: UsageTotals }>(
        "GET",
        `/usage${query(q)}`
      ),
    trend: (q: UsageTrendQuery) =>
      request<{ items: UsageTrendRow[] }>("GET", `/usage/trend${query(q)}`),
    value: (q: UsageValueQuery) => request<UsageValue>("GET", `/usage/value${query(q)}`),
    /** Same-origin URL; the browser downloads it with the session cookie. */
    exportUrl: (q: UsageQuery) => `/api/usage/export${query(q)}`,
  },
  audit: {
    list: (q: AuditQuery) =>
      request<{ items: Audit[]; total: number }>("GET", `/audit${query(q)}`),
    exportUrl: ({ page: _p, page_size: _s, ...q }: AuditQuery) => `/api/audit/export${query(q)}`,
  },
  system: {
    get: () => request<SystemInfo>("GET", "/system"),
    update: () => request<UpdateStatus>("GET", "/system/update"),
    switchOver: () => request<{ from: string; to: string }>("POST", "/system/ha/switchover"),
    checkUpdate: () => request<UpdateStatus>("POST", "/system/update/check"),
    upgrade: () => request<UpgradeStatus>("GET", "/system/upgrade"),
    startUpgrade: (source: "online" | "offline", version: string) =>
      request<UpgradeStatus>("POST", "/system/upgrade", { source, version }),
    upgradeHistory: () => request<UpgradeHistory>("GET", "/system/upgrade/history"),
    ackUpgrade: (version: string) => request<void>("POST", "/system/upgrade/history/ack", { version }),
    uploadUpgradePackage,
    deleteUpgradePackage: () => request<void>("DELETE", "/system/upgrade/package"),
  },
  branding: {
    get: () => request<Branding>("GET", "/branding"),
    update: (input: Branding) => request<Branding>("PUT", "/branding", input),
  },
  settings: {
    get: () => request<Settings>("GET", "/settings"),
    update: (input: SettingsUpdate) => request<Settings>("PUT", "/settings", input),
  },
  alerts: {
    channels: () => request<{ items: Channel[] }>("GET", "/alerts/channels"),
    createChannel: (input: ChannelInput) =>
      request<{ channel: Channel }>("POST", "/alerts/channels", input),
    updateChannel: (channelId: string, input: Partial<ChannelInput>) =>
      request<{ channel: Channel }>("PATCH", `/alerts/channels/${id(channelId)}`, input),
    removeChannel: (channelId: string) =>
      request<void>("DELETE", `/alerts/channels/${id(channelId)}`),
    testChannel: (channelId: string) =>
      request<{ ok: boolean; error?: string }>(
        "POST",
        `/alerts/channels/${id(channelId)}/test`
      ),
    rules: () => request<AlertRules>("GET", "/alerts/rules"),
    updateRules: (input: AlertRules) => request<AlertRules>("PUT", "/alerts/rules", input),
    history: (page: number, page_size: number) =>
      request<{ items: AlertEvent[]; total: number }>(
        "GET",
        `/alerts/history${query({ page, page_size })}`
      ),
  },
  license: {
    get: () => request<LicenseStatus>("GET", "/license"),
    activate: (input: { token: string } | { bundle: string }) =>
      request<LicenseStatus>("POST", "/license", input),
    fingerprintRequest: (customerId: string) =>
      requestText(
        `/license/fingerprint-request${query({ customer_id: customerId })}`
      ),
  },
}

export const queryKeys = {
  me: ["auth", "me"] as const,
  users: ["users"] as const,
  projects: ["projects"] as const,
  projectMembers: (projectId: string) => ["projects", "members", projectId] as const,
  projectTx: (projectId: string, page: number, size: number) =>
    ["projects", "tx", projectId, page, size] as const,
  statement: (projectId: string, month: string) =>
    ["projects", "statement", projectId, month] as const,
  keys: ["keys"] as const,
  models: ["models"] as const,
  // Nested under keys/models so the edit sheets' invalidation refreshes them.
  keyStats: (keyId: string, range: StatsRange) => ["keys", "stats", keyId, range] as const,
  modelStats: (modelId: string, range: StatsRange) =>
    ["models", "stats", modelId, range] as const,
  modelAutoscale: (modelId: string) => ["models", "autoscale", modelId] as const,
  modelAutoscaleHistory: (modelId: string, page: number, pageSize: number) =>
    ["models", "autoscale", modelId, "history", page, pageSize] as const,
  logs: (q: LogQuery) => ["logs", q] as const,
  logSummary: (q: LogQuery) => ["logs", "summary", q] as const,
  logHistogram: (q: LogQuery) => ["logs", "histogram", q] as const,
  overview: (period: OverviewPeriod) => ["stats", "overview", period] as const,
  usage: (q: UsageQuery) => ["usage", q] as const,
  usageTrend: (q: UsageTrendQuery) => ["usage", "trend", q] as const,
  usageValue: (q: UsageValueQuery) => ["usage", "value", q] as const,
  audit: (q: AuditQuery) => ["audit", q] as const,
  system: ["system"] as const,
  update: ["system", "update"] as const,
  upgrade: ["system", "upgrade"] as const,
  upgradeHistory: ["system", "upgrade", "history"] as const,
  branding: ["branding"] as const,
  contentSafety: ["content-safety"] as const,
  ssoInfo: ["sso", "info"] as const,
  sso: ["sso", "config"] as const,
  feishu: ["sso", "feishu"] as const,
  ldap: ["sso", "ldap"] as const,
  siem: ["siem"] as const,
  tokens: ["tokens"] as const,
  batches: (q: BatchQuery) => ["batches", "list", q] as const,
  batch: (batchId: string) => ["batches", "detail", batchId] as const,
  batchSettings: ["batches", "settings"] as const,
  nodes: ["nodes"] as const,
  node: (nodeId: string, range: NodeRange) => ["nodes", "detail", nodeId, range] as const,
  modelFiles: (nodeId: string) => ["nodes", "model-files", nodeId] as const,
  mcpServers: ["mcp", "servers"] as const,
  mcpCalls: (q: McpCallQuery) => ["mcp", "calls", q] as const,
  mcpCallArguments: (callId: number) => ["mcp", "arguments", callId] as const,
  deployments: ["deployments"] as const,
  modelCatalog: ["model-catalog"] as const,
  benchmarks: (modelId: string) => ["models", modelId, "benchmarks"] as const,
  deploymentRevisions: (id: string) => ["deployments", id, "revisions"] as const,
  logContent: (logId: number) => ["logs", "content", logId] as const,
  settings: ["settings"] as const,
  alertChannels: ["alerts", "channels"] as const,
  alertRules: ["alerts", "rules"] as const,
  alertHistory: (page: number, size: number) => ["alerts", "history", page, size] as const,
  license: ["license"] as const,
}
