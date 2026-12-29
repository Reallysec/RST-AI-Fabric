# RST AI Fabric 控制台 API（1.0）

前端与后端的契约。所有接口前缀 `/api`，JSON，同源 Cookie 会话（`fabric_session`，HttpOnly，SameSite=Strict）。
写操作必须带 `Content-Type: application/json`。开发时 Vite 把 `/api` 和 `/v1` 代理到 `http://localhost:8080`。

错误统一返回：`{"error": {"code": "string", "message": "string"}}`，HTTP 状态码表达类别。
时间均为 RFC3339 字符串；日期（`YYYY-MM-DD`）按服务器时区（`/api/system` 的 `timezone`）。
价格单位：元 / 百万 token。费用单位：元。

角色：`admin` 可读写一切；`viewer` 只读（所有写接口返回 403 `forbidden`）；`auditor`（审计员）见“审计员与日志转发”。

## 认证与个人

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/auth/login` | `{username, password}` → `{user}`，设置 Cookie。禁用账号返回 401 `account_disabled` |
| POST | `/api/auth/logout` | 清除会话，204 |
| GET | `/api/auth/me` | `{user}`；未登录 401 |
| POST | `/api/auth/password` | `{old_password, new_password}` → 204。新密码至少 8 位；成功后其他会话失效 |

```ts
type User = { id: string; username: string; role: "admin" | "viewer" | "auditor" | "member"; disabled: boolean;
              mfa_enabled: boolean; auth_source: "local" | "oidc" | "feishu" | "ldap"; display_name: string;
              last_login_at: string | null; created_at: string }
```

首次启动若没有任何用户，服务端用 `RST_FABRIC_ADMIN_PASSWORD`（为空则随机并打印到日志）创建 `admin`。

## 用户（admin）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/users` | `{items: User[]}` |
| POST | `/api/users` | `{username, password, role}` → `{user}` |
| PATCH | `/api/users/{id}` | `{role?, disabled?, password?}` → `{user}`。`password` 为管理员重置；禁用或重置后该用户会话失效 |
| DELETE | `/api/users/{id}` | 204 |

不能禁用、降级或删除自己；不能让系统没有可用的 admin（409 `last_admin`）。用户名 3–64 位字母数字 `._-`。

## 项目（读：所有人；写：admin）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/projects` | `{items: Project[]}` |
| POST | `/api/projects` | `ProjectInput` → `{project}` |
| PATCH | `/api/projects/{id}` | 部分 `ProjectInput` → `{project}` |
| DELETE | `/api/projects/{id}` | 204；项目下还有 Key 返回 409 `project_not_empty`；默认项目不可删（409 `default_project`） |

```ts
type Project = {
  id: string; name: string; description: string;
  is_default: boolean;                               // 内置“默认项目”，id = "prj_default"
  daily_token_budget: number; monthly_token_budget: number;   // 0 = 不限
  key_count: number;
  tokens_today: number; tokens_month: number; cost_month: number;  // 实时用量（本地日/月）
  created_at: string;
}
type ProjectInput = Pick<Project, "name"|"description"|"daily_token_budget"|"monthly_token_budget">
```

## API Keys

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/keys?project_id=` | `{items: Key[]}` |
| POST | `/api/keys` | `KeyInput` → `{key, secret: "sk-rst-..."}`，secret 只返回这一次 |
| PATCH | `/api/keys/{id}` | 部分 `KeyInput` 或 `{status}` → `{key}` |
| DELETE | `/api/keys/{id}` | 204 |

```ts
type Key = {
  id: string; name: string; prefix: string;
  project_id: string; project_name: string;
  status: "active" | "disabled";
  models: string[];                                  // 允许的模型名；空数组 = 全部
  priority: "high" | "normal" | "low";               // 模型满载排队时的优先级
  rpm_limit: number; tpm_limit: number; max_concurrency: number;      // 0 = 不限
  daily_token_limit: number; monthly_token_limit: number;             // 0 = 不限
  token_quota: number; tokens_used: number;          // 总量额度，0 = 不限；tokens_used 为累计
  tokens_today: number; tokens_month: number;
  expires_at: string | null; last_used_at: string | null; created_at: string;
}
type KeyInput = Pick<Key, "name"|"project_id"|"models"|"priority"|"rpm_limit"|"tpm_limit"|"max_concurrency"
  |"daily_token_limit"|"monthly_token_limit"|"token_quota"|"expires_at">
```

`project_id` 省略时归入默认项目。

## 模型

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/models` | `{items: Model[]}`（含各上游实时状态） |
| POST | `/api/models` | `ModelInput` → `{model}` |
| PATCH | `/api/models/{id}` | 部分 `ModelInput` → `{model}`；`upstreams` 若提供则整体替换 |
| DELETE | `/api/models/{id}` | 204 |
| DELETE | `/api/models/{id}/cache` | admin；清空该模型的响应缓存 → `{cleared: number}`，审计 `model.cache_clear` |
| POST | `/api/models/{id}/test` | 逐个探测上游 → `{results: {upstream_id, url, ok, latency_ms, error?}[]}`。没有 `/models` 的图片/音频服务，只要图片或音频接口存在就算通过 |

```ts
type Upstream = {
  id: string;
  url: string;               // vLLM OpenAI 兼容地址，如 http://10.0.0.5:8000/v1
  upstream_model: string;    // 该 vLLM 的 served-model-name
  api_key: string;           // 读取时 "" 或 "****"；写入 "****" 表示保持不变（按 id 匹配）
  weight: number;            // >= 1，相同负载时按权重分配
  enabled: boolean;
  healthy: boolean;          // 只读：最近一次连接是否成功（连接失败摘除 30 秒）
  inflight: number;          // 只读：当前在途请求数
}
type Model = {
  id: string; name: string;  // name 是客户端请求里的 model 字段
  upstreams: Upstream[];
  enabled: boolean;
  input_price: number; output_price: number;
  max_concurrency: number;   // 该模型全部上游合计的并发上限，0 = 不限；满了按 Key 优先级排队
  priority_scheduling: boolean;  // 上游 vLLM 以 --scheduling-policy priority 启动时开启，透传 priority
  thinking: "" | "off" | "on";   // "" 跟随请求；off / on 对转给 vLLM（openai 类型上游）的 chat 请求强制写入 chat_template_kwargs.enable_thinking
  max_tokens_cap: number;    // 该模型提供服务时的单次输出上限，0 = 不限；与 Key 的上限取较小值，不带到降级模型
  block_image: boolean;      // 拒绝带图片或视频的请求（400 unsupported_input）
  block_audio: boolean;      // 拒绝带音频的请求（400 unsupported_input）
  request_price: number;     // 图片和音频接口的单价：元/张图片、元/次音频调用，在 Token 费用之外另计；其他接口不用
  cache_mode: "" | "exact" | "reworded";  // 响应缓存，"" 关闭；见“响应缓存”
  cache_ttl: number;         // 缓存有效期（秒），60–604800，默认 3600
  created_at: string;
}
type UpstreamInput = Pick<Upstream, "url"|"upstream_model"|"api_key"|"weight"|"enabled"> & { id?: string }
type ModelInput = Pick<Model, "name"|"enabled"|"input_price"|"output_price"|"max_concurrency"|"priority_scheduling"|"thinking"|"max_tokens_cap"|"block_image"|"block_audio"|"request_price"|"cache_mode"|"cache_ttl">
  & { upstreams: UpstreamInput[] }   // 至少 1 个
```

推理节点数（License `inference_nodes:N`）= 所有启用模型的启用上游中不同 `host:port` 的数量。只在 License 页显示，不限制使用。

## 调用日志

`GET /api/logs?page=1&page_size=50&key_id=&project_id=&model=&status=success|error&from=&to=`
→ `{items: Log[], total: number}`

```ts
type Log = {
  id: number; created_at: string;
  key_id: string; key_name: string; project_id: string; project_name: string;
  model: string; upstream: string;          // upstream: 实际处理的上游 host:port，被拒时为 ""
  stream: boolean; status_code: number;
  prompt_tokens: number; completion_tokens: number; cost: number;
  latency_ms: number; ttft_ms: number | null; queue_ms: number;  // queue_ms: 排队等待时间
  error: string | null;                     // 被拒请求形如 "rate_limit_rpm: ..."、"budget_exceeded: ..."
  client_ip: string;
  cache: "" | "hit" | "reworded-hit";       // 由响应缓存返回；此时 Token、费用为 0，upstream 为 ""
  cache_tokens: number;                     // 这次命中省下的 Token
}
```

被网关拒绝的请求（限流、预算、无权限模型、排队超时）也会记录，`status_code` 为 403/429。无效 Key 不记录。

## 总览

`GET /api/stats/overview?range=24h|7d|30d`

```ts
{
  totals: { requests: number; errors: number; rejected: number;   // rejected: 403/429
            prompt_tokens: number; completion_tokens: number; cost: number;
            active_keys: number; avg_latency_ms: number };
  series: { t: string; requests: number; errors: number; tokens: number }[];
  top_models: { model: string; requests: number; tokens: number }[];
  top_keys: { key_id: string; key_name: string; requests: number; tokens: number }[];
}
```

## 用量报表

`GET /api/usage?from=YYYY-MM-DD&to=YYYY-MM-DD&group=project|key|model|day&project_id=`
（`to` 含当天；默认本月 1 日至今天）

```ts
type UsageRow = { id: string; name: string;   // group=day 时 id = name = "YYYY-MM-DD"
  requests: number; errors: number; prompt_tokens: number; completion_tokens: number; cost: number }
→ { items: UsageRow[]; totals: Omit<UsageRow, "id"|"name"> }
```

`GET /api/usage/export?...同上` → `text/csv`（UTF-8 BOM，Excel 可直接打开），附件名 `usage-<from>-<to>-<group>.csv`。

## 审计日志（admin、auditor）

`GET /api/audit?page=1&page_size=50&username=&action=&from=&to=` → `{items: Audit[], total: number}`

```ts
type Audit = { id: number; created_at: string; username: string;   // 登录失败时为尝试的用户名
  action: string;          // 如 auth.login、auth.login_failed、key.create、model.update、user.delete、license.install
  target_type: string; target_id: string; detail: Record<string, unknown>; ip: string }
```

## 系统

`GET /api/system` → `{ version: string; timezone: string; log_retention_days: number; queue_timeout_seconds: number; agent_version?: string /* 网关内置、用于节点自动升级的 agent 版本 */; ha?: HaInfo /* 仅管理员，仅主备部署 */ }`

```ts
type HaInfo = { name: string; active_since: string;   // 主用网关
  gateways: { name: string; version: string; role: "active"|"standby"|"offline"; since: string; seen_at: string /* 最后联络 */; license?: LicenseStatus["state"] }[];
  switch_to?: string;        // 主备切换会切到的备用网关；没有时 switch_blocked 说明原因
  switch_blocked?: "no_standby"|"standby_unlicensed"|"standby_older"|"switchover_running";
  failover: boolean;         // 主用网关故障时备用会自动接管；没有有效 License 时为 false
  database: number /* PostgreSQL 主版本 */; kubernetes?: boolean }
```

