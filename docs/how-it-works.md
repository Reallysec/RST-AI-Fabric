# 一个请求在 RST AI Fabric 里经历了什么

[English](how-it-works.en.md)

本文写给运维和 IT 人员：先用一个生活中的比方讲清楚网关做了什么，再用技术语言把同样的过程讲一遍，附上具体的数字和名称。文中的数字都来自当前代码（`internal/gateway/`、`cmd/agent/`）和已有文档（[部署运维手册](deploy-guide.md)、[API](api.md)）。

## 用大白话讲

把网关想成一家银行网点，应用程序是来办业务的客户，GPU 服务器上的 vLLM 是柜台窗口。

1. **门口验卡。** 每个应用拿着一张卡（API Key）。卡是假的、停用了、过期了，或者人不在允许的地点（IP 白名单），门卫直接请回，连排号都不给。
2. **先查额度，再收材料。** 门卫看一眼这张卡今天、本月还能用多少，预付费的账户还剩多少钱，这一分钟办了几笔。超了就不收材料，免得白白搬一大摞文件进来。
3. **安检。** 材料里有禁用词，按设置要么退回，要么涂黑；手机号、身份证号、银行卡号、邮箱可以打码后再往里送，也可以整单退回。
4. **确认要办的业务。** 客户说"我要办 qwen2.5-72b"，网点查这项业务是否存在，别名也认（比如应用里写的是 `gpt-4o-mini`）；再看这张卡有没有权限办它，单次最多能拿多少输出。
5. **取号排队。** 每项业务同时办理的人数有上限。满了就排队，VIP（高优先级的 Key）排在前面，最多等 30 秒。
6. **分配窗口。** 大堂经理盯着每个窗口：正在办几个、后面排了几个、柜员桌上还有多少空间（KV Cache）。他把你分到最空的窗口；如果你的材料开头和刚才某位客户一样，就尽量让你去同一个窗口，那位柜员手边已经摊着这份材料，办得更快。
7. **窗口出问题就换。** 窗口没人应答，换一个窗口重试，最多试 3 次；整项业务都办不了，可以按事先设好的顺序转到备用业务（降级模型），材料太长的转到能处理长材料的窗口。
8. **翻译。** 客户说的是 OpenAI 的"话"还是 Anthropic 的"话"，窗口懂的是哪种，网点在中间翻译，客户不用改说法。
9. **记账。** 办完按实际用量（Token 数）乘以单价记一笔，写进流水。月底可以看每个部门花了多少，也能算出"如果这些量都去公有云买，要花多少钱"。

另外，每台 GPU 服务器上有个小助手（agent），每 15 秒向网点报告一次显卡忙不忙、多热、显存用了多少；开启后还能按网点的指令在这台服务器上启停 vLLM。

## 同样的过程，用技术语言讲

```
客户端 ──> 验 Key ──> 预算/余额/限流 ──> 读请求体 ──> 内容安全 ──> 模型与权限 ──> max_tokens 上限
                                                                                  │
            ┌─────────────────────────────────────────────────────────────────────┘
            v
   长上下文预路由 ──> 模型并发队列 ──> 选上游(负载+前缀亲和) ──> 格式转换 ──> vLLM / 云端
            ^                                    │ 失败: 换上游重试, 最多 3 次
            └──── 降级模型 / 长上下文模型 <───────┘
                                                                     响应 ──> 计量 ──> 日志
```

### 1. 进门检查（`gateway.go` 的 `lookupKey`、`keyDenial`、`handle`）

顺序很重要：越便宜的检查越靠前，读请求体之前能拒的都先拒掉。

| 步骤 | 检查内容 | 拒绝时的返回 |
|---|---|---|
| 取 Key | `Authorization: Bearer ...` 或 `x-api-key`，按 SHA-256 哈希查库 | 401 `invalid_api_key`（无效 Key 不记日志） |
| Key 状态 | 停用、过期、IP 不在白名单、总额度用完 | 401 `key_disabled` / `key_expired`，403 `ip_not_allowed`，429 `insufficient_quota` |
| 预算 | Key 和项目的日/月 Token 预算 | 429 `budget_exceeded` |
| 预付费余额（企业版，需要有效 License） | 项目余额 ≤ 0 | 402 `insufficient_balance` |
| 限流 | 每个 Key 的 RPM、TPM、最大并发 | 429 `rate_limit_rpm` / `rate_limit_tpm` / `rate_limit_concurrency`，带 `Retry-After: 1` |

