# What happens to a request in RST AI Fabric

[简体中文](how-it-works.md)

This page is for operations and IT staff. It first explains what the gateway does with one everyday analogy, then walks through the same steps in technical terms with the actual numbers and names. Every number here comes from the current code (`internal/gateway/`, `cmd/agent/`) or the existing docs ([deployment guide](deploy-guide.md), [API](api.md)), both of which are in Chinese.

## In plain words

Think of the gateway as a bank branch. Applications are the customers, and the vLLM servers on your GPU machines are the teller windows.

1. **Card check at the door.** Every application carries a card (an API key). A fake, disabled or expired card, or a customer coming from a place the card does not allow (IP allowlist), is turned away before getting a ticket.
2. **Limits first, paperwork second.** The guard checks how much the card may still use today and this month, how much money is left on a prepaid account, and how many visits it made this minute. If a limit is reached, the guard refuses before accepting a large pile of papers.
3. **Security screening.** Banned words are either refused or blacked out, depending on the setting. Phone numbers, ID card numbers, bank card numbers and email addresses can be masked before the papers go in, or the whole request can be refused.
4. **Which service?** The customer asks for "qwen2.5-72b". The branch checks that the service exists (aliases such as `gpt-4o-mini` work too), that this card may use it, and how much output one visit may take.
5. **Take a ticket.** Each service has a limit on how many customers are served at once. When it is full, customers wait in line, VIPs (high-priority keys) first, for up to 30 seconds.
6. **Pick a window.** The floor manager watches every window: how many customers it is serving, how many are waiting behind, and how much desk space the teller has left (the KV cache). You go to the least busy window. If your papers start the same way as an earlier customer's, you go to that same window when it is not much busier, because that teller already has the file open.
7. **Switch windows on failure.** If a window does not answer, the branch tries another one, up to 3 attempts. If the whole service is down, it can move you to a backup service (fallback model) in a preset order, and papers that are too long go to a window that handles long files.
8. **Translation.** Customers may speak "OpenAI" or "Anthropic", and the windows may speak something else. The branch translates both ways, so customers never change how they talk.
9. **Bookkeeping.** Each visit is charged by actual usage (tokens) times the unit price and written to the ledger. At month end you can see what each department spent, and what the same usage would have cost on a public cloud.

Each GPU server also runs a small helper (the agent) that reports every 15 seconds how busy, how hot and how full each GPU is. When enabled, it can also start and stop vLLM on that server on the branch's instructions.

## The same in technical terms

```
client -> key check -> budgets/balance/rate limits -> read body -> content safety -> model and allowlist -> max_tokens cap
                                                                                                            |
        +---------------------------------------------------------------------------------------------------+
        v
long-context pre-routing -> per-model queue -> pick upstream (load + prefix affinity) -> format conversion -> vLLM / cloud
        ^                                             | failure: next upstream, up to 3 attempts
        +---- fallback / long-context model <---------+
                                                                       response -> metering -> request log
```

### 1. Admission (`gateway.go`: `lookupKey`, `keyDenial`, `handle`)

The order matters: cheap checks come first, and everything that can be rejected without the request body is rejected before it is read.

| Step | What is checked | Response on rejection |
|---|---|---|
| Key | `Authorization: Bearer ...` or `x-api-key`, looked up by SHA-256 hash | 401 `invalid_api_key` (invalid keys are not logged) |
| Key state | Disabled, expired, client IP not allowed, total token quota used | 401 `key_disabled` / `key_expired`, 403 `ip_not_allowed`, 429 `insufficient_quota` |
| Budgets | Daily and monthly token budgets of the key and its project | 429 `budget_exceeded` |
| Prepaid balance | Project balance at or below 0 | 402 `insufficient_balance` |
| Rate limits | Per-key RPM, TPM and max concurrency | 429 `rate_limit_rpm` / `rate_limit_tpm` / `rate_limit_concurrency`, with `Retry-After: 1` |