`POST /api/system/ha/switchover`（admin）→ 202 `{ from, to }`：主备切换。返回后主用网关停止接收新请求，进行中的请求和流式输出最多再运行 10 秒，写完用量后把主用角色交给 `to`，自己重启成为备用。之后通过虚拟 IP 轮询 `GET /api/system`，`ha.name` 变为 `to` 即完成。拒绝时返回 409，不做任何改变：`no_standby`（没有备用网关在线）、`standby_unlicensed`（备用网关的 License 会拒绝调用，而本机不会）、`standby_older`（备用网关的版本比数据库旧）、`switchover_running`。没有启用主备时这个接口不存在（404）。切换不需要 License。审计动作 `system.ha_switchover`。

`GET /healthz`（进程存活）与 `GET /readyz`（本机正在提供服务）均无需登录，供负载均衡和 keepalived 使用。主备部署（`RST_FABRIC_HA=1`）时备用网关只有 `/healthz` 返回 200，其余路径都返回 503，`/v1/*` 的错误码为 `gateway_standby`。主备部署不支持一键升级：`GET /api/system/upgrade` 返回 `configured: false, ha: true`，发起升级返回 409 `ha_manual_upgrade`。

在线更新（admin，详见 openapi.yaml 与部署手册第 10 节）：

- `GET /api/system/update` → `{ enabled, current, latest?, update_available, notes, versions?, published_at?, download_url?, min_upgrade_from?, direct_upgrade, checked_at?, error?, error_code? }`，只读缓存，不发起网络请求
- `POST /api/system/update/check` → 同上，立即检查（30 秒限流，429 `rate_limited`；`RST_FABRIC_UPDATE_URL` 为空时 409 `update_check_disabled`），记审计 `system.update_check`
- `GET /api/system/upgrade/history` → `{ items, recent, notice }`：最近三次升级及其间每个版本的更新说明；没有升级记录时 `items` 为空，`recent` 是当前及之前共三个版本的说明；`notice` 是升级后尚未确认的提示
- `POST /api/system/upgrade/history/ack` `{ version }` → 204，确认提示，对所有管理员生效

`versions` 中每个版本为 `{ version, attention?, notes }`，纯文本，`attention` 是“升级前请注意”的内容。

## License

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/license` | `LicenseStatus`。社区版固定返回 `state: "community"`，没有下面两个接口 |
| POST | `/api/license` | `{token}` 或 `{bundle}`（离线 `.lic` 文本）→ `LicenseStatus`；失败 400。主备部署时可上传绑定另一台网关的 `.lic`，响应多一个 `installed_for`（那台的指纹），本机授权不变 |
| GET | `/api/license/fingerprint-request?customer_id=` | 下载离线指纹请求文件（JSON） |

```ts
type LicenseStatus = {
  state: "community" /* 社区版，不需要授权 */ | "unlicensed" | "active" | "grace" | "expired" | "revoked" | "invalid";
  mode: "online" | "offline" | null;
  license_id: string | null; license_type: string | null; email: string | null;
  expires_at: string | null; days_remaining: number | null;
  max_inference_nodes: number | null;
  features: string[];
  last_contact_at: string | null; message: string | null;
  fingerprint: string;
}
```

没有有效授权时（未激活、过期、吊销、无效），企业版功能的接口返回 403 `license_required`，其余功能与社区版相同。网关 `/v1/*` 不检查授权。

## 网关（客户端调用）

OpenAI 兼容：`POST /v1/chat/completions`、`POST /v1/completions`、`POST /v1/embeddings`、`GET /v1/models`。
鉴权：`Authorization: Bearer sk-rst-...`。错误码（OpenAI 格式 `error.code`）：
`invalid_api_key` `key_disabled` `key_expired` `insufficient_quota` `budget_exceeded` `model_not_found`
`model_not_allowed` `rate_limit_rpm` `rate_limit_tpm` `rate_limit_concurrency` `model_busy`（排队超时）
`upstream_unavailable` `ip_not_allowed` `insufficient_balance`（402） `content_blocked` `pii_blocked` `prompt_injection_blocked` `moderation_blocked` `output_blocked`（以上 400，见“内容安全”） `moderation_unavailable`（503） `max_tokens_cap_exceeded`（n / best_of / 多个 prompt 超出 Key 或模型的输出上限） `unsupported_input`（模型拒绝图片/视频或音频输入） `invalid_json` `invalid_form`（multipart 表单无法解析） `invalid_parameter`（`n` / `best_of` 不是数字） `body_too_large`（请求体过大，或 JSON 值过多） `request_timeout`（408，请求体 5 分钟内没传完） `uploads_busy`（429，正在处理的上传过多） `upstream_error` `client_closed`（499） `endpoint_not_found`（404，网关不提供该 `/v1` 路径） `method_not_allowed`（405） `gateway_standby`（503，请求发到了备用网关） `internal`；文件与批量任务另有专用错误码，见文末“批量任务”。完整列表与状态码见 OpenAPI 文档（`GET /api/openapi.yaml`）。

---

# 1.0 增补（第二轮）

## Key 新增字段

```ts
type Key = { ...;
  ip_allowlist: string[];      // IP 或 CIDR；空 = 不限。不在名单内返回 403 ip_not_allowed
  max_tokens_cap: number;      // 单次请求输出上限，0 = 不限；超过时网关自动改小，未传时自动加上；n / best_of / 多个 prompt 时按条数均分
}
```
`KeyInput` 同样包含 `ip_allowlist`、`max_tokens_cap`。

## 模型新增字段

```ts
type Model = { ...;
  aliases: string[];           // 别名，客户端可用别名调用（如 gpt-4o-mini）；全局唯一，不能和其他模型名/别名重复
  fallback_model: string;      // 降级模型的名称；本模型排队超时或全部上游不可用时自动改用，"" = 不降级
}
```
`ModelInput` 同样包含 `aliases`、`fallback_model`。冲突时 400，message 说明原因。

## 响应缓存

按模型开启（`cache_mode`），默认关闭。适用于 `/v1/chat/completions`、`/v1/messages`、`/v1/responses` 和 `/v1/embeddings`（向量接口只做完全匹配）。

- **响应头** `X-Fabric-Cache`：`hit`（请求相同）、`reworded-hit`（只是问法略有不同）、`miss`（没命中，交给模型）。没有这个头表示该请求不走缓存。
- **绕过**：请求头 `Cache-Control: no-cache` 取新回答并更新缓存；`no-store` 既不读也不写缓存。
- **隔离**：只在同一项目内共用，同一项目的不同 Key 之间会共用。接口、是否流式、模型的全部配置（含上游）、请求里的每个字段（脱敏和 Key 输出上限生效之后）有一项不同就不命中；流式和非流式的回答分开存。
- **计费**：命中照样检查 Key、限流、预算、余额和内容安全，也占一次 RPM；不扣 Token，费用为 0。调用日志的 `cache`、`cache_tokens` 记录命中方式和省下的 Token，回答里的 `usage` 仍是当初生成时的用量，`id` 也与当初相同。
- **不缓存的请求**：带工具（`tools` / `functions` / `mcp_servers`）或联网搜索，`n` / `best_of` 大于 1，`temperature` 大于 1（不填照常缓存），控制台在线体验。`previous_response_id` 本来就返回 400；`store` 不影响缓存，不想进缓存请用 `no-store`。
- **不缓存的回答**：出错、被截断（`length`）、被过滤、含工具调用、没有正文、客户端中途断开、流中断、由降级或超长转向模型返回、超过 2 MB。
- **reworded 的规则**：只比较文字，不调用任何模型。只有最后一条用户消息可以不同，其余上下文须完全一致；对话必须是纯文本，最后的问题不超过 500 字。两个问题去掉下面这些差别后，必须逐字相同、顺序相同：
  - 全角半角、多余空格、中文与英文数字之间的空格、英文问句和 `please` 的句首大小写；
  - 句末句号，以及本身已是问句（“怎么”“是什么”“吗”、`what is` 等）时末尾的问号；
  - 开头的“请问”/ `please`，问号之后的“谢谢”/ `thanks`；
  - “怎么 / 如何 / 怎样”之间，以及句首的 `how can I` / `how to` 之间。
- **reworded 命中很少**：换一个词、换语序、多一个词都不命中。问题含引号、冒号、换行，或涉及翻译、读写、词句时，只做完全匹配；系统提示词或前文提到翻译、改写、纠错等时也一样。
- **reworded 仍可能答错**：应用处理的是用户这句话的字面，而提示词里看不出来时（例如统计字符、评价语气），会得到另一种写法的结果。这类模型请用 `exact`。
- **两种模式都会重复旧回答**：问“今天”“最新”这类内容的应用，请缩短有效期或关闭缓存。
- **存放**：在网关内存里，最多 256 MB 或 2 万条，满了先淘汰最久没用的；重启后为空。保存或删除模型会清空该模型的缓存，修改内容安全设置会清空全部缓存。

## 双因素认证（TOTP）

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/auth/login` | 账号开启 2FA 时返回 `{mfa_required: true, mfa_token}`（不设 Cookie），5 分钟内有效 |
| POST | `/api/auth/mfa/verify` | `{mfa_token, code}` → `{user}`，设置 Cookie；错误 401 `invalid_code` |
| POST | `/api/auth/mfa/setup` | 登录后：生成密钥 → `{secret, otpauth_url}`（前端把 otpauth_url 渲染成二维码） |
| POST | `/api/auth/mfa/enable` | `{code}` → 204；验证成功后开启 |
| POST | `/api/auth/mfa/disable` | `{password}` → 204 |

`User` 新增 `mfa_enabled: boolean`。管理员可 `PATCH /api/users/{id}` 传 `{mfa_reset: true}` 清除某用户的 2FA（用户丢手机时）。
系统设置 `require_mfa_for_admins` 为 true 时，未开启 2FA 的管理员登录后 `user.mfa_setup_required = true`，前端应强制跳到设置 2FA 页面，其他写接口返回 403 `mfa_setup_required`。

## 品牌定制（白标）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/branding` | **无需登录**（登录页使用）→ `Branding` |
| PUT | `/api/branding` | admin，`Branding` → `Branding`（仅企业版；社区版固定为默认外观） |

```ts
type Branding = {
  product_name: string;        // 默认 "RST AI Fabric"，显示在侧栏、登录页、浏览器标题
  logo_data_url: string;       // "" 或 data:image/png|svg+xml|jpeg;base64,...，≤ 256KB
  primary_color: string;       // "" 或 #RRGGBB，覆盖主题主色
}
```

## 系统设置

`GET /api/settings`（admin）→ `Settings`；`PUT /api/settings`（admin）部分更新 → `Settings`

```ts
type Settings = {
  require_mfa_for_admins: boolean;
  smtp: { host: string; port: number; username: string; password: string /* 读取时 "****" 或 "" */;
          from: string; tls: boolean };
}
```

## 告警

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/alerts/channels` | `{items: Channel[]}` |
| POST | `/api/alerts/channels` | `ChannelInput` → `{channel}` |
| PATCH | `/api/alerts/channels/{id}` | 部分 `ChannelInput` → `{channel}` |
| DELETE | `/api/alerts/channels/{id}` | 204 |
| POST | `/api/alerts/channels/{id}/test` | 发送测试消息 → `{ok, error?}` |
| GET | `/api/alerts/rules` | `Rules` |
| PUT | `/api/alerts/rules` | `Rules` → `Rules` |
| GET | `/api/alerts/history?page=&page_size=` | `{items: AlertEvent[], total}` |

