<p align="center">
  <img src=".github/assets/product-mark.svg" width="88" height="88" alt="RST AI Fabric">
</p>

<h1 align="center">RST AI Fabric</h1>

<p align="center">
  <b>本地 GPU 和云端模型，一个接口接入。</b><br>
  私有部署的大模型推理网关：在 vLLM 和云端模型前提供 OpenAI / Anthropic 兼容接口，<br>
  按项目管理 Key、额度和用量，监控 GPU 节点，全程留痕。可完全离线运行。
</p>

<p align="center">
  <a href="https://github.com/Reallysec/RST-AI-Fabric/releases"><img src="https://img.shields.io/github/v/release/Reallysec/RST-AI-Fabric?label=release&color=18181b" alt="最新版本"></a>
  <img src="https://img.shields.io/badge/API-OpenAI_%7C_Anthropic-18181b" alt="兼容 OpenAI 与 Anthropic">
  <img src="https://img.shields.io/badge/deploy-Docker-2496ED?logo=docker&logoColor=white" alt="Docker 部署">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-52525b" alt="AGPL-3.0"></a>
  <img src="https://img.shields.io/badge/arch-amd64_%7C_arm64-52525b" alt="amd64 与 arm64">
  <a href="https://reallysec.com/docs/rst-ai-fabric"><img src="https://img.shields.io/badge/docs-reallysec.com-343741" alt="文档"></a>
</p>

<p align="center">
  <a href="README.md">English</a> · <b>简体中文</b> · <a href="docs/deploy-guide.md">部署运维手册</a> · <a href="docs/how-it-works.md">工作原理</a> · <a href="docs/api.md">API</a> · <a href="docs/releases/">版本发布</a> · <a href="EDITIONS.zh-CN.md">版本对比</a>
</p>

<p align="center">
  <img src=".github/assets/console-tour.zh.gif" alt="控制台演示：总览、模型、API Keys、调用日志、用量报表和在线体验" width="92%">
</p>

## 为什么用 RST AI Fabric

- **现有客户端直接用。** Chat Completions、Responses、Anthropic Messages、Embeddings、Rerank 都在同一个 `/v1` 地址下。SDK 只改 base_url，其他不用动；接 Anthropic、Gemini、Azure 上游时由网关转换格式。
- **每个团队有自己的额度。** Key 归属项目，每个 Key 可以限定模型、RPM、TPM、并发、日 / 月 / 总 Token 和单次输出长度；项目可以设预算。
- **每个 Token 花在哪都查得到。** 调用日志、用量报表（可导出 CSV），以及对比云服务价格的价值报告。
- **为内网设计。** 离线安装包、离线激活 License；请求到达模型之前先做敏感信息脱敏和敏感词拦截。不接云端模型，数据就不出内网。

## 快速开始

需要一台 Linux 服务器（x86_64 或 ARM64），装好 Docker 20.10+ 和 Compose 插件，并能访问推理服务（例如 vLLM）。网关本身不需要 GPU，可以和 GPU 服务器装在同一台机器。

```bash
curl -fsSL https://raw.githubusercontent.com/Reallysec/RST-AI-Fabric/main/deploy/get.sh | sudo bash
```

脚本会按 CPU 架构下载最新的离线安装包，校验发布签名，解压到 `/opt/rst-ai-fabric/`，再运行包里的 `install.sh`。要装指定版本，把变量写在 `sudo` 后面：`... | sudo RST_FABRIC_VERSION=1.3.0 bash`（事先 export 的变量经过 `sudo` 会被清掉）。初始管理员密码在日志里：`cd /opt/rst-ai-fabric/rst-ai-fabric-*/ && docker compose logs rst-ai-fabric | grep password`。

服务器不能上网，或访问不了 GitHub 时，手动下载安装包后安装：

```bash
curl -fLO https://updates.reallysec.com/releases/rst-ai-fabric/<版本>/rst-ai-fabric-<版本>-linux-amd64.tar.gz
tar xzf rst-ai-fabric-<版本>-linux-amd64.tar.gz
cd rst-ai-fabric-<版本>-linux-amd64 && ./install.sh
docker compose logs rst-ai-fabric | grep password     # 初始管理员密码
```