- Budget counters load from `usage_daily`, add local usage, and re-sync with the database every 60 seconds. The prepaid balance is refreshed from the database every 10 seconds.
- Rate limits are counted in gateway memory per calendar minute. Actual tokens are only known when a request ends, so TPM rejects further requests once the minute's usage has reached the limit.
- Only then is the body read: at most 32 MiB (413 `body_too_large`), and it must be a JSON object (400 `invalid_json`). Any `stream` value other than an explicit `false` is treated as streaming.

### 2. Content safety

- **Blocked words**: with action `block`, a match returns 400 `content_blocked` listing the matched words; with `mask` the words are replaced and the request continues. All user text is scanned (messages, prompts, tool arguments, rerank inputs and so on); `model`, `role`, images and base64 payloads are skipped.
- **Personal information (PII)**: types `phone`, `id_card`, `bank_card`, `email`. Values can be masked (placeholder `[手机号]` or partial `138****5678`) or the request refused (400 `pii_blocked`). With output masking on, what the model returns to the client is masked too, streams included.
- **Prompt injection**: built-in Chinese and English rules check user and tool messages. The action is to log only (`safety_note`) or to return 400 `prompt_injection_blocked`. Only a match in the user's latest turn is refused; matches in earlier messages, tool results and documents are only logged. The rules match phrasings, so they miss some attacks and flag some harmless text.
- **External moderation service**: the text of requests and of non-streamed replies can be judged by an HTTP service the administrator names. A refusal returns 400 `moderation_blocked` / `output_blocked`. The administrator chooses whether an unavailable service lets text through or blocks it (503 `moderation_unavailable`). When it lets text through, repeated failures pause the calls for a few seconds, so requests do not wait. Streamed replies are not sent.
- **Token ids**: a prompt or input given as token ids cannot be checked. The request goes through and `safety_note` records it. While any reply check is on, options that ask for token ids in the reply are dropped.
- **Reply screening**: the same blocked words can be applied to model replies, to mask or to block. In a stream the gateway holds back the few characters that could be the start of a word, so words split across chunks are found. A block ends the stream with `content_filter` (`refusal` for Anthropic), and the tokens already generated are charged.
- If the project keeps conversation content, what is kept is the masked text the model actually received, up to 64 KB each for request and response.

### 3. Model, allowlist and output caps

- The `model` field is matched against model names and aliases; no match returns 404 `model_not_found`.
- An empty model list on the key means any model. Otherwise the requested name or the model's own name must be on the list, or the gateway returns 403 `model_not_allowed`.
- **Per-key output cap** (`MaxTokensCap`): `max_tokens` / `max_completion_tokens` is lowered to the cap, or added when missing. The cap covers the whole request, so `n`, `best_of` or several prompts on `/v1/completions` split it. If the share drops below one token the gateway returns 400 `max_tokens_cap_exceeded`. A model can have its own cap; it applies only to that model, and a fallback model gets the request as sent.
- A model can refuse image or audio input (400 `unsupported_input`).
- **Prepaid reservation**: the gateway holds an estimated cost of (body bytes / 3 input tokens + output limit, 1024 if unset, times the number of completions) at the model's prices. When in-flight requests already hold the remaining balance it returns 402; the actual cost is settled when the request ends. This stops N concurrent requests from all passing a "balance > 0" check and overdrawing together.

### 4. Queueing (`scheduler.go`)

- Each model has a concurrency cap across all its upstreams (0 means unlimited). The deployment guide suggests the sum of the vLLM servers' `--max-num-seqs`.
- When the model is full, requests wait in a priority queue: high, then normal, then low, first come first served within a level.
- The wait is capped by `RST_FABRIC_QUEUE_TIMEOUT`, 30 seconds by default. A timeout returns 429 `model_busy`, after trying a fallback model if one is configured. Queue time is logged as `queue_ms`.
- With priority scheduling enabled on the model, the gateway writes the key's priority into vLLM's `priority` field (high -1, normal 0, low 1; lower runs first), which requires vLLM started with `--scheduling-policy priority`. Otherwise the gateway removes the field, so tenants cannot raise their own priority.