```ts
type Channel = {
  id: string; name: string;
  type: "webhook" | "feishu" | "wecom" | "dingtalk" | "email";
  target: string;      // webhook/feishu/wecom/dingtalk: 机器人 URL；email: 逗号分隔的收件人
  secret: string;      // 飞书/钉钉签名密钥（可选），读取时 "****" 或 ""
  enabled: boolean; created_at: string;
}
type ChannelInput = Pick<Channel, "name"|"type"|"target"|"secret"|"enabled">
type Rules = {
  budget_warn_percent: number;       // 预算达到该百分比时预警，默认 80；0 = 关闭预警
  budget_exhausted: boolean;         // 预算用尽时告警
  upstream_down: boolean;            // 上游节点故障/恢复
  license_expiring_days: number;     // License 剩余天数 ≤ 该值时每天提醒，默认 15；0 = 关闭
  license_invalid: boolean;          // License 失效/吊销/宽限期
}
type AlertEvent = { id: number; created_at: string; kind: string;   // budget_warn | budget_exhausted | upstream_down | upstream_up | license_expiring | license_invalid | test
  title: string; message: string; channels: string[]; error: string | null }
```

同一事件在同一周期内只发送一次（预算按日/月，License 每天一次，上游故障/恢复各一次）。

## 控制台在线体验（Playground）

`POST /api/playground/chat`（admin）：body 与 OpenAI `/v1/chat/completions` 相同（支持 `stream`），不需要 API Key；
请求计入调用日志，Key 显示为“控制台体验”（`key_id = "playground"`，归入默认项目），不受 Key 限流/预算约束，但受模型并发上限约束。

## 网关新增接口

`POST /v1/rerank`、`POST /v1/score`（vLLM 原生）；`POST /v1/messages`（Anthropic Messages 格式，支持 `x-api-key` 头，
错误按 Anthropic 格式返回）。`POST /v1/messages/count_tokens`（Anthropic 格式，返回 `{"input_tokens": N}`，Claude Code 用它决定何时压缩上下文）：
由模型的上游计数，`anthropic` 上游转发到其 `count_tokens`，vLLM 上游调用服务根路径的 `/tokenize`（按模型的对话模板计数）；
都不支持时（Azure、Gemini、Bedrock、无 `/tokenize` 的云端 API）返回 400 `unsupported_endpoint`，上游出错或超时（30 秒）返回 502 `upstream_unavailable`，两种情况客户端都会自行估算。
不计量、不记日志、不占用 Key 的 RPM/TPM/并发额度，全网关同时最多 16 个计数请求（超出返回 429 `rate_limit_concurrency`）；
校验 Key、模型白名单、图片/音频输入开关、屏蔽词、PII 和提示词注入规则，不调用外部审核服务。`POST /v1/responses`（OpenAI Responses API 格式，1.2.3 起）：网关把请求转换成
chat completions 处理，再把结果按 Responses 格式返回（流式事件 `response.created` … `response.output_text.delta` …
`response.completed`），任何上游都能用，计量、限额、内容安全、PII 打码与 chat completions 相同。网关不保存会话：
`previous_response_id`、`conversation`、`background`、`item_reference` 返回 400 `unsupported_parameter`，客户端需在
`input` 里带完整对话（相当于 `store: false`）；联网搜索、文件检索等 OpenAI 托管工具会被忽略。`GET /metrics`：Prometheus 指标（可用 `RST_FABRIC_METRICS_TOKEN` 设置 Bearer 令牌）。

### 图片和音频（OpenAI 格式）

| 路径 | 请求 | 响应 |
|---|---|---|
| `POST /v1/images/generations` | JSON | JSON；`stream: true` 时为 SSE |
| `POST /v1/images/edits` | multipart（也接受用 URL 引用图片的 JSON） | 同上 |
| `POST /v1/audio/transcriptions` | multipart | JSON、纯文本、srt、vtt 或 SSE，由 `response_format` / `stream` 决定 |
| `POST /v1/audio/translations` | multipart | 同上 |
| `POST /v1/audio/speech` | JSON | 音频，边生成边下发 |

```bash
# 文生图
curl $BASE/v1/images/generations -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" \
  -d '{"model": "qwen-image", "prompt": "水墨风格的山水", "n": 1, "size": "1024x1024"}'

# 改图
curl $BASE/v1/images/edits -H "Authorization: Bearer $KEY" \
  -F model=qwen-image-edit -F prompt="把背景换成海边" -F image=@photo.png

# 语音转文字（vLLM 部署的 Whisper 等模型）
curl $BASE/v1/audio/transcriptions -H "Authorization: Bearer $KEY" \
  -F model=whisper-large-v3 -F language=zh -F file=@meeting.wav

# 文字转语音
curl $BASE/v1/audio/speech -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" \
  -d '{"model": "cosyvoice", "input": "您好，欢迎致电", "voice": "default"}' -o speech.mp3
```

- **上游**：`openai`（vLLM、本地图片/语音服务、OpenAI）和 `azure` 类型可用，`anthropic`、`gemini`、`bedrock` 返回 400 `unsupported_endpoint`。Key 校验、限流、排队、负载均衡、重试和降级与其他接口相同；降级模型也要能提供同一接口。
- **大小**：multipart 请求合计不超过 64 MiB，其中文本字段不超过 1 MiB，超出返回 413 `body_too_large`；须在 5 分钟内传完。上传内容保存在网关内存里直到请求结束（重试要重发），全网关合计最多 512 MiB，其中单个项目最多占 256 MiB（含正在上传、传得慢或停住的请求），任一上限满了都返回 429 `uploads_busy`。表单无法解析返回 400 `invalid_form`。单个响应最多 512 MiB。
- **计费**：上游返回了 Token 用量就按 Token 单价计，再加上模型的 `request_price`：图片按实际返回的张数，音频按次。失败的调用不收费；上游已开始返回、客户端自行断开的照常收费。断开时还没收到上游的用量，且模型设置了 Token 单价的，按估算的 Token 计：输入为文本字段字节数 ÷ 3，输出为每张图片或每次音频调用 1024 Token，张数按请求的 `n`；上传的文件不计入。上游自己出错或中断的不估算。除此之外网关不估算 Token，所以上游不报用量时，Key 和项目的 Token 预算、TPM 限制不会计入这些调用，请用 RPM、并发上限或预付费余额控制。
- **内容安全**：屏蔽词和个人信息规则只检查文本字段（`prompt`、`input`、`instructions` 等）。**图片和音频本身不检查，生成的图片、语音和转写结果也不检查。**
- **输入开关**：关闭图片输入（`block_image`）的模型拒绝改图，关闭音频输入（`block_audio`）的模型拒绝转写和翻译；文生图和文字转语音不受影响。
- **对话内容留存**：只保存文本，图片和音频以类型和大小的占位文字代替。
- **上游中途断开**：已经下发了部分内容时，网关直接断开连接，客户端会得到读取错误，而不是一个不完整的文件。

## 视频生成

OpenAI 视频接口的格式，转发给提供该接口的自建引擎（vLLM-Omni、SGLang Diffusion）。只支持 `openai` 类型的上游。OpenAI 自己的视频接口已于 2026-09-24 停用。

| 接口 | 说明 |
|---|---|
| `POST /v1/videos` | 提交任务，立即返回 `{id, status, ...}`。multipart 或 JSON，能否用 JSON 取决于引擎，vLLM-Omni 用 multipart |
| `GET /v1/videos/{id}` | 查询状态：`queued`、`in_progress`、`completed`、`failed` |
| `GET /v1/videos/{id}/content` | 下载成品，支持 `Range` 和 `variant` |
| `DELETE /v1/videos/{id}` | 取消或删除 |

```bash
curl $BASE/v1/videos -H "Authorization: Bearer $KEY" \
  -F model=wan2.2-t2v -F prompt="海浪拍打礁石" -F size=1280x720 -F seconds=4
curl $BASE/v1/videos/$ID -H "Authorization: Bearer $KEY"
curl $BASE/v1/videos/$ID/content -H "Authorization: Bearer $KEY" -o out.mp4
```

- **任务归属**：`id` 由网关生成，网关记录任务在哪个上游，后续请求都发到那里，有多个上游时也不会查错。同一项目的 Key 都能访问，其他项目返回 404 `video_not_found`。上游被移除、引擎重启丢失任务、或超过 30 天，同样返回 404。
- **计费**：引擎接受任务时按模型的 `request_price` 收一次，之后生成失败不退。查询、下载和删除不计费、不限流、不进调用日志，额度用完后仍可下载已提交的视频。
- **并发上限**：只约束提交请求，不约束引擎里正在生成的任务，排队由引擎负责。
- **参考图**：`input_reference` 等文件随 multipart 上传，大小限制与图片接口相同；关闭图片输入（`block_image`）的模型拒绝带参考图的请求。
- **内容安全**：只检查 `prompt` 和 `negative_prompt`，视频本身不检查。

---

# 1.0 增补（第三轮）

## 内容安全（敏感词）

`GET /api/content-safety`（admin）→ `ContentSafety`；`PUT /api/content-safety`（admin）→ `ContentSafety`

```ts
type ContentSafety = {
  enabled: boolean;
  action: "block" | "mask";   // block：整条请求拒绝（400 content_blocked）；mask：命中词替换为 *** 后继续
  words: string[];            // 最多 10000 个，不区分大小写
}
```

检查范围：chat/completions 的 messages、completions 的 prompt、Anthropic messages 的 system 与 messages 中的文本。
被拦截的请求写入调用日志（status 400，error 以 `content_blocked:` 开头，含命中词）。

### 个人信息脱敏

`ContentSafety` 新增 `pii?: PIIConfig`（PUT 时省略则保留已存配置；旧配置读出为关闭）：

```ts
type PIIConfig = {
  enabled: boolean;
  types: ("phone" | "id_card" | "bank_card" | "email")[];
  action: "mask" | "block";              // block：400 pii_blocked，message 只列类型，不含号码
  mask_style: "placeholder" | "partial"; // [手机号] / 138****5678
  mask_output: boolean;                  // 同时对 chat 模型输出脱敏（含流式）
}
```

`POST /api/content-safety/test`（admin）`{text, types?, mask_style?}` → `{masked, counts}`，与网关使用同一套检测代码，不保存不记录。

识别规则（只匹配完整数字串，前后紧邻字母、数字、`_` 或小数点的不算）：
- 手机号：`1[3-9]` + 9 位，可带 `+86`/`86`，可按 3-4-4 用空格或 `-` 分组。
- 身份证号：18 位，省级代码、出生日期（1900 年至今）和 GB 11643 校验位都须正确，末位可为 X/x；可按 6-8-4 分组。15 位旧号校验省级代码与日期。
- 银行卡号：16–19 位，卡组织号段（4、51–55、2221–2720、62、60/65、3[05689]、5x/6x、9）且 Luhn 校验通过，可按 4 位分组；同一串若是有效身份证号则按身份证号处理。13 位毫秒时间戳、以 1 开头的微秒/纳秒时间戳与雪花 ID、以 20 开头的日期型订单号不会命中。
- 邮箱（可选）：`local@domain.tld`，忽略 `git@host`。