- 预算计数从 `usage_daily` 加载，每 60 秒与数据库对齐一次，期间叠加本机的用量；预付费余额每 10 秒从数据库刷新。
- 限流在网关进程内存里按自然分钟计数。TPM 在请求结束后才知道实际 Token 数，所以是"本分钟已用 ≥ 上限后拒绝后续请求"。
- 以上都通过后才读请求体：上限 32 MiB（超出 413 `body_too_large`），必须是 JSON 对象（否则 400 `invalid_json`）。`stream` 只要不是显式的 `false` 都按流式处理。

### 2. 内容安全

- **敏感词**：动作是 `block` 时命中即返回 400 `content_blocked` 并列出命中的词；`mask` 时替换后继续。扫描范围是所有用户文本（消息、prompt、工具参数、rerank 输入等），跳过 `model`、`role`、图片和 base64 数据。
- **个人信息（PII）**：类型有 `phone`、`id_card`、`bank_card`、`email`。可以打码（占位符 `[手机号]` 或部分打码 `138****5678`），也可以直接拒绝（400 `pii_blocked`）。开启"输出打码"后，模型返回给客户端的内容（含流式）也会打码。
- **提示词注入**：内置中英文规则检查用户消息和工具消息，动作是只记日志（`safety_note`）或返回 400 `prompt_injection_blocked`。只有用户最新一轮输入命中才会拦截，历史消息、工具结果和文档中命中只记日志。规则靠句式匹配，会漏判也会误判。
- **外部审核服务**：可以把请求和非流式回复的文本交给管理员指定的 HTTP 服务判断，不通过返回 400 `moderation_blocked` / `output_blocked`；服务不可用时放行还是拦截（503 `moderation_unavailable`）由管理员选择。选择放行时，服务连续失败会短暂停止调用，请求不必等待。流式回复不送审。
- **Token ID**：以 Token ID 传入的 prompt / input 无法检查。请求照常处理，并记入 `safety_note`；开启任一回复检查后，要求返回 Token ID 的参数会被去掉。
- **回复检查**：同一份敏感词表可以用于模型回复，打码或拦截。流式回复会暂存可能是敏感词开头的几个字，所以拆在两个分片里的词也能识别；拦截时以 `content_filter`（Anthropic 为 `refusal`）结束流，已生成的 Token 照常计费。
- 如果项目开启了对话内容留存，留存的是打码之后、模型实际收到的内容，请求和响应各最多 64 KB。

### 3. 模型、权限和输出上限

- 按请求里的 `model` 查模型，名称和别名都能匹配，找不到返回 404 `model_not_found`。
- Key 的允许模型列表为空表示不限；不为空时请求的名称或模型本名在列表里才放行，否则 403 `model_not_allowed`。
- **Key 的单次输出上限**（`MaxTokensCap`）：把 `max_tokens` / `max_completion_tokens` 压到上限以内，没写就补上。上限按整个请求算，`n`、`best_of` 或 `/v1/completions` 的多个 prompt 会平分它；平分后不足 1 个 Token 返回 400 `max_tokens_cap_exceeded`。模型也可以有自己的上限，只作用于该模型，降级到别的模型时按原请求发送。
- 模型还可以拒绝图片或音频输入（400 `unsupported_input`）。
- **预付费预留**：按"请求字节数 ÷ 3 作为输入 Token + 输出上限（未设置按 1024）× 条数"乘以单价预留金额，被在途请求占满时返回 402，结束后按实际用量结算。这样 N 个并发请求不会同时通过"余额 > 0"的检查而一起透支。

### 4. 排队（`scheduler.go`）

- 每个模型有一个并发上限（所有上游合计，0 表示不限），部署手册建议设为各 vLLM `--max-num-seqs` 之和。
- 满了进入优先级队列：高 > 中 > 低，同级先到先得。
- 最长等待由 `RST_FABRIC_QUEUE_TIMEOUT` 设定，默认 30 秒，超时返回 429 `model_busy`（有降级模型时先尝试降级）。排队时间记在日志的 `queue_ms`。
- 模型开启"优先级调度"时，网关把 Key 优先级写进 vLLM 的 `priority` 字段（高 -1、中 0、低 1，数值小的先跑），需要 vLLM 以 `--scheduling-policy priority` 启动；未开启时网关删除该字段，租户不能自行提权。