浏览器打开 `http://<服务器>:8080`，用 `admin` 登录。先改密码，再开启两步验证。

不需要 License。要解锁[企业版功能](EDITIONS.zh-CN.md)，在 **License** 页粘贴授权码（需要能访问 `license.reallysec.com:443`）；内网环境下载指纹请求文件，换回 `.lic` 文件后上传激活。

**接入模型**：启动 vLLM，在 **模型** 页填上地址（`http://<GPU 服务器>:8000/v1`）和模型名。在 **API Keys** 页创建 Key 后调用：

```bash
curl http://<服务器>:8080/v1/chat/completions \
  -H "Authorization: Bearer sk-rst-..." \
  -H "Content-Type: application/json" \
  -d '{"model": "qwen2.5-72b", "messages": [{"role": "user", "content": "你好"}]}'
```

HTTPS、备份、升级、单点登录和全部配置项：见 [部署运维手册](docs/deploy-guide.md)。

## 功能

标 † 的属于企业版，其余全部开源，见[版本对比](EDITIONS.zh-CN.md)。

- **接口**：`/v1/chat/completions`、`/v1/responses`、`/v1/messages`、`/v1/completions`、`/v1/embeddings`、`/v1/rerank`、`/v1/score`、`/v1/models`，支持流式输出和工具调用；图片生成与编辑、语音转写与合成；`/v1/batches` 批量任务。
- **MCP 网关**：MCP 服务统一登记，按项目和工具授权，保留调用记录。
- **响应缓存**：按模型开启，相同请求直接返回，不占 GPU。
- **内容安全**：敏感词、个人信息脱敏、提示词注入检测†、外部审核服务†，可检查请求和回复，默认关闭。
- **上游**：vLLM、SGLang 和任何 OpenAI 兼容接口（OpenAI、DeepSeek、通义千问、智谱 GLM、火山方舟等），以及原生的 Azure OpenAI、Anthropic、Gemini。
- **路由**：模型别名、带健康检查的加权负载均衡、备用模型、长上下文路由、优先级调度。
- **Key 与额度**：项目和成员、Key 分组与备注、模型白名单、IP 白名单、RPM / TPM / 并发、Token 预算、`max_tokens` 上限、预付余额†。
- **可观测**：调用日志、用量报表、对账单†、价值报告、审计日志，告警支持邮件、Webhook、飞书、企业微信、钉钉。
- **GPU 节点**：轻量 agent 上报 GPU 利用率、显存、温度和功耗，可以在控制台启停 vLLM，并按负载自动伸缩副本。
- **运维**：控制台一键升级（签名安装包，失败自动回滚），主备高可用†，Helm 部署，审计日志转发到 Syslog / SIEM†，Prometheus 指标，OpenTelemetry 链路追踪。
- **登录与品牌**：本地账号加 TOTP 两步验证，OIDC、LDAP / AD†、飞书†登录；控制台和登录页可换成自己的名称、Logo 和配色†。

<table>
  <tr>
    <td><img src=".github/assets/keys.zh.png" alt="API Key 列表：分组、备注与限流"></td>
    <td><img src=".github/assets/usage.zh.png" alt="用量报表与折合云服务节省"></td>
  </tr>
  <tr>
    <td colspan="2"><img src=".github/assets/node.zh.png" alt="GPU 节点详情"></td>
  </tr>
</table>

## 企业版

适合需要按团队结算用量、接入公司目录登录，或要求高可用的组织：

| | 社区版 | 企业版 |
|---|:---:|:---:|
| 上面没有标 † 的全部功能 | ✅ | ✅ |
| **预付项目**：余额、充值和对账单 | — | ✅ |
| **LDAP / AD** 和**飞书**登录 | — | ✅ |
| **提示词注入检测**、外部审核服务 | — | ✅ |
| **审计员角色**，审计日志转发到 Syslog / SIEM | — | ✅ |
| **主备高可用**，自动切换 | — | ✅ |
| 换成**自己的**产品名称、Logo 和配色 | — | ✅ |
| 授权 | AGPL-3.0 | 商业许可，无 AGPL 义务 |