脱敏在内容留存之前进行，调用日志与留存内容不含原始号码；mask 模式的响应带 `X-PII-Masked: <个数>`。
JSON 字符串里的工具参数按值脱敏，保持合法 JSON。不处理：请求中的 JSON 数字字段、logprobs、embeddings/rerank 的输出。
流式输出对每个字段保留可能未完结的号码尾部，跨 chunk 拆开的号码同样能识别，代价是这部分文本晚一个 chunk 下发。

### Token ID 形式的输入与输出

内容安全只能检查文本。`prompt`、`input` 等输入字段传 Token ID（`[1,2]`、`[[1,2],[3]]`），或使用 vLLM 的 `prompt_embeds` 时：
- 请求照常处理，即使检查设为拦截（LangChain 等工具做向量化时默认传 Token ID）；开启了请求侧检查时，`Log.safety_note` 记 `unscreened:token_ids`，可在调用日志中找出这类调用。

只要开启了任一项回复侧检查（回复检查、个人信息输出打码、外部审核的 `output`）：
- 请求里的 `return_token_ids`、`return_tokens_as_token_ids` 会被去掉，请求照常处理，回复中没有 Token ID。

检查全部关闭时，以上参数原样转发。

### 打码不改动的内容

没有命中时，转发给模型的请求与关闭检查时相同，非流式回复逐字节不变；流式回复文本不变，但可能是敏感词或号码开头的尾部会晚一个 chunk 发出。
命中时也不改动工具定义、`tool_choice`、输出格式约束（`response_format`、`guided_*`、`structured_outputs` 等）、工具名、调用 ID 和思考签名，其中的敏感词和个人信息不会打码；拦截模式仍会检查这些内容（`response_format` 与 ID 除外）。

### 回复检查、提示词注入、外部审核

提示词注入和外部审核是企业版功能。没有有效 License 时，已开启的规则继续生效，但这两段只能关闭（`enabled: false`），开启或修改返回 403 `license_required`；其他设置不受影响。

`ContentSafety` 新增三节，默认都关闭；PUT 时省略某一节则保留已存配置：

```ts
output?: { enabled: boolean; action: "mask" | "block" }      // 敏感词表用于模型回复，与请求侧的 enabled 互不影响
injection?: { enabled: boolean; action: "log" | "block" }    // 内置提示词注入规则
moderation?: {
  enabled: boolean;
  url: string;                  // http(s)，不能含用户名密码
  input: boolean;               // 检查请求
  output: boolean;              // 检查非流式回复
  timeout_ms: number;           // 200–10000，默认 3000
  on_error: "allow" | "block";  // 无有效应答时：放行并记入日志 / 返回 503 moderation_unavailable
  token?: string;               // 只写：Bearer 令牌，加密保存；省略 = 不变（地址改了须重填，否则 400 secret_required），"" = 清除
  token_set: boolean;           // 只读
}
```

**回复检查**（仅 chat 类接口）：检查正文、思考内容、拒答说明和工具调用参数。
- 打码：命中词替换为 `***`。非流式回复有命中时清空 `logprobs`；流式回复只清空文本被改动、被暂存或不含文本的 chunk，因为它会逐字还原原文。
- 拦截，非流式：返回 400 `output_blocked`。
- 拦截，流式：发出命中词之前的文本后结束，chat / completions 的 `finish_reason` 为 `content_filter`，Responses 为 `response.incomplete`（reason `content_filter`），Anthropic 的 `stop_reason` 为 `refusal`。已发出的文本无法收回。同时断开上游，停止生成。
- 拆在多个 chunk 里的词也能识别：可能是词开头的尾部文本会暂存到下一个 chunk，最多比最长的敏感词少一个字。
- 已生成的 Token 照常计费；被截断的流拿不到上游用量，按中断的流估算。日志 `error` 为 `output_blocked: …`（含命中词），留存内容是检查后的文本。
- 不处理：流式回复中旧式 `function_call` 与自定义工具的输入、工具参数里以 `\uXXXX` 转义书写的文字，以及 embeddings / rerank 的输出。

**提示词注入**：规则分三类，`ignore_instructions`（忽略之前的指令）、`reveal_prompt`（索要系统提示词）、`role_override`（改换角色、越狱、伪造系统消息），覆盖中英文常见说法。
只检查用户消息、工具消息和 completions 的 `prompt`，不检查 system / developer / assistant 消息，也不检查 embeddings / rerank 输入。
规则靠句式匹配，换个说法就可能漏判，讨论这类攻击的正常文本也可能误判，建议先用 `log` 观察。
`log`：请求照常处理，`Log.safety_note` 记为 `injection:<规则>,…`。
`block`：用户最新一轮输入命中时返回 400 `prompt_injection_blocked`。最新一轮指最后一条 assistant 消息之后的 user 消息文本，或 completions 的 `prompt`；末尾由调用方预填的 assistant 消息不算。更早的消息、工具结果（`role: "tool"`、Anthropic `tool_result`）和文档内容命中时只记入 `safety_note`，不影响后续对话和智能体运行。

**外部审核**：网关向 `url` 发送 POST，应答须为 200：

```
请求 {"stage": "input" | "output", "text": "…", "project": "<项目 ID>", "model": "…"}   Authorization: Bearer <token>（已设置时）
应答 {"allowed": true | false, "reason": "…"}
```

- `text` 是敏感词和个人信息打码之后的文本。请求为模型会读到的全部文本（含 system、历史消息和工具定义），各段以换行分隔；回复为正文、思考内容和工具参数。
- 请求不通过返回 400 `moderation_blocked`，`reason`（最多 200 字节）会告诉调用方；回复不通过返回 400 `output_blocked`，`reason` 只写日志。
- 超时、非 200（含重定向，网关不跟随）、应答缺少 `allowed` 都算无有效应答，按 `on_error` 处理；放行时 `Log.safety_note` 记 `moderation_failed:input` 或 `moderation_failed:output`。
- `on_error: "allow"` 时，连续 3 次连不上、超时或返回 5xx 后暂停调用 5 秒，期间直接放行，不再等待；之后先放一个请求去试，恢复后即正常送审。
- 因审核服务不可用而放行的回复不写入响应缓存。等待回复审核时客户端断开，按 499 `client_closed` 结束，回复不发送、不缓存、不留存，Token 照常计费。
- 审核回复期间不占用模型的并发名额。
- **流式回复不送外部审核**，只做敏感词检查和个人信息脱敏：审核要看到完整回复，等于取消流式。调用方自己决定是否流式，需要审核全部回复时不能只靠这一项。
- 每个请求因此多一次（检查回复时两次）同步调用，耗时计入延迟。

## 对话内容留存

`Project` 新增 `record_content: boolean`（`ProjectInput` 同样可写）。开启后，该项目下 Key 的请求体与回复文本（各截断到 64KB）随调用日志保存，
保留期同调用日志。`Log` 新增 `has_content: boolean`。`Log.safety_note: string | null` 是未拦截请求的内容安全记录（见“内容安全”）。

`GET /api/logs/{id}/content`（admin）→ `{ request: string; response: string; truncated: boolean }`；
读取会写审计日志 `log.view_content`。

## 管理 API 令牌

供客户系统自动化调用控制台 API：`Authorization: Bearer fab_...`（与 Cookie 会话二选一，权限同其角色，不受 2FA 策略约束）。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/tokens` | admin → `{items: ApiToken[]}` |
| POST | `/api/tokens` | admin，`{name, role, expires_at}` → `{token: ApiToken, secret: "fab_..."}`，secret 只返回这一次 |
| DELETE | `/api/tokens/{id}` | admin，204 |

```ts
type ApiToken = { id: string; name: string; prefix: string; role: "admin" | "viewer" | "auditor";
  created_by: string; last_used_at: string | null; expires_at: string | null; created_at: string;
  active: boolean }  // 1.1：false 表示已过期，或创建人已删除、停用或不再是管理员
```

审计日志中令牌操作的 `username` 显示为 `token:<名称>`。

1.1 起令牌绑定创建人（按用户 ID）：创建人被删除、停用或不再是管理员后，令牌立即失效（返回 401），恢复后自动恢复；用令牌创建的令牌归属同一创建人。`role` 只能是 `admin`、`viewer` 或 `auditor`。升级时已有令牌按创建人用户名回填，找不到创建人的令牌会失效，需重新创建。

---

# 1.0 增补（第四轮）：单点登录（OIDC）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/sso/info` | **无需登录** → `{enabled: boolean, display_name: string}`；登录页据此显示 SSO 按钮 |
| GET | `/api/auth/sso/start` | 浏览器跳转入口（按钮直接 `location.href = "/api/auth/sso/start"`），302 到身份提供方 |
| GET | `/api/auth/sso/callback` | 身份提供方回调；成功 302 到 `/`，失败 302 到 `/login?sso_error=<中文原因>` |
| GET | `/api/sso` | admin → `{config: SSOConfig, redirect_uri: string}`（redirect_uri 需登记到身份提供方） |
| PUT | `/api/sso` | admin，`SSOConfig` → 同 GET；启用时会先连接身份提供方校验，失败 400 `sso_discovery_failed` |

```ts
type SSOConfig = {
  enabled: boolean;
  display_name: string;      // 登录按钮文字，默认“企业账号登录”
  issuer: string;            // 如 https://sso.acme.cn/realms/main
  client_id: string; client_secret: string;   // 读取时 "****" 或 ""
  scopes: string[];          // 默认 openid profile email
  username_claim: string;    // 默认 preferred_username（缺失时用 email、sub）
  groups_claim: string;      // 默认 groups
  admin_groups: string[];    // 属于这些组的用户为管理员，每次登录同步
  default_role: "viewer" | "admin";
  auto_create: boolean;      // 首次登录自动开通账号
}
```

`User` 新增 `auth_source: "local" | "oidc"`。SSO 用户没有本地密码（不能本地登录、不能改密码/重置密码），
不受“管理员必须开启 2FA”策略约束（由身份提供方负责多因素认证）。同名本地账号不会被 SSO 自动接管。

---

# 1.0 增补（第五轮）：租户自助（项目成员）

新增用户角色 `member`（项目成员）：只能看到自己加入的项目，以及这些项目下的 Key、调用日志、用量报表、总览；
可以在所属项目下自助创建 Key；看模型列表时不返回上游信息（`upstreams: []`）。
`admin` 看全部、可写全部；`viewer` 看全部、只读。