### 5. 选上游（`balancer.go`、`engine_stats.go`）

同一个模型可以挂多台 vLLM（上游），每台有权重。

- 网关每 3 秒抓一次各自建上游的 `/metrics`（上游地址去掉 `/v1` 再加 `/metrics`，超时 2 秒），读取 `vllm:num_requests_running`、`vllm:num_requests_waiting` 和 `vllm:kv_cache_usage_perc`。云端上游没有这个接口，不抓。
- 负载分 = 网关在途数；有 10 秒内的新鲜指标时改为 `max(在途, running) + 2 × waiting`，KV Cache 超过 80% 再加 `(占用 - 0.8) × 20`（满时最多 +4）。
- 选分数 `(负载 + 1) / 权重` 最低的上游。

**前缀亲和**（`PickAffine`）：对话类请求且上游多于 1 台时，网关对系统提示词和消息的前 2 KB 做哈希（不足 256 字节的不做），用 rendezvous 哈希选一台"固定"的上游。只要它的分数不比最空闲的那台高出 2.0 以上（`affinitySlack`），就发给它，这样相同前缀的请求能复用 vLLM 的前缀缓存（prefix cache）。增减上游时只有指向那台的请求会换位置。

**健康检查**：

- 每 10 秒探测一次所有启用的上游（OpenAI 兼容和 Azure 请求模型列表，Anthropic 和 Gemini 请求模型元数据，Bedrock 只看能否连通，超时 3 秒）。连续 2 次连不上就摘除 30 秒；一旦探测成功立即恢复。只有连接错误算失败，返回 404 之类不会摘除。
- 真实请求连不上或返回 502/503/504，立即摘除该上游 30 秒。
- 全部上游都被摘除时，仍会去试摘除最快结束的那台，作为最后手段。

**重试**：一个模型内最多尝试 3 次，每次换一台没试过的上游。连接失败和 502/503/504 会重试；500 只有在还有没试过的上游时才重试，因为它可能是请求本身的问题。一旦开始向客户端写响应（包括流式），就不再重试。全部失败返回 502 `upstream_unavailable`，具体地址和错误只写服务端日志。

### 6. 跨模型路由（`routing.go`）

- **长上下文预路由**：网关不用分词器估算 Token（中日韩字符每字 1 个，其他文本每 4 字节 1 个，每条消息加 4 个，工具定义按 JSON 大小 ÷ 4；输出按 `max_tokens`，未设置按 256）。估算值超过模型的上下文窗口且配置了长上下文模型时，直接发往长上下文模型。估算故意偏高。
- **降级链**：遇到 `model_busy`、`upstream_unavailable` 或重试后仍是 5xx，按降级链换下一个模型。每个模型的降级链最多 5 个，单个请求最多尝试 8 个不同模型，同一模型只试一次，所以 a → b → a 这种环不会死循环。Key 无权调用的候选会跳过。
- **上下文超长**：上游返回 400/413/422 且错误信息表明提示词太长（例如 vLLM 的 "maximum context length"），改发长上下文模型，没有就找降级链中上下文窗口更大的模型。
- 降级只发生在尚未向客户端写任何内容之前。发生过的路由记在日志的 `route_note` 里，例如 `fallback:model_busy from qwen2.5-72b`。

### 7. 格式转换（`adapter/`、`responses.go`）

客户端统一用一个 `/v1` 地址：`/v1/chat/completions`、`/v1/responses`、`/v1/messages`、`/v1/completions`、`/v1/embeddings`、`/v1/rerank`、`/v1/score`、`/v1/models`，以及图片（`/v1/images/*`）、语音（`/v1/audio/*`）、视频（`/v1/videos`）和批量任务（`/v1/files`、`/v1/batches`）。MCP 服务走 `/mcp/{名称}`。

