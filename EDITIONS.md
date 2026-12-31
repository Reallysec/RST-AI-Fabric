# RST AI Fabric Editions

[中文](./EDITIONS.zh-CN.md)

RST AI Fabric is open core. **Community Edition** is the open-source core: licensed under the AGPL-3.0, free,
self-hosted, with no limit on GPU nodes, users or calls. **Enterprise Edition** adds commercial features on the same
core.

The official image serves both editions, and the license decides which one you run. Upgrading means installing a
license, not migrating data or swapping images. High availability is the exception:
it needs a second host, an external PostgreSQL and a license that covers both gateways.

| | **Community** | **Enterprise** |
|---|:---:|:---:|
| Price | Free | Quote |
| GPU nodes, models, users, calls | Unlimited | Unlimited in the software; inference nodes as agreed in your order |
| License | [AGPL-3.0](./LICENSE) | [Commercial](./LICENSE-COMMERCIAL.md) |
| Support | Community | Priority, as agreed in your order |

● included · ○ not included

| Gateway | Community | Enterprise |
|---|:--:|:--:|
| OpenAI- and Anthropic-compatible `/v1` endpoints, streaming, tool calls, images, audio, batches | ● | ● |
| vLLM, SGLang and any OpenAI-compatible server; native Azure OpenAI, Anthropic, Gemini and Amazon Bedrock | ● | ● |
| Aliases, weighted load balancing, health checks, fallback and long-context models, priority queue, response cache | ● | ● |
| MCP gateway with access per project and tool | ● | ● |

| Keys, quotas and cost | Community | Enterprise |
|---|:--:|:--:|
| Projects and members, model and IP allowlists, RPM / TPM / concurrency, daily / monthly / lifetime token budgets | ● | ● |
| Usage reports with CSV export, value report | ● | ● |
| Prepaid projects: balance, recharges, refusing calls when the balance is used up, statements | ○ | ● |

| GPU and deployment | Community | Enterprise |
|---|:--:|:--:|
| GPU node agent and monitoring, starting and stopping models from the console, replicas, autoscaling | ● | ● |
| Model files, offline transfer, LoRA, MIG, benchmarks | ● | ● |
| AMD GPUs and deploying models to Kubernetes (both preview) | ● | ● |

| Sign-in and content safety | Community | Enterprise |
|---|:--:|:--:|
| Local accounts, TOTP two-factor authentication, OIDC with group mapping, encrypted API keys | ● | ● |
| LDAP / Active Directory and Feishu sign-in | ○ | ● |
| Blocked words and personal-data masking, for requests and replies | ● | ● |
| Prompt-injection detection and an external moderation service | ○ | ● |

| Operations and audit | Community | Enterprise |
|---|:--:|:--:|
| Audit log with search and CSV export, request logs | ● | ● |
| Auditor role, forwarding the audit log to syslog / SIEM | ○ | ● |
| Alerts by email, webhook, Feishu, WeCom and DingTalk; Prometheus metrics; OpenTelemetry traces | ● | ● |
| Offline package, one-click upgrade with rollback, Helm chart | ● | ● |
| Active/standby high availability with automatic failover | ○ | ● |
| Your own product name, logo and colours | ○ | ● |

## Our commitment

1. **A feature that is already open source does not move to Enterprise.**
2. **Community Edition gets no limit on nodes, users or calls, and no mandatory registration or online activation.**
3. **Your data is yours.** Both editions use the same database schema. When a license ends, nothing is deleted.

New features may ship in Enterprise only. If a capability has to go for security reasons or because an upstream service
shuts down, it goes from both editions. This is a statement of product policy; it amends neither license and is not a
warranty.

## FAQ

**Is everything in the official image open source?**
No. It also contains the enterprise modules, which stay locked without a license and are covered by the
[commercial license](./LICENSE-COMMERCIAL.md). To run open-source code only, build this repository; you get the same
features as the official image without a license. Builds of your own are not signed by us, so one-click upgrade and
automatic agent updates offer official releases only.

**What happens when a license expires?**
The gateway keeps serving and works like Community Edition. Settings and records stay in the database.

- LDAP and Feishu sign-in stop for ordinary accounts; administrators from either can still sign in, and so can local accounts.
- Calls of prepaid projects are no longer refused when the balance is used up. Usage is still deducted.
- The standby gateway does not take over when the active one fails. Stopping, restarting and switching over by hand work.
- Injection and moderation rules already in use keep working, and can only be turned off.
- Log forwarding stops and the original product name and logo are shown.

With an online license, the gateway may be out of contact with the license service for up to three days first.

**Can I move from Community to Enterprise without downtime?**
On the official image, yes: install the license on the License page. An instance built from source first switches to the
official image of the same version, with the same database. Moving a single gateway to active/standby high
availability does take downtime, because the database moves to an external PostgreSQL: see section 13 of the
[deployment guide](docs/deploy-guide.md#13-主备高可用) (Chinese).

**Does it run without internet access?**
Yes. Without a license the gateway's only request of its own is the daily check for new versions and the model catalog at
`updates.reallysec.com`; set `RST_FABRIC_UPDATE_URL=` to turn it off. Enterprise licenses can be activated offline.

Orders and questions: [info@reallysec.com](mailto:info@reallysec.com).