项目内角色：`owner`（负责人）可管理本项目全部 Key 和成员；`member` 只能管理自己创建的 Key。
成员不能设置 Key 的 `priority`（固定为 normal），不能修改项目预算，不能访问用户、审计、告警、系统设置、模型配置。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/projects/{id}/members` | 能看到该项目的用户 → `{items: Member[]}` |
| PUT | `/api/projects/{id}/members` | 管理员或该项目 owner，`{username, role: "owner"\|"member"}` 添加或改角色 → 同 GET；只有 `member` 角色的用户能加入项目 |
| DELETE | `/api/projects/{id}/members/{user_id}` | 管理员或该项目 owner → 204 |

```ts
type Member = { project_id: string; user_id: string; username: string; role: "owner" | "member"; created_at: string }
```

`User.role` 增加 `"member"`；`Key` 新增 `created_by: string`（创建者用户 ID）。
成员创建 Key 时必须传 `project_id`。没权限操作的 Key 返回 404。

---

# 1.0 增补（第六轮）：基于 vLLM 实时负载的调度

网关每 3 秒抓取各上游 vLLM 的 `/metrics`（地址为上游 URL 去掉 `/v1` 后加 `/metrics`），读取运行中请求数、排队数、KV Cache 占用率，
路由时综合网关在途数与这些指标选择最空闲的节点（KV Cache 超过 80% 额外降权）；抓不到指标时退回“最少在途 + 权重”。

`Upstream` 新增只读字段：

```ts
engine: { running: number; waiting: number; kv_cache_usage: number /* 0..1 */ } | null   // 10 秒内无数据为 null
```

Prometheus 新增：`fabric_engine_running`、`fabric_engine_waiting`、`fabric_engine_kv_cache_usage`（按 model、upstream）。

---

# 1.0 增补（第七轮）：GPU 节点监控

每台 GPU 服务器运行 `rst-ai-fabric-agent`（静态二进制），每 15 秒上报 GPU 与主机状态。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/nodes` | admin → `{items: Node[]}` |
| POST | `/api/nodes` | admin，`{name}` → `{node, token: "fnd_..."}`，token 只返回这一次，填入 agent 的 `RST_FABRIC_NODE_TOKEN` |
| DELETE | `/api/nodes/{id}` | admin，204 |
| POST | `/api/nodes/{id}/approve` | admin，`{address}` → `{node}`。接受 `info.pending`：节点首次上报之后新开启的远程管理，或变更后的访问地址；内容已变化时 409 `nothing_pending` |
| POST | `/api/nodes/{id}/token` | admin → `{token}`，重新生成节点令牌，旧令牌立即失效 |
| POST | `/api/agent/heartbeat` | agent 专用（`Authorization: Bearer fnd_...`） |
| GET | `/api/agent/binary?os=&arch=` | agent 专用，下载网关内置的签名 agent（心跳响应中 `agent_update: {version, sha256, size}` 提示时） |
| GET | `/api/agent/binary.sig?os=&arch=` | agent 专用，上述程序的 Ed25519 发布签名（base64） |

```ts
type GPU = { index: number; name: string; uuid: string; utilization: number /* % */;
  memory_used_mib: number; memory_total_mib: number; temperature_c: number; power_w: number;
  mig?: { id: string /* "0:1"，部署的 gpus 中这样写 */; profile: string /* "3g.20gb" */; uuid: string; memory_mib: number }[] }
type Node = { id: string; name: string; hostname: string; agent_ip: string;
  info: { os: string; arch: string; agent_version: string; driver_version: string; cpus: number; load1: number;
          mem_total_mib: number; mem_available_mib: number; gpus: GPU[]; error?: string;
          gpu_vendor?: "amd" /* 不填为 NVIDIA */; rocm_version?: string };
  labels: Record<string,string>;   // 管理员设置，自动选择节点时可按标签筛选
  last_seen_at: string | null; online: boolean /* 60 秒内有上报 */; created_at: string }
```

`PATCH /api/nodes/{id}`：admin，`{labels: {"zone": "a"}}` 整体替换节点标签（最多 20 个，键和值为字母、数字和 `. _ / -`，最长 63 个字符）→ `{node}`。

Agent 启动方式：`RST_FABRIC_SERVER=https://ai.example.com RST_FABRIC_NODE_TOKEN=fnd_... ./rst-ai-fabric-agent`
（`-once` 参数打印一次采集结果用于排查）。

告警规则 `Rules` 新增：`node_offline: boolean`（默认 true，节点离线/恢复）、`gpu_temp_celsius: number`（默认 85，GPU 达到该温度告警，每卡每小时最多一次；0 = 关闭）。
`AlertEvent.kind` 新增：`node_offline`、`node_online`、`gpu_overheat`。

---

预付费项目每次调用按费用实时扣减余额；余额 ≤ 0 时网关返回 **402** `insufficient_balance`（OpenAI 错误格式）。1.1 起请求进入时按"预估输入 Token（请求字节数 ÷ 3）+ 输出上限（max_tokens，未设置按 1024；n / best_of / 多个 prompt 时乘以条数）× 单价"预留额度，未被在途请求占用的余额不足时同样返回 402，结束后按实际用量结算，避免并发请求集体透支。

> 预付费钱包和对账单是企业版功能。没有有效 License 时，下面三个接口和把项目改成 `prepaid` 返回 403 `license_required`；已有的预付费项目照常调用，**余额用完也不拒绝**，用量继续从余额扣减（可能变成负数），License 恢复后重新按余额限制。改回 `none` 随时可以。

`Project` 新增 `billing_mode: "none" | "prepaid"`（`ProjectInput` 可写）、`balance: number`（元，只读）。

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/projects/{id}/recharge` | admin，`{amount, note}`：正数充值、负数扣减（扣减必须填备注），金额按分取整 → `{transaction: WalletTx}`；非预付费项目 409 `not_prepaid` |
| GET | `/api/projects/{id}/transactions?page=&page_size=` | 能看到该项目的用户 → `{items: WalletTx[], total}` |
| GET | `/api/projects/{id}/statement?month=YYYY-MM` | 能看到该项目的用户 → `Statement`（默认本月） |

```ts
type WalletTx = { id: number; project_id: string; amount: number; balance_after: number; note: string; created_by: string; created_at: string }
type Statement = { project: Project; month: string;
  by_model: UsageRow[]; by_day: UsageRow[]; by_key: UsageRow[];
  transactions: WalletTx[]; total_cost: number; recharged: number }
```

告警规则 `Rules` 新增 `balance_low_cny: number`（默认 100，预付费余额低于该值每天提醒一次；0 = 关闭）。
`AlertEvent.kind` 新增 `balance_low`、`balance_exhausted`。网关错误码新增 `insufficient_balance`（402）。

**前缀亲和**：模型有多个上游时，网关对请求前缀（system 与开头的消息，最多 2KB，短于 256 字节不启用）做 rendezvous 哈希，
相同前缀固定发往同一台 vLLM 以复用前缀缓存（建议 vLLM 开启 `--enable-prefix-caching`，新版本默认开启）；
若该节点负载比最空闲节点高出 2 个单位以上则改走最空闲节点。

---

# 1.0 安全加固（第九轮）

- **SSO**：`SSOConfig.default_role` 可为 `member`；新增 `redirect_url`（固定回调地址，留空则按请求推导，生产建议填写）。
  发起登录时下发 `fabric_sso_state` Cookie，回调必须匹配（防登录 CSRF）；同步角色只在“管理员 / 非管理员”之间切换，不会把手动设置的 member 改成 viewer。
- **登录限流**：同一 IP 15 分钟内失败 10 次、同一用户名（含 2FA 验证码失败）失败 20 次即锁定 15 分钟（429 `too_many_attempts`）；成功登录不清零计数。
- **成员修改 Key 只能收紧**：非管理员不能重新启用被停用的 Key、不能扩大模型范围、不能调高或取消限额/预算/总额度、不能延长到期时间，否则 403 `admin_only`（message 说明原因）。
- **网关**：预算、余额、限流检查在读取请求体之前完成；`stream` 只要不是 `false` 即按流式处理并强制返回 usage；流式中断且未收到 usage 时按请求体大小估算提示词 Token；502 不再返回上游地址。
- **内容安全**覆盖请求体中所有文本字段（含 rerank/score 输入、工具参数），跳过 id/role/type 与图片等二进制字段。
- **日志写入**：客户端提交的模型名等文本入库前清洗（去除 NUL、修正 UTF-8、限长）；批量写入失败时逐条重试，不会因单条异常丢失整批计费数据。

---

# 1.1：飞书登录

企业版功能。没有有效 License 时设置接口返回 403 `license_required`；飞书账号中只有管理员能登录（用于更换 License），其他人会回到登录页并看到原因，也不会自动开通新账号。本地账号不受影响。

在飞书开放平台创建“企业自建应用”，开启“网页应用”，安全设置中登记重定向 URL（即下方 `redirect_uri`）。
企业自建应用只有本企业成员能授权；如使用商店应用，请填写 `tenant_keys` 限制企业。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/sso/info` | 无需登录；新增 `feishu: {enabled, display_name}`；`first_run: boolean`（尚无任何用户登录过时为 true，登录页据此显示初始密码提示） |
| GET | `/api/auth/feishu/start` | 浏览器跳转入口（扫码/授权页；在飞书客户端工作台内打开可免登） |
| GET | `/api/auth/feishu/callback` | 回调；成功 302 到 `/`，失败 302 到 `/login?sso_error=` |
| GET | `/api/sso/feishu` | admin → `{config: FeishuConfig, redirect_uri}` |
| PUT | `/api/sso/feishu` | admin，`FeishuConfig` → 同 GET |

```ts
type FeishuConfig = {
  enabled: boolean;
  display_name: string;            // 按钮文字，默认“飞书登录”
  domain: "feishu" | "lark" | "custom";   // 飞书 / Lark 国际版 / 私有化部署
  base_url: string;                // domain=custom 时的地址（https）
  app_id: string; app_secret: string;     // 读取时 "****"
  redirect_url: string;            // 固定回调地址，留空自动推导
  tenant_keys: string[];           // 允许登录的企业 tenant_key，空 = 不限
  admin_emails: string[];          // 这些邮箱的用户为管理员（每次登录同步）
  admin_user_ids: string[];        // 或按飞书 user_id / open_id 指定管理员
  default_role: "member" | "viewer" | "admin";   // 默认 member
  auto_create: boolean;            // 首次登录自动开通
}
```

`User.auth_source` 新增 `"feishu"`；`User` 新增 `display_name`（飞书姓名，每次登录同步）。
用户名取企业邮箱（无邮箱时为 `feishu_<user_id>`）。飞书用户不能本地登录或改密码，不受本地 2FA 策略约束。

---

# 1.1：远程部署 vLLM（节点 Agent 管理）

节点 Agent 以 `RST_FABRIC_AGENT_MANAGE=1` 启动后，可在控制台远程启停该节点上的推理容器。Agent 主动拉取配置（网关无需能访问节点），
只运行 `RST_FABRIC_ALLOWED_IMAGES` 允许的镜像（默认 vLLM、SGLang、TensorRT-LLM 的官方镜像），用户参数只传给推理引擎，不能影响 Docker 参数。
部署的 `engine` 可为 `vllm`（默认）、`sglang`、`trtllm`、`custom`，节点在 `info.engines` 中列出它能运行的引擎；`custom` 需要节点设置 `RST_FABRIC_ALLOW_CUSTOM_ENGINE=1`。
vLLM 部署可带 `loras`（`[{name, path}]`，最多 20 个），每个适配器以自己的名称提供服务；移除正被模型使用的适配器返回 409 `lora_in_use`。