| 上游类型 | 能处理的接口 | 说明 |
|---|---|---|
| OpenAI 兼容（vLLM、SGLang 等） | 全部 | Anthropic Messages 请求转成 chat completions 再转回 |
| Azure OpenAI | 除 rerank、score、videos 外 | `api-key` 头，默认 `api-version=2024-10-21` |
| Anthropic | chat、messages、responses | 默认 `anthropic-version: 2023-06-01`；OpenAI 客户端没写 `max_tokens` 时补 4096 |
| Gemini | chat、messages、responses | 转成 `generateContent` / `streamGenerateContent` |
| Amazon Bedrock | chat、messages、responses | Claude 模型用 `InvokeModel`，请求体就是 Messages 格式，思考签名和提示缓存原样保留；其他模型转成 `Converse`。密钥可以是 Bedrock API Key，或 IAM 访问密钥 `访问密钥 ID:私有访问密钥[:会话令牌]`（网关做 SigV4 签名）。图片只接受 base64 |

- OpenAI chat completions 是中转格式，Anthropic 与 Gemini 之间经过它转两步。响应和流式事件都转回客户端的格式，所以下游的计量只需要认识 OpenAI 和 Anthropic 两种用量格式。
- `/v1/responses` 在读入请求体后立刻转成 chat completions，之后的内容安全、限额、路由、计量都和 chat 一样，返回时再转成 Responses 格式。网关不保存会话，`previous_response_id`、`conversation`、`background` 返回 400 `unsupported_parameter`。
- 上游不支持某个接口时不会被选中；一个模型的所有上游都不支持时返回 400 `unsupported_endpoint`。

### 8. 计量和计费

- **Token 来源**：上游响应里的 `usage`。OpenAI 格式的流式请求，网关自动加上 `stream_options.include_usage = true`，从最后一个用量分片读取；Anthropic 流从 `message_start` 和 `message_delta` 读取。Anthropic 的缓存写入和缓存读取 Token 计入输入。
- **流被中断**（客户端断开或上游中断）拿不到用量时：输出按收到的分片数估算（vLLM 约每个分片 1 个 Token），输入按请求字节数 ÷ 3 估算（对中文偏保守）。
- **费用** = (输入 Token × 输入单价 + 输出 Token × 输出单价) ÷ 1,000,000，单价在模型上设置，单位是元/百万 Token。
- **请求日志**：每个请求一条，包括被拒绝的请求（无效 Key 除外），字段有模型、上游、状态码、Token、费用、总耗时、首 Token 时间（TTFT）、排队时间、错误。日志在后台每 1 秒或每 500 条批量写库，同时累加到按天汇总的 `usage_daily`；内存缓冲 10000 条，写满时丢弃并告警，不阻塞业务流量。
- **用量报表**：按项目、Key、模型、日期汇总，可导出 CSV 做内部结算。
- **价值报告**（`internal/api/value.go`）：每个模型可以设一个参考价（公有云价格，只用于报表）。等效成本 = 用量 × 参考价；运营成本 = 设置里的每月固定成本按天折算（从第一天有用量起，到今天为止）；净节省 = 等效成本 - 运营成本。运营成本是全局的，只在查看全部项目且不按项目筛选时显示。

### 9. GPU 节点（`cmd/agent`，部署手册 4.3、4.4 节）

- agent 装在每台 GPU 服务器上，用节点令牌每 15 秒向网关 `POST /api/agent/heartbeat`（网关可在响应里调整间隔）。
- 上报内容来自 `nvidia-smi`：每块卡的利用率、显存、温度、功耗，以及功耗上限、风扇、ECC 错误、时钟、PCIe 等扩展字段；利用率每 2 秒采样一次，另报最近 1 分钟的平均值，因为推理负载是突发的，单次读数会在 0 和 100 之间跳。主机部分有内存、负载、磁盘、内核、CUDA 版本等。排查时用 `rst-ai-fabric-agent -once` 打印一次采集结果。
- **远程部署 vLLM**：agent 设置 `RST_FABRIC_AGENT_MANAGE=1` 后，在每次心跳的响应里取回期望的部署清单，在本机用 Docker 启停 vLLM 容器。连接方向是 agent 主动连网关，网关不需要能访问节点。只运行 `RST_FABRIC_ALLOWED_IMAGES` 中的镜像（默认 `vllm/vllm-openai`），控制台填写的参数只传给 vLLM，加不了 Docker 参数。vLLM 的 `/health` 正常即为"运行中"，点"登记为模型上游"后地址为 `http://<advertise_host 或 agent IP>:<端口>/v1`，从此参与上面第 5 节的负载均衡。

## 相关文档

- [部署运维手册](deploy-guide.md)：安装、接入 vLLM、GPU 节点、环境变量
- [API](api.md)：控制台 API 和网关错误码