官方安装包里已经带有企业版模块，默认锁定。管理员在 **License** 页激活后即可解锁，不用重装，也不用迁移数据。主备高可用例外，需要第二台主机、外部 PostgreSQL 和覆盖两台网关的 License；已有的单机实例改为主备，要停机并迁移数据库（[部署方法](docs/deploy-guide.md#13-主备高可用)）。[申请 14 天试用](https://reallysec.com/trial?product=rst-ai-fabric) · [版本对比](EDITIONS.zh-CN.md)

**我们的承诺：** 已经开源的功能不会移到企业版，社区版也不会限制节点数、用户数或调用量。[全文](EDITIONS.zh-CN.md#我们的承诺)

## 架构与数据边界

<p align="center">
  <img src=".github/assets/arch.zh.svg" alt="架构" width="80%">
</p>

- 入站：API 调用方和控制台，端口 8080。需要 HTTPS 时在前面加反向代理。
- 出站：你的模型服务；每天访问一次 `updates.reallysec.com`，检查新版本和模型目录（设置 `RST_FABRIC_UPDATE_URL=` 即可关闭）；只有在线激活的企业版 License 才访问 `license.reallysec.com`。两处都不会收到你的数据。
- 默认不保存请求和回复内容，项目开启"记录调用内容"后才保存。开启敏感信息脱敏后，会在请求发给模型之前、内容写入日志之前执行。两个例外：
  - 批量任务（默认关闭）：上传的文件按原文存入 PostgreSQL，不脱敏；结果也会存入。默认都保留 30 天。
  - 失败的调用：调用日志会保留模型服务返回的错误信息的前 500 个字符，其中可能引用部分输入。
- 配置、日志和用量保存在自带的 PostgreSQL 中，调用日志默认保留 90 天。

## 运行环境

| 组件 | 支持 |
|---|---|
| 网关服务器 | Linux x86_64 或 ARM64（麒麟、统信、CentOS、Ubuntu），Docker 20.10+ 与 Compose |
| 推理服务 | vLLM、SGLang、任何 OpenAI 兼容服务，以及上面列出的云端模型 |
| GPU 节点 agent | 装有 NVIDIA 驱动（`nvidia-smi`）和 systemd 的 Linux |

## 开发

```bash
docker run -d --name fabric-pg -e POSTGRES_USER=fabric -e POSTGRES_PASSWORD=fabric -e POSTGRES_DB=fabric -p 5432:5432 postgres:17-alpine
RST_FABRIC_ADMIN_PASSWORD=admin123 go run ./cmd/server     # 网关与 API，:8080
cd web && pnpm install && pnpm dev                          # 控制台，/api 和 /v1 代理到 :8080
```

提交改动前运行 `scripts/verify.sh`。`deploy/package.sh <版本> <amd64|arm64>` 生成离线安装包。

## 贡献与支持

提 PR 前请先看[参与贡献](CONTRIBUTING.md#参与贡献)。问题和缺陷见 [SUPPORT](SUPPORT.md)；安全问题按 [SECURITY](SECURITY.md) 私下报告，不要发公开 issue。

## 许可

本仓库的代码以 [GNU AGPL-3.0](LICENSE)（AGPL-3.0-only）开源。我们同时提供[商业许可](LICENSE-COMMERCIAL.md)，覆盖企业版，并允许在不承担 AGPL 义务的前提下使用核心。官方镜像和离线安装包还带有企业版模块，它们不开源，没有 License 时处于锁定状态。第三方软件见 [THIRD-PARTY-NOTICES](THIRD-PARTY-NOTICES.md)。"RST"、"Reallysec"、"斯普朗克"为[商标](TRADEMARKS.md)。

© 安徽斯普朗克信息技术有限公司