节点是 K8s 集群时，`node.info.cluster` 有值；部署到集群用 `gpu_count`（必填，1–16）和可选的 `gpu_type`（机器的 `nvidia.com/gpu.product` 标签）代替 `gpus`。登记上游时默认地址为集群内的服务名，NodePort 方式为集群地址。

`NodeInfo` 新增：`manage: boolean`、`docker: string`（Docker 版本，空 = 不可用）、`allowed_images: string[]`、`advertise_host: string`。节点的 `address` 是网关实际使用的地址；已开启远程管理的节点变更地址需要管理员允许（`info.pending.address`）。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/deployments?node_id=` | admin → `{items: Deployment[]}` |
| POST | `/api/deployments` | admin，`DeploymentInput`（必填 node_id）→ `{deployment}`；节点未开启管理或镜像不允许 400 `node_not_ready` |
| PATCH | `/api/deployments/{id}` | admin，部分 `DeploymentInput`（不能改 node_id）；`{desired_state: "stopped"}` 停止、`"running"` 启动，不带该字段则保持当前状态（对自动伸缩的部署，带上即视为手动操作）；改配置会自动重建容器 |
| DELETE | `/api/deployments/{id}` | admin，204（Agent 下次同步时删除容器） |
| GET | `/api/model-catalog` | admin → `{revision, custom, online, models, engines}`：控制台“常用模型”用的目录；`engines` 为推荐的引擎镜像 `{engine, vendor?, image}`（只来自厂商目录） |
| POST | `/api/model-catalog/refresh` | admin：立即从发布站获取；已关闭在线更新 409 `update_check_disabled`，获取失败 502 `catalog_fetch_failed`（保留现有目录） |
| PUT / DELETE | `/api/model-catalog/custom` | admin，`{models}`（格式同上）：上传自有模型，同 `id` 的覆盖厂商条目；DELETE 移除全部自有模型 |
| GET | `/api/deployments/{id}/revisions` | admin → `{items}`，最近 50 个配置版本，新的在前；启停、改名、更换密钥不产生版本 |
| POST | `/api/deployments/{id}/revisions/{number}/restore` | admin → `{deployment, missing_env}`：恢复到该版本并重建容器；名称、启停状态和密钥的当前值不变 |
| GET | `/api/deployments/export?node_id=&id=` | admin → YAML 文件；密钥类环境变量写成 `******`，启动参数原样写出 |
| POST | `/api/deployments/import` | admin，`{yaml, dry_run?}` → `{items, valid, applied}`：按节点名和部署名匹配，有则更新、无则新建，文件里没提到的部署不动；值为 `******` 的变量保留当前值；任一项有错则全部不执行 |
| POST | `/api/deployments/{id}/register` | admin，`{model_name?, host?, lora?}`：把该部署（填了 `lora` 则为其中的适配器）加为模型上游（模型不存在则创建），地址 `http://<节点的 address>:<port>/v1`；已登记过，或正被其他模型的自动伸缩停止、启动、排空中返回 409 `conflict` |

```ts
type Deployment = {
  id: string; node_id: string; node_name: string; name: string;   // name: 小写字母数字和 -
  image: string;              // 如 vllm/vllm-openai:v0.32.0
  model: string;              // HuggingFace 仓库名，或节点 RST_FABRIC_MODEL_DIR 下的 /models/... 路径
  served_model_name: string; port: number;  // 节点上对外端口（1024–65535，同节点唯一）
  gpus: string;               // "all"、"0,1"，或 MIG 切片 "0:1"（节点须上报该切片；开启 MIG 的 GPU 不能整卡选）
  args: string[];             // 额外 vLLM 参数，如 ["--max-model-len","8192","--gpu-memory-utilization","0.9"]；--host/--port/--model/--served-model-name 由系统设置
  env: Record<string,string>; // 如 {"HF_ENDPOINT":"https://hf-mirror.com","HF_TOKEN":"..."}
  desired_state: "running" | "stopped";
  status: "pending" | "starting" | "running" | "stopped" | "error";   // Agent 回报；running = vLLM /health 正常
  status_message: string; logs_tail: string;  // 启动中/出错时的最近日志
  container_id: string; status_at: string | null; created_at: string;
  placement?: Placement;      // 由网关选择节点时有值
}
type Placement = {
  auto: true; gpus: number;   // GPU 数量（1–16）；为 1 时也可能分到 MIG 切片
  memory_mib?: number;        // 模型共需的显存，每块 GPU 至少放下自己那份；0 = 不限
  labels?: Record<string,string>;   // 只用带有全部这些标签的节点
  strategy?: "binpack" | "spread";  // 集中（默认）或分散
  failover?: boolean;         // 节点离线 5 分钟后迁移到其他节点
  group?: string;             // 副本才有：所复制的部署的 id
}
```

自动选择节点：创建时 `node_id: "auto"` 并带 `placement`，网关挑选在线、开启管理、引擎和镜像允许的节点，分配空闲 GPU 和端口（请求的端口被占用时从 8000 起找空闲端口）；没有合适节点时 400 `node_not_ready`，message 列出各节点的原因。更新时 `placement` 只改变故障迁移的行为，`null` 关闭迁移。迁移时审计日志记录 `deployment.failover`，`AlertEvent.kind` 新增 `deployment_moved`（随 `node_offline` 规则开关）。

副本：`POST /api/deployments/{id}/replicas`（admin，`{replicas: 1–8}`）设置部署及其副本的总数，返回整组 `{items: Deployment[]}`，所复制的部署在第一个。新副本自动选择节点（优先没有该组成员的节点），以自己的密钥登记到所复制部署已登记的模型；减少时先删除最新的副本及其上游。没有节点能放下时 400 `node_not_ready`（已加的副本保留）。审计日志记录 `deployment.replicas`。

Agent 环境变量：`RST_FABRIC_AGENT_MANAGE=1`、`RST_FABRIC_ALLOWED_IMAGES`、`RST_FABRIC_HF_CACHE`（模型缓存目录，默认 `/var/lib/rst-ai-fabric/hf-cache`）、
`RST_FABRIC_MODEL_DIR`（可选，只读挂载为容器内 `/models`）、`RST_FABRIC_ADVERTISE_HOST`（网关访问该节点用的地址）。
vLLM 端口对网关开放即可；如需防止旁路访问，可在 args 中加 `--api-key` 并在模型上游填写相同的 API Key。

## 模型文件

开启远程管理、`info.model_files` 为 true 的节点（新版 agent；K8s 集群和旧版 agent 不支持）上报模型缓存，并执行网关下发的下载/删除任务。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/nodes/{id}/model-files` | admin → `{supported, cache: {models: CachedModel[], scanned_at} \| null, tasks: ModelFileTask[]}`；`tasks` 为未结束的任务和最近 20 个已结束的，新的在前 |
| POST | `/api/model-files/downloads` | admin；`{node_ids, source?, model, revision?, image?, hf_endpoint?, hf_token?}` → 201 `{tasks, skipped}`；每个节点一个下载任务，已有该模型未结束任务的节点列入 `skipped`（全部如此时 409 `task_active`）；节点不支持 400 `not_managed` / `agent_outdated`；审计 `model_file.download` |
| DELETE | `/api/nodes/{id}/model-files?source=&model=` | admin → 202 `{task}`：排队删除该模型的缓存目录（只由校验后的模型名推出路径）；本节点有运行中的部署使用该模型时 409 `model_in_use`；审计 `model_file.delete` |
| POST | `/api/model-files/tasks/{id}/cancel` | admin → `{task}`；已结束 409 `task_finished`；agent 下次心跳时删除任务容器，已下载的文件保留；审计 `model_file.cancel` |

```ts
type CachedModel = {
  source: "huggingface" | "modelscope"; model: string;
  bytes: number;              // 占用空间
  complete: boolean;          // false = 下载未完成或被中断
  modified_at?: string;
}
type ModelFileTask = {
  id: string; node_id: string; action: "download" | "delete";
  source: "huggingface" | "modelscope"; model: string; revision: string; image: string; hf_endpoint: string;
  state: "queued" | "downloading" | "deleting" | "done" | "failed" | "canceled";
  bytes: number;              // 该模型在缓存中已占用的大小
  message: string;            // 失败时的日志末尾，或排队原因
  created_by: string; created_at: string; updated_at: string; finished_at: string | null;
}  // hf_token 不会返回，任务结束时清除
```

心跳协议（兼容新旧版本）：agent 在 `info.model_files: true` 时随心跳发送 `model_cache`（最近一次扫描，最多 500 个）和 `model_tasks`（各任务的 `{id, state, bytes, message}`）；网关只在 `info.manage` 与 `info.model_files` 都为 true 时在响应中返回 `model_tasks`（未结束的任务，可能为空数组）。agent 删除不在列表中的任务容器；收不到 `model_tasks`（旧网关）时不做任何处理。任务容器名 `rst-fabric-mf-<id>`、标签 `rst-fabric.modeltask`，不会被部署同步当作孤儿容器删除；每个节点同时最多 2 个下载。

---

# 模型自动伸缩

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/models/{id}/benchmarks` | admin → `{items}`，最近 20 次压测，新的在前 |
| POST | `/api/models/{id}/benchmarks` | admin；`{mode, input_tokens, output_tokens, max_concurrency, rates, seconds, max_ttft_ms, min_speed, dataset_id}`，都可省略 → 201 `{benchmark}`；`mode` 默认 `concurrency`（并发逐级加倍，结果在 `best`），`rate` 按 `rates`（每秒请求数，如 `[0.5, 1, 2, 4]`，1–16 级，0.1–1000）逐级以泊松到达发请求，`max_concurrency` 此时是在途请求上限，超出的到达跳过并计入 `skipped`，连续两级未达标即停，结果在 `best_rate`；`dataset_id` 用上传的 ShareGPT 数据集作提示词（此时 `input_tokens` 不用），不存在 400 `dataset_not_found`；同一时间只能有一个，否则 409 `benchmark_running`；没有可用的自建上游 400 `no_upstream` |
| POST | `/api/benchmark-datasets?name=` | admin；请求体是 ShareGPT JSON 文件本身（`Content-Type: application/json`，不超过 20 MB，否则 413 `dataset_too_large`）→ 201 `{dataset: {id, name, prompts, created_at}}`；保留每段对话的第一个提问，按文件顺序最多 1000 条；格式不对或没有提问 400 `invalid_dataset`；没有压测引用的数据集一天后删除；审计 `benchmark.dataset_upload` |
| POST | `/api/benchmarks/{id}/stop` | admin，204；已完成的各级结果保留 |
| GET | `/api/models/{id}/autoscale` | admin → `{config, status, replicas, events, slowest_start_seconds}`；`events` 是审计日志中最近 20 条自动动作，`slowest_start_seconds` 是最近 5 次成功启动的最长用时（0 为还没有） |
| GET | `/api/models/{id}/autoscale/history?page=&page_size=` | admin → `{items: AutoscaleDecision[], total}`，最新在前，保留 90 天 |
| PUT | `/api/models/{id}/autoscale` | admin；部分 `AutoscaleConfig` → 同 GET；审计 `model.autoscale` |
| POST | `/api/models/{id}/autoscale/resume` | admin；把手动启停过的部署交还自动管理，并清除启动失败后的等待；审计 `model.autoscale_resume` |

