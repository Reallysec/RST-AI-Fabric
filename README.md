<p align="center">
  <img src=".github/assets/product-mark.svg" width="88" height="88" alt="RST AI Fabric">
</p>

<h1 align="center">RST AI Fabric</h1>

<p align="center">
  <b>One API for your on-prem GPUs and cloud models.</b><br>
  A self-hosted LLM gateway: OpenAI- and Anthropic-compatible endpoints in front of vLLM and cloud providers,<br>
  with per-project keys, quotas, usage reports, GPU monitoring and an audit trail. Runs offline.
</p>

<p align="center">
  <a href="https://github.com/Reallysec/RST-AI-Fabric/releases"><img src="https://img.shields.io/github/v/release/Reallysec/RST-AI-Fabric?label=release&color=18181b" alt="Latest release"></a>
  <img src="https://img.shields.io/badge/API-OpenAI_%7C_Anthropic-18181b" alt="OpenAI and Anthropic compatible">
  <img src="https://img.shields.io/badge/deploy-Docker-2496ED?logo=docker&logoColor=white" alt="Deploy with Docker">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-52525b" alt="AGPL-3.0"></a>
  <img src="https://img.shields.io/badge/arch-amd64_%7C_arm64-52525b" alt="amd64 and arm64">
  <a href="https://reallysec.com/en/docs/rst-ai-fabric"><img src="https://img.shields.io/badge/docs-reallysec.com-343741" alt="Documentation"></a>
</p>

<p align="center">
  <b>English</b> · <a href="README.zh-CN.md">简体中文</a> · <a href="docs/deploy-guide.md">Deployment guide</a> · <a href="docs/how-it-works.en.md">How it works</a> · <a href="docs/api.md">API</a> · <a href="docs/releases/">Releases</a> · <a href="EDITIONS.md">Editions</a>
</p>

<p align="center">
  <img src=".github/assets/console-tour.en.gif" alt="Console tour: overview, models, API keys, request logs, usage reports and the playground" width="92%">
</p>

## Why RST AI Fabric

- **Existing clients just work.** Chat Completions, Responses, Anthropic Messages, embeddings and rerank on one `/v1` base URL. Point the SDK at the gateway and change nothing else; the gateway translates for Anthropic, Gemini and Azure upstreams.
- **Every team gets its own budget.** Keys belong to projects. Limit models, RPM, TPM, concurrency, daily / monthly / lifetime tokens and output length per key; budgets per project.
- **You can see where every token went.** Request logs, usage reports with CSV export and a value report that compares local inference with cloud prices.
- **Built for private networks.** Offline installer, offline licence activation, PII masking and blocked words before anything reaches a model. Nothing leaves your network unless you add a cloud model.

## Quick start

You need a Linux host (x86_64 or ARM64) with Docker 20.10+ and the Compose plugin, and an inference server the gateway can reach, for example vLLM. The gateway itself needs no GPU and can share a host with one.

```bash
curl -fsSL https://raw.githubusercontent.com/Reallysec/RST-AI-Fabric/main/deploy/get.sh | sudo bash
```

The script downloads the latest offline package for your CPU, checks its release signature, extracts it to `/opt/rst-ai-fabric/` and runs its `install.sh`. To pick a version, put it after `sudo`: `... | sudo RST_FABRIC_VERSION=1.3.0 bash` (an exported variable does not reach the script through `sudo`). The initial admin password is in the log: `cd /opt/rst-ai-fabric/rst-ai-fabric-*/ && docker compose logs rst-ai-fabric | grep password`.

For an offline host, copy the package over and install it by hand:

```bash
curl -fLO https://updates.reallysec.com/releases/rst-ai-fabric/<version>/rst-ai-fabric-<version>-linux-amd64.tar.gz
tar xzf rst-ai-fabric-<version>-linux-amd64.tar.gz
cd rst-ai-fabric-<version>-linux-amd64 && ./install.sh
docker compose logs rst-ai-fabric | grep password     # initial admin password
```

Open `http://<host>:8080` and sign in as `admin`. Change the password and turn on two-factor authentication first.

No licence is needed. To unlock the [enterprise features](EDITIONS.md), install one on the **License** page: paste the licence token (needs outbound `license.reallysec.com:443`), or download a fingerprint request, get a `.lic` file back and upload it for an offline host.

**Add a model**: start vLLM, then add it under **Models** with its URL (`http://<gpu-host>:8000/v1`) and served model name. Create a key under **API Keys** and call the gateway:

```bash
curl http://<host>:8080/v1/chat/completions \
  -H "Authorization: Bearer sk-rst-..." \
  -H "Content-Type: application/json" \
  -d '{"model": "qwen2.5-72b", "messages": [{"role": "user", "content": "Hello"}]}'
```

HTTPS, backups, upgrades, SSO and every setting: [deployment guide](docs/deploy-guide.md) (Chinese).

## Features

Features marked † are part of the Enterprise Edition; everything else is open source. See [Editions](EDITIONS.md).