### 5. Choosing an upstream (`balancer.go`, `engine_stats.go`)

A model can have several vLLM servers (upstreams), each with a weight.

- Every 3 seconds the gateway scrapes `/metrics` on each self-hosted upstream (the upstream URL without `/v1`, plus `/metrics`, 2-second timeout) and reads `vllm:num_requests_running`, `vllm:num_requests_waiting` and `vllm:kv_cache_usage_perc`. Cloud upstreams have no such endpoint and are not scraped.
- Load is the gateway's own in-flight count. With stats younger than 10 seconds it becomes `max(in-flight, running) + 2 × waiting`, plus `(usage - 0.8) × 20` when the KV cache is over 80% full (at most +4).
- The upstream with the lowest `(load + 1) / weight` wins.

**Prefix affinity** (`PickAffine`): for chat-style requests with more than one upstream, the gateway hashes the first 2 KB of the system prompt and messages (skipped below 256 bytes) and picks a "home" upstream by rendezvous hashing. The home upstream wins unless its score is more than 2.0 above the least loaded one (`affinitySlack`), so requests that share a prefix reuse vLLM's prefix cache. Adding or removing an upstream only moves the requests that pointed at it.

**Health checks**:

- Every 10 seconds the gateway probes each enabled upstream (models list for OpenAI-compatible and Azure, model metadata for Anthropic and Gemini, a plain connection check for Bedrock, 3-second timeout). Two consecutive connection failures eject it for 30 seconds; a successful probe restores it at once. Only transport errors count, so a 404 does not eject.
- A real request that cannot connect, or gets 502/503/504, ejects that upstream for 30 seconds immediately.
- If every upstream is ejected, the one whose ejection ends soonest is still tried as a last resort.

**Retries**: up to 3 attempts per model, each on an upstream not yet tried. Connection errors and 502/503/504 are retried; a 500 is retried only while another untried upstream is left, since it may be the request's own fault. Once anything has been written to the client (streams included) there is no retry. When all attempts fail the client gets 502 `upstream_unavailable`; addresses and error details go only to the server log.

### 6. Cross-model routing (`routing.go`)