```ts
type AutoscaleConfig = {
  enabled: boolean;            // 默认 false
  min_replicas: number;        // >= 1，默认 1
  max_replicas: number;        // <= 64，默认取可伸缩的部署数，至少 2
  scale_up_load: number;       // 每副本"运行中 + 排队"的请求数达到该值算压力，默认 16
  scale_up_seconds: number;    // 压力持续多久后扩容，10–3600，默认 60
  scale_down_seconds: number;  // 空闲多久后缩容一个，60–86400，默认 600
  scale_up_queue_ms: number;   // 排队等待达到该值也算压力，100–600000，默认 0（不使用）
  scale_up_ttft_ms: number;    // 流式请求首 Token 时间，同上
  schedule: { days: number[] /* 1 周一 … 7 周日，指开始的那天 */; from: string /* "08:30" */; to: string /* 不晚于 from 表示次日 */;
              min_replicas: number /* 1..max_replicas */ }[];  // 最多 20 个，整体替换，服务器时区
  schedule_lead_minutes: number; // 时段开始前多久启动，0–120，默认 10
}
type AutoscaleDecision = {
  id: number; created_at: string; finished_at: string | null;  // 启动用时 = finished_at - created_at
  deployment_id: string; deployment: string; node: string;
  action: "start" | "stop" | "restore";  // restore：排空中的副本恢复服务
  reason: string;       // load | kv_cache | queue_wait | ttft | below_min | schedule | idle | above_max | drain_timeout | autoscale_off | shared
  value: number | null; limit: number | null;  // 当时的测量值和对应的设定值（毫秒、比例或个数，随 reason）
  outcome: "pending" | "done" | "failed" | "cancelled"; outcome_reason: string; message: string /* Agent 报告的错误 */ }
```

- 排队等待和首 Token 时间取最近一分钟的第 75 百分位，至少 10 个请求才有值，离线批量任务不计；数据只在内存中，网关重启后重新积累。降到设定值的一半以下才会缩容；首 Token 时间只在请求数多于副本数时起作用；副本数达到模型并发上限后不再因此扩容（`concurrency_cap`）。
- `status.note` 说明现在为什么没有扩容：`at_max`、`no_replica`（`status.blocked` 逐个列出原因）、`all_running`、`concurrency_cap`；`status.busy` / `busy_seconds` 是当前达到的扩容条件和已持续的时间。

- `Upstream` 新增只读字段 `auto_state`：`""` 正常参与调度，`starting` / `draining` / `stopped` 表示被自动伸缩暂时移出；与管理员的 `enabled` 无关。
- 自动动作写入审计日志，用户名为 `(autoscale)`，对象是模型，`detail.reason` 为原因：`autoscale.start`、`autoscale.ready`、`autoscale.fail`、`autoscale.drain`、`autoscale.restore`、`autoscale.stop`。
- 告警规则新增 `standby_offline: boolean`（默认 true），`AlertEvent.kind` 新增 `standby_offline`、`standby_online`：主备部署超过 5 分钟没有备用网关在线，以及恢复。从未有过稳定备用网关的部署（如单副本 Helm）不会触发。
- `AlertEvent.kind` 新增 `autoscale_failed`（自动启动失败，每个部署每天最多一次，随"上游节点故障与恢复"规则开关）。

---

# 1.1 增补：LDAP / Active Directory 登录、中英文

## LDAP / AD

企业版功能。没有有效 License 时设置接口返回 403 `license_required`；目录账号中只有管理员能登录（用于更换 License），其他人登录返回 403 `license_required`，也不会自动开通新账号。本地账号不受影响。

域用户在 `POST /api/auth/login` 用用户名/密码登录（与本地账号同一接口）。规则：本地账号（`auth_source=local`）始终校验本地密码；用户名不存在或 `auth_source=ldap` 且已启用 LDAP 时，先以服务账号搜索用户，再用用户 DN 与密码绑定校验（空密码一律拒绝）。首次登录按 `default_role` 自动开通（`auth_source=ldap`，以 objectGUID / entryUUID 关联，用户名可变更）。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/sso/ldap` | admin → `{config: LDAPConfig}`，`bind_password` 显示为 `****` |
| PUT | `/api/sso/ldap` | admin，`LDAPConfig` → 同 GET；回传 `****` 表示保留原密码；审计 `sso.ldap_update` |
| POST | `/api/sso/ldap/test` | admin，`LDAPConfig` + `test_username`（必填）+ `test_password`（可选）→ `{ok: true, user: {dn, username, name, email, groups}, role, password_checked}` 或 `{ok: false, error}` |

```ts
type LDAPConfig = {
  enabled: boolean; url: string /* ldap:// 或 ldaps:// */; start_tls: boolean; insecure_skip_verify: boolean; ca_cert: string;
  bind_dn: string; bind_password: string; base_dn: string;
  user_filter: string /* 含 {username} */; username_attr: string; display_name_attr: string; email_attr: string;
  group_base_dn: string; group_filter: string /* 含 {dn} 或 {username} */;
  allowed_groups: string[]; admin_groups: string[]; default_role: "admin" | "viewer" | "member"; auto_create: boolean }
```

登录新增错误码：`ldap_not_allowed`（403，不在允许的组）、`username_taken`（409，已有同名非目录账号）、`not_provisioned`（403，未开启自动开通）、`ldap_unavailable`（503，目录不可用）。`PATCH /api/users/{id}` 带 `password`、`POST /api/auth/password` 对非本地账号返回 400 `external_account`；非本地账号也不能再用本地密码登录。

## 语言

控制台 API 默认返回中文消息。请求带 Cookie `rst_locale=en`，或（无该 Cookie 时）`Accept-Language: en…`，则 `error.message`、SSO 回跳的 `sso_error`、License 状态 `message`、默认登录按钮名称和用量 CSV 表头返回英文。`error.code` 不受影响，集成方应以 `code` 判断错误类型。告警推送（飞书/企业微信/钉钉/邮件）内容仍为中文。

---

# 1.1 增补：导出、批量操作、详情页、日志保留设置

完整字段与状态码见 OpenAPI（`GET /api/openapi.yaml`），以下为摘要。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/logs/export` | 与 `GET /api/logs` 相同的筛选与租户范围（无分页），CSV，最多最新 10 万条，超出时末行提示；审计 `logs.export` |
| GET | `/api/audit/export` | admin、auditor；与 `GET /api/audit` 相同的筛选，CSV，最多 10 万条；审计 `audit.export` |
| POST | `/api/keys/batch` | `{action: "enable"\|"disable"\|"delete", ids: string[1..500]}` → `{succeeded: string[], failed: [{id, code, error}]}`；规则同单个接口（成员只能操作自己可管理的 Key、不能重新启用） |
| POST | `/api/keys/bulk` | `KeyInput` + `count`（1–500）+ `name_prefix` → `{items: [{key, secret}], error?}`，名称为 `<前缀>-001…`；secret 只返回这一次；审计 `key.bulk_create` |
| POST | `/api/users/batch` | admin；同上格式；不能停用/删除自己，不能停用/删除最后一个管理员；停用会注销会话 |
| GET | `/api/keys/{id}/stats?range=24h\|7d\|30d` | 可见性同 Key 列表 → `{key, totals, series, top_models}` |
| GET | `/api/models/{id}/stats?range=…` | → `{model, totals, series, upstreams, top_keys}`；成员看不到上游信息 |

`GET/PUT /api/settings` 新增 `log_retention_days`（0–3650，0 = 永久）与只读的 `log_retention_from_env`：控制台保存后覆盖环境变量 `RST_FABRIC_LOG_RETENTION_DAYS` 并立即执行一次清理；`GET /api/system` 的 `log_retention_days` 返回生效值。

---

# 审计员与日志转发

## 审计员（`auditor`）

指派这个角色是企业版功能：没有有效 License 时，新建或改为审计员返回 403 `license_required`；已有的审计员保留原有权限。

只读角色，用于等保要求的职责分离。可以查看和导出审计日志、调用日志、用量、项目和 Key 列表；
不能修改任何配置，不能打开留存的对话内容、Key 明文、节点、用户和系统设置（403 `forbidden`）。

- 审计日志的 `detail` 是完整的审查依据，不做删减：模型、设置等变更记录会包含上游地址和改动的配置值，不含密钥
- 调用日志及其导出中 `upstream` 为空，`error` 只有网关自己的错误码（如 `rate_limit_rpm`）；请求到达上游后的错误为 `null`，因为上游返回的原文可能引用提示词或内部地址

自己的密码和两步验证可以修改。API 令牌也可以使用该角色。

单点登录 / 飞书 / LDAP 的 `default_role` 不能是 `auditor`（400 `invalid`），由管理员在用户页逐个指定。

## 日志转发（Syslog / SIEM）

企业版功能。没有有效 License 时接口返回 403 `license_required`，转发暂停；恢复后从停下的位置继续发送。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/siem` | admin → `{config: SIEMConfig, status: {last_success_at, last_error, last_error_at}}` |
| PUT | `/api/siem` | admin，`SIEMConfig` → 同 GET，另有 `previous_target?`；审计 `siem.update` |
| POST | `/api/siem/test` | admin，`SIEMConfig`（可未保存）→ `{ok, error?}`，发送一条 `type: "test"` 的消息 |

```ts
type SIEMConfig = { enabled: boolean; protocol: "udp" | "tcp" | "tls"; address: string /* 主机:端口 */;
  ca_cert: string /* PEM，空 = 系统 CA */; include_calls: boolean }
```

消息格式为 RFC 5424，`APP-NAME` 为 `rst-ai-fabric`，`MSGID` 为 `audit`、`call` 或 `test`；TCP / TLS 使用 RFC 6587 的长度前缀分帧（octet counting）。
正文是一个 JSON 对象（UTF-8，不带 BOM）：

| 类型 | facility / severity | 字段 |
|---|---|---|
| 审计 | 13；`*_failed` 为 warning，其余 notice | `event_id`（`audit-<id>`）、`type`、`time`、`user_id`、`username`、`action`、`target_type`、`target_id`、`ip`、`detail`、`detail_truncated?` |
| 调用 | 16；状态码 ≥ 400 为 warning，其余 info | `event_id`（`call-<id>`）、`type`、`time`、`request_id`、`key_id`、`key_name`、`project_id`、`project_name`、`model`、`upstream`、`stream`、`status_code`、`error_code?`、`prompt_tokens`、`completion_tokens`、`cost`、`latency_ms`、`ttft_ms`、`queue_ms`、`client_ip` |

- 关闭转发或更换目标（协议、地址、CA）时，先把截至这次修改（含 `siem.update`）的审计日志发给原服务器，最多等 5 秒，再切换。
  响应中的 `previous_target: {notified, error?}` 是发送结果；`notified: false` 时修改仍然生效，未送达的审计日志发给新服务器，或在重新启用后发送。UDP 的 `notified: true` 只表示已发出
- 至少送达一次：重启或日志服务器故障后从上次位置继续，可能重复，请按 `event_id` 去重
- 调用日志不含提示词、回复和上游返回的错误原文；`error_code` 只在请求未到达上游时出现
- 单条消息超过 8 KiB（UDP）或 64 KiB（TCP / TLS）时省略 `detail`，并标记 `detail_truncated: true`

# MCP 网关

管理员登记内部的 MCP 服务后，Claude Code、Cursor 等客户端用现有的 API Key 访问 `/mcp/{name}`。完整字段见 OpenAPI。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/mcp/servers` | 管理员和只读账号看到全部；成员只看到自己项目可用且已启用的服务，不含地址和认证信息 |
| POST | `/api/mcp/servers` | admin；`McpServerInput` → `{server}` |
| PATCH | `/api/mcp/servers/{id}` | admin；部分 `McpServerInput` → `{server}` |
| DELETE | `/api/mcp/servers/{id}` | admin；204，调用记录保留 |
| POST | `/api/mcp/servers/{id}/test` | admin；连接并列出全部工具 → `{ok, error?, latency_ms, protocol_version, tools: [{name, description}]}` |
| GET | `/api/mcp/calls?page=&page_size=&server_id=&project_id=&status=&from=&to=` | admin；工具调用记录 → `{items, total}` |
| GET | `/api/mcp/calls/{id}/arguments` | admin；`{arguments, truncated}`，写审计日志 `mcp_call.view_content` |