- **Endpoints**: `/v1/chat/completions`, `/v1/responses`, `/v1/messages`, `/v1/completions`, `/v1/embeddings`, `/v1/rerank`, `/v1/score`, `/v1/models`, with streaming and tool calls; image generation and editing, speech to text and text to speech; batches with `/v1/batches`.
- **MCP gateway**: one place to register MCP servers, with access per project and tool, and a record of calls.
- **Response cache**: turned on per model; a repeated request is answered without using the GPU.
- **Content safety**: keywords, personal-data masking, prompt-injection detection† and an external moderation service†, for requests and replies. Off by default.
- **Upstreams**: vLLM, SGLang and any OpenAI-compatible API (OpenAI, DeepSeek, Qwen, GLM, Volcengine Ark, ...), plus native Azure OpenAI, Anthropic and Gemini.
- **Routing**: aliases, weighted load balancing with health checks, fallback models, long-context routing, priority scheduling.
- **Keys and quotas**: projects and members, key groups and notes, model allowlists, IP allowlists, RPM / TPM / concurrency, token budgets, `max_tokens` caps, prepaid balances†.
- **Visibility**: request logs, usage reports, statements†, value report, audit log, alerts by email, webhook, Feishu, WeCom and DingTalk.
- **GPU nodes**: a small agent reports GPU utilisation, memory, temperature and power, can start and stop vLLM from the console, and scales replicas with load.
- **Operations**: one-click upgrades from the console with signed packages and automatic rollback, active/standby high availability†, a Helm chart, audit log forwarding to syslog / SIEM†, Prometheus metrics, OpenTelemetry traces.
- **Sign-in and branding**: local accounts with TOTP, OIDC, LDAP / Active Directory† and Feishu†; your own name, logo and colours on the console and login page†.

<table>
  <tr>
    <td><img src=".github/assets/keys.en.png" alt="API keys with groups, notes and limits"></td>
    <td><img src=".github/assets/usage.en.png" alt="Usage report and cloud-equivalent savings"></td>
  </tr>
  <tr>
    <td colspan="2"><img src=".github/assets/node.en.png" alt="GPU node detail"></td>
  </tr>
</table>

## Enterprise edition

For organisations that bill teams for usage, sign in through a company directory, or need high availability:

| | Community | Enterprise |
|---|:---:|:---:|
| Every feature above without a † | ✅ | ✅ |
| **Prepaid projects**: balance, recharges and statements | — | ✅ |
| **LDAP / Active Directory** and **Feishu** sign-in | — | ✅ |
| **Prompt-injection detection** and an external moderation service | — | ✅ |
| **Auditor role** and audit log forwarding to syslog / SIEM | — | ✅ |
| **Active/standby high availability** with automatic failover | — | ✅ |
| **Your own** product name, logo and colours | — | ✅ |
| License | AGPL-3.0 | Commercial, no AGPL obligations |

The official package already contains the enterprise modules, locked. An administrator unlocks them on the **License** page: no reinstall, no data migration. High availability is the exception: it needs a second host, an external PostgreSQL and a license that covers both gateways, and moving an existing instance to it takes downtime and a database move ([setup](docs/deploy-guide.md#13-主备高可用), Chinese). [Start a 14-day trial](https://reallysec.com/en/trial?product=rst-ai-fabric) · [Compare the editions](EDITIONS.md)

**Our commitment:** a feature that is already open source does not move to Enterprise, and Community Edition gets no limit on nodes, users or calls. [Full text](EDITIONS.md#our-commitment)

## Architecture and data boundary

<p align="center">
  <img src=".github/assets/arch.en.svg" alt="Architecture" width="80%">
</p>

- Ingress: API callers and the console on port 8080. Put a reverse proxy in front for HTTPS.
- Egress: your model servers; `updates.reallysec.com` once a day for new versions and the model catalog (set `RST_FABRIC_UPDATE_URL=` to turn it off); `license.reallysec.com` only with an online enterprise licence. Neither receives your data.
- Request and response bodies are not stored unless a project turns on content recording. PII masking, when on, runs before a request reaches the model and before content is logged. Two exceptions:
  - Batch jobs (off by default): uploaded files are stored in PostgreSQL as they are, without masking, and results are stored too. Both are kept for 30 days by default.
  - Failed calls: the request log keeps the first 500 characters of the model server's error, which can quote part of the input.
- Configuration, logs and usage stay in the bundled PostgreSQL. Request logs are kept 90 days by default.

## Supported environments

| Component | Supported |
|---|---|
| Gateway host | Linux x86_64 or ARM64 (Kylin, UOS, CentOS, Ubuntu), Docker 20.10+ with Compose |
| Inference | vLLM, SGLang, any OpenAI-compatible server; cloud providers listed above |
| GPU node agent | Linux with NVIDIA drivers (`nvidia-smi`), systemd |

## Development

```bash
docker run -d --name fabric-pg -e POSTGRES_USER=fabric -e POSTGRES_PASSWORD=fabric -e POSTGRES_DB=fabric -p 5432:5432 postgres:17-alpine
RST_FABRIC_ADMIN_PASSWORD=admin123 go run ./cmd/server     # gateway and API on :8080
cd web && pnpm install && pnpm dev                          # console; proxies /api and /v1 to :8080
```

Run `scripts/verify.sh` before sending a change. `deploy/package.sh <version> <amd64|arm64>` builds an offline package.

## Contributing and support

Read [CONTRIBUTING](CONTRIBUTING.md) before sending a pull request. Questions and bugs: [SUPPORT](SUPPORT.md). Security problems: [SECURITY](SECURITY.md), never a public issue.

## Licensing

The code in this repository is open source under the [GNU AGPL-3.0](LICENSE) (AGPL-3.0-only). Reallysec also offers a [commercial licence](LICENSE-COMMERCIAL.md), which covers the Enterprise Edition and lets you use the core without the AGPL's obligations. The official image and offline packages contain the enterprise modules too; they are not open source and stay locked without a licence. Third-party software: [THIRD-PARTY-NOTICES](THIRD-PARTY-NOTICES.md). "RST", "Reallysec" and "斯普朗克" are [trademarks](TRADEMARKS.md).

© Anhui Reallysec Information Technology Ltd.