- **Long-context pre-routing**: the gateway estimates tokens without a tokenizer (one per CJK character, one per 4 bytes of other text, 4 per message, tool definitions at JSON size / 4; output is `max_tokens`, or 256 if unset). If the estimate exceeds the model's context window and a long-context model is configured, the request goes straight there. The estimate deliberately errs high.
- **Fallback chain**: on `model_busy`, `upstream_unavailable` or a 5xx left after retries, the next model in the chain is tried. Each model's chain holds at most 5 models, one request tries at most 8 distinct models, and each model only once, so a cycle such as a -> b -> a cannot loop. Candidates the key may not call are skipped.
- **Context-length errors**: when an upstream answers 400/413/422 with a "prompt too long" message (for example vLLM's "maximum context length"), the request is retried on the long-context model, or else on a chain model with a larger context window.
- Fallback only happens before anything is written to the client. Routing decisions are logged in `route_note`, for example `fallback:model_busy from qwen2.5-72b`.

### 7. Format conversion (`adapter/`, `responses.go`)

Clients use one `/v1` base URL: `/v1/chat/completions`, `/v1/responses`, `/v1/messages`, `/v1/completions`, `/v1/embeddings`, `/v1/rerank`, `/v1/score`, `/v1/models`, plus images (`/v1/images/*`), audio (`/v1/audio/*`), video (`/v1/videos`) and batches (`/v1/files`, `/v1/batches`). MCP servers are at `/mcp/{name}`.

| Upstream type | Endpoints it serves | Notes |
|---|---|---|
| OpenAI-compatible (vLLM, SGLang, ...) | All | Anthropic Messages requests are converted to chat completions and back |
| Azure OpenAI | All except rerank, score and videos | `api-key` header, default `api-version=2024-10-21` |
| Anthropic | Chat, messages, responses | Default `anthropic-version: 2023-06-01`; adds `max_tokens: 4096` when an OpenAI client omits it |
| Gemini | Chat, messages, responses | Converted to `generateContent` / `streamGenerateContent` |
| Amazon Bedrock | Chat, messages, responses | Claude models go through `InvokeModel`, whose body is the Messages format, so thinking signatures and prompt caching are kept; other models are converted to `Converse`. The key is a Bedrock API key, or an IAM access key as `access key id:secret access key[:session token]` (the gateway signs with SigV4). Images must be base64 |

- OpenAI chat completions is the hub format: Anthropic and Gemini convert through it in two steps. Responses and stream events are converted back to the client's format, so metering only has to understand OpenAI and Anthropic usage.
- `/v1/responses` is converted to chat completions as soon as the body is read. Content safety, limits, routing and metering then work exactly as for chat, and the answer is converted back into a Response. The gateway keeps no conversation state: `previous_response_id`, `conversation` and `background` return 400 `unsupported_parameter`.
- Upstreams that cannot serve an endpoint are never picked; if none of a model's upstreams can, the gateway returns 400 `unsupported_endpoint`.

### 8. Metering and billing

- **Token counts** come from the upstream's `usage`. For OpenAI-format streams the gateway sets `stream_options.include_usage = true` and reads the final usage chunk; Anthropic streams are read from `message_start` and `message_delta`. Anthropic cache-write and cache-read tokens count as input.
- **Interrupted streams** (client or upstream went away) without usage: output is estimated from the number of chunks received (vLLM sends about one token per chunk), input from body bytes / 3 (conservative for Chinese).
- **Cost** = (input tokens × input price + output tokens × output price) / 1,000,000. Prices are set per model, per million tokens.
- **Request log**: one row per request, rejected ones included (except invalid keys), with model, upstream, status, tokens, cost, latency, time to first token (TTFT), queue time and error. Logs are written in the background every second or every 500 rows and added to the daily rollup `usage_daily`. The in-memory buffer holds 10,000 rows; when it is full, logs are dropped with a warning rather than blocking traffic.
- **Usage report**: totals by project, key, model or day, exportable as CSV for internal chargeback.
- **Value report** (`internal/api/value.go`): each model can carry a reference price (a public cloud price, used only for this report). Equivalent cost = usage × reference price. Operating cost = the monthly fixed cost from settings, prorated per day from the first day with usage up to today. Net savings = equivalent cost - operating cost. Operating cost covers the whole installation, so it is shown only when viewing all projects without a project filter.

### 9. GPU nodes (`cmd/agent`, deployment guide sections 4.3 and 4.4)

- The agent runs on each GPU server and sends `POST /api/agent/heartbeat` with its node token every 15 seconds (the gateway can change the interval in its reply).
- GPU data comes from `nvidia-smi`: utilisation, memory, temperature and power per GPU, plus extended fields such as power limit, fan, ECC errors, clocks and PCIe link. Utilisation is sampled every 2 seconds and the last minute's mean is reported alongside, because inference load is bursty and a single reading jumps between 0 and 100. Host data includes memory, load, disks, kernel and CUDA version. `rst-ai-fabric-agent -once` prints one collection for troubleshooting.
- **Remote vLLM deployment**: with `RST_FABRIC_AGENT_MANAGE=1`, the agent takes the desired deployments from each heartbeat reply and starts or stops vLLM containers locally with Docker. The agent connects to the gateway, so the gateway never needs to reach the node. Only images in `RST_FABRIC_ALLOWED_IMAGES` run (default `vllm/vllm-openai`), and arguments entered in the console go to vLLM only, never to Docker. A container counts as running when vLLM's `/health` answers. "Register as model upstream" then adds `http://<advertise_host or agent IP>:<port>/v1` to a model, and it joins the load balancing in section 5.

## Related docs

- [Deployment guide](deploy-guide.md) (Chinese): installation, connecting vLLM, GPU nodes, environment variables
- [API](api.md) (Chinese): console API and gateway error codes