```ts
type McpServerInput = {
  name: string;                  // /mcp/{name}，小写字母、数字和 -
  description?: string; url: string; enabled?: boolean;
  auth_type?: "none" | "bearer" | "header"; auth_header?: string;
  credential?: string;           // 只写，加密保存；读取时只返回 has_credential。更换主机或认证方式时必须重新填写（400 secret_required）
  project_ids?: string[];        // 可用项目；空 = 任何项目都不能用
  allowed_tools?: string[] | null; // 只限制工具，不限制资源和提示词；null = 全部工具，[] = 不开放任何工具
}
```

**`/mcp/{name}`**：MCP 的 Streamable HTTP 传输（POST / GET / DELETE），支持协议版本 2024-11-05 到 2026-07-28；不支持 stdio 和旧的 HTTP+SSE。

- 鉴权同 `/v1`：Key 状态、到期、IP 白名单、总额度；受 RPM 和并发限制，不计 Token。JSON-RPC 批量请求按条数计 RPM。
- 带 `Origin` 头的请求（来自网页）一律返回 403 `origin_not_allowed`。
- 会话 ID 由网关加密并绑定到创建它的 Key，其他 Key 使用返回 404 `mcp_session_not_found`。网关重启后会话继续有效（加密密钥不可用时失效，客户端会自动重新初始化）。
- GET 监听流不占并发额度，最长 1 小时，每个 Key 最多 200 条；撤销服务权限后，处理该操作的网关立即断开相关的流；Key 停用后约 1 分钟内断开。
- 未开放的工具不出现在 `tools/list` 中，调用时返回 JSON-RPC 错误（`error.data.code = "mcp_tool_not_allowed"`）。`tasks/*` 等未列入的方法返回 `-32601`。
- 屏蔽词和 PII 规则对工具参数生效（`content_blocked` / `pii_blocked`），不检查工具返回的内容。
- 调用者的 Key 不会转发给 MCP 服务；网关不跟随重定向，并从响应中去掉保存的认证信息，以及服务地址参数中的令牌。
- 开启内容安全检查后，2026-07-28 版的 `Mcp-Param-*` 头必须与 `tools/call` 参数中的某个值一致，否则返回 400（JSON-RPC `-32020`）；网关按脱敏后的参数重写这些头再转发。未开启时原样转发，由 MCP 服务校验。
- 调用记录保留期同调用日志；只有开启“对话内容留存”的项目才保存参数（截断到 64KB）。

错误码：`mcp_server_not_found`（404，不存在、已停用或未对该项目开放） `mcp_session_not_found`（404） `origin_not_allowed`（403） `bad_content_type`（406 / 415） `mcp_upstream_auth` `mcp_upstream_unavailable`（502） `mcp_upstream_error`（MCP 服务的 4xx 状态码或 502）。

# 增补：批量任务（OpenAI Batch API）

默认关闭，管理员在控制台“批量任务 → 设置”中开启；未开启时以下 `/v1` 路径返回 404 `endpoint_not_found`。OpenAI 官方 SDK 只需改 `base_url` 和 Key：

```python
f = client.files.create(file=open("in.jsonl", "rb"), purpose="batch")
b = client.batches.create(input_file_id=f.id, endpoint="/v1/chat/completions", completion_window="24h")
# 状态变为 completed 后
client.files.content(client.batches.retrieve(b.id).output_file_id).text
```

接口：`POST/GET /v1/files`、`GET/DELETE /v1/files/{id}`、`GET /v1/files/{id}/content`、`POST/GET /v1/batches`、`GET /v1/batches/{id}`、`POST /v1/batches/{id}/cancel`。可批量调用 `/v1/chat/completions`、`/v1/embeddings`、`/v1/completions`，不支持 `stream`。

- **限制**：单个文件 200 MB、50,000 行，单行 8 MB；每个项目合计 5 GB（含结果）、未结束的任务 20 个；同时上传每个项目 2 个、全网关 8 个，30 秒没有数据的上传会被断开。文件默认保留 30 天，可用 `expires_after` / `output_expires_after` 缩短（最短 1 小时）。
- **可见范围**：文件和任务属于 Key 所在的项目，同项目的 Key 共用（可读、可删、可取消），其他项目返回 404。
- **执行**：每行都以创建任务的 Key 走正常的网关流程，执行时检查模型白名单、预算、余额、总额度和内容安全，照常计量和记日志；Key 被停用或到期后，剩余的行以该错误失败。
- **优先级与限速**：批量请求的优先级最低，并且不会占满模型：模型并发上限的四分之一（至少 1 个）留给在线请求；上限为 1 的模型只在空闲时运行批量请求。Key 的 RPM/TPM/并发上限同样适用，但单独计数，不占用该 Key 在线请求的额度。
- **重试**：模型繁忙、模型服务停机（连接不上）、限速、余额被在途请求暂时占用、请求审核服务不可用时一直等待，直到任务创建 24 小时后过期。模型服务收到请求后返回 502/503/504 或断开连接的，每行最多尝试 8 次（间隔从 15 秒起翻倍，共约半小时），仍失败则写入错误文件；还没运行过的行总是先于重试。其他错误直接写入错误文件。
- **单行时限**：一行最多生成 30 分钟，超时以 `request_timeout` 写入错误文件，不重试。
- **只用指定的模型**：批量请求从不转到备用模型，也不转到长上下文模型；超出上下文的行以模型返回的错误失败，请在文件中直接指定长上下文模型。
- **回复审核**：审核服务不可用且设为拦截时，已生成的回复不会重新生成，该行以 `moderation_unavailable` 失败（已生成的 Token 照常计量）。
- **响应缓存**：批量请求可以命中缓存，但不写入缓存。
- **存储写满**：项目达到 5 GB 时不能新建任务（413 `file_storage_full`）；运行中的任务以 `failed` 结束，`errors` 中的错误码为 `file_storage_full`，已完成的结果保留可下载。
- **结果**：2xx 的行在 `output_file_id`，其余在 `error_file_id`，按输入顺序排列。过期或取消时，已完成的结果保留，未执行的行以 `batch_expired` / `batch_cancelled` 写入错误文件。
- **重启**：已保存结果的行不会重跑；网关异常退出时正在执行的行可能执行两次（并计量两次）。
- **内容存储**：上传的文件（提示词）和结果文件（模型回复）存入数据库，**不受项目 `record_content` 开关影响**；删除文件或文件到期后内容即清除。

文件和批量任务接口本身不计量、不记日志、不占额度，额度用尽后仍可下载结果。专用错误码：400 `invalid_multipart` `missing_file` `empty_file` `too_many_lines` `line_too_long` `invalid_purpose` `invalid_expires_after` `invalid_parameter` `invalid_endpoint` `invalid_completion_window` `invalid_metadata` `file_in_use`（任务未结束，不能删除输入文件） `batch_not_cancellable`；404 `file_not_found` `batch_not_found`；413 `file_too_large` `file_storage_full`；429 `batch_limit_exceeded`。

控制台接口：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/batches?page&page_size&project_id&status` | 成员只看到自己项目的任务 → `{items, total}`，含进度、失败数、Token 和费用、`can_cancel`；运行中的任务另有 `waiting`（停在哪里：`disabled` `window` `model_busy` `key_limit` `model_down` `model_error` `moderation` `retry`）或 `eta_seconds`（按最近的速度估算，未知为 null） |
| GET | `/api/batches/{id}` | 同上，另有完整错误列表、可下载的文件 `files`、到期时间、`can_download` `can_retry` `retried_by` |
| POST | `/api/batches` | admin、项目成员，且能管理所选 Key。multipart：`key_id`、`model`、`system`、`prompt_column`（从 0 起）、`header`，`file` 放在最后 → 201 `{batch, lines, skipped, wide, wide_rows}`；`wide` 是单元格比首行多的行数（多为逗号未加引号，问题可能被截断；多出的内容保留在结果表格中），`wide_rows` 是其中前 5 行的行号；审计 `batch.create` |
| GET | `/api/batches/{id}/download?file=csv\|output\|errors` | 仅 admin 和项目成员；未结束、已删除或已到期返回 404 `batch_files_gone`；`csv` 需要任务的全部文件，其中一个被删除后只能下载其余的 JSONL；审计 `batch.download` |
| POST | `/api/batches/{id}/retry` | `{key_id?}`，把失败和未运行的请求建成新任务（`retry_of` 指向原任务，`custom_id` 不变）→ 201 `{batch}`；409 `batch_not_ended` `batch_already_retried` `batch_files_gone`；审计 `batch.retry` |
| POST | `/api/batches/{id}/cancel` | admin、项目负责人、创建该 Key 的成员；已结束返回 409 `batch_not_cancellable`；审计 `batch.cancel` |
| GET | `/api/batches/settings` | 登录用户 → `{enabled, window_start, window_end, concurrency}` |
| PUT | `/api/batches/settings` | admin；时段为 `HH:MM`（服务器时区，可跨零点，都留空 = 全天），`concurrency` 1–64；审计 `batch.settings` |

- **文件格式**：`.jsonl` 与 `/v1/batches` 相同，接口取自第一行。`.csv` 和 `.txt` 每行一个问题，转换为 `/v1/chat/completions` 请求，`custom_id` 为 `row-行号`（与表格中的行号一致）；自动识别 UTF-8 和 GB18030（中文 Excel 默认），没有问题的行跳过。大小、存储和上传限制与 `/v1/files` 相同，大小按转换后计算（系统提示词会写入每一行）。
- **校验**：有错误时不创建任务。`.jsonl` 的逐行错误在 `error.lines`（错误码 `invalid_batch_lines`，最多 100 条），并且会检查模型是否存在、Key 能否使用。
- **结果 CSV**：编号、原表格的其他列、问题、回答、状态、输入/输出 Token、错误。带 UTF-8 BOM，公式已转义，单元格超过 32,000 字符会截断，完整内容见 JSONL。
- **结束通知**：告警规则 `batch_ended`（默认 false）。任务完成、失败或过期时，每个任务发一条消息到已启用的告警渠道，只含项目名、任务 ID 和条数。`AlertEvent.kind` 为 `batch_ended`。
