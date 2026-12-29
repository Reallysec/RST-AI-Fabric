// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"net/http"
	"regexp"
	"sort"
	"strings"
)

// The console API answers in Chinese; English consoles get messages
// translated here. The console sends Accept-Language and an rst_locale
// cookie (the cookie also covers full-page navigations such as SSO
// redirects). API clients that send Accept-Language: en get English too.

// WithLang marks /api/ responses with the caller's language so writeError
// and ssoFail can translate. Other paths (gateway, SPA) pass through
// untouched, so streaming responses keep their http.Flusher.
func WithLang(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && wantsEnglish(r) {
			w = &langWriter{ResponseWriter: w}
		}
		next.ServeHTTP(w, r)
	})
}

type langWriter struct{ http.ResponseWriter }

func (l *langWriter) Unwrap() http.ResponseWriter { return l.ResponseWriter }

func wantsEnglish(r *http.Request) bool {
	if c, err := r.Cookie("rst_locale"); err == nil {
		return c.Value == "en"
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Accept-Language"))), "en")
}

func isEnglish(w http.ResponseWriter) bool {
	_, ok := w.(*langWriter)
	return ok
}

// localize returns msg in the response's language.
func localize(w http.ResponseWriter, msg string) string {
	if !isEnglish(w) {
		return msg
	}
	return translate(msg)
}

func translate(msg string) string {
	for _, p := range patterns {
		if p.re.MatchString(msg) {
			msg = p.re.ReplaceAllString(msg, p.en)
		}
	}
	return replacer.Replace(msg)
}

// patterns cover messages built with fmt verbs.
var patterns = []struct {
	re *regexp.Regexp
	en string
}{
	{regexp.MustCompile(`第 (\d+) 个上游地址必须是 http\(s\) URL，例如 `), "Upstream #$1 must be an http(s) URL, e.g. "},
	{regexp.MustCompile(`^第 (\d+) 行：`), "Line $1: "}, // batch_console.go
	{regexp.MustCompile(`第 (\d+) 个上游权重需在 1–100 之间`), "Upstream #$1 weight must be between 1 and 100"},
	{regexp.MustCompile(`第 (\d+) 个上游地址已更改，请重新输入 API Key`), "Upstream #$1 has a new address; enter its API key again"},
	{regexp.MustCompile(`第 (\d+) 个上游缺少模型名（vLLM served-model-name）`), "Upstream #$1 is missing its model name (vLLM served-model-name)"},
	{regexp.MustCompile(`第 (\d+) 个上游使用 IAM 访问密钥时，地址必须包含区域，例如 `), "Upstream #$1 uses an IAM access key, so its URL must contain the region, e.g. "},
	{regexp.MustCompile(`第 (\d+) 个上游的接入类型无效，可选 `), "Upstream #$1 has an invalid provider; valid values: "},
	{regexp.MustCompile(`名称或别名 ("[^"]*") 已被其他模型使用`), "Name or alias $1 is already used by another model"},
	{regexp.MustCompile(`降级模型 ("[^"]*") 不存在`), "Fallback model $1 does not exist"},
	{regexp.MustCompile(`超长转向模型 ("[^"]*") 不存在`), "Long-context model $1 does not exist"},
	{regexp.MustCompile(`缓存有效期需在 (\d+)–(\d+) 秒之间`), "Cache lifetime must be between $1 and $2 seconds"},
	{regexp.MustCompile(`第 (\d+) 个模型的字段缺失、重复或超出范围：`), "Model #$1 has a missing, duplicate or out-of-range field: "},
	{regexp.MustCompile(`LoRA 适配器 (\S+) 正作为模型 (.+) 的上游，请先在该模型中移除`), "LoRA adapter $1 is an upstream of model $2; remove it from that model first"},
	{regexp.MustCompile(`LoRA 适配器最多 (\d+) 个`), "At most $1 LoRA adapters"},
	{regexp.MustCompile(`一次最多导入 (\d+) 个部署`), "At most $1 deployments can be imported at once"},
	{regexp.MustCompile(`降级模型最多 (\d+) 个`), "At most $1 fallback models"},
	{regexp.MustCompile(`超过 (\d+) 天未能连接授权服务器`), "Could not reach the license server for more than $1 days"},
	{regexp.MustCompile(`上游返回 (\d+)`), "Upstream returned $1"},
	{regexp.MustCompile(`敏感词最多 (\d+) 个`), "At most $1 sensitive words"},
	{regexp.MustCompile(`一次需选择 1–(\d+) 项`), "Select 1–$1 items at a time"},
	{regexp.MustCompile(`数量需在 1–(\d+) 之间`), "Count must be between 1 and $1"},
	{regexp.MustCompile(`^action 只能是 ([a-z_]+)、([a-z_]+)、([a-z_]+)$`), "action must be one of: $1, $2, $3"},
	{regexp.MustCompile(`^action 只能是 ([a-z_]+)、([a-z_]+)$`), "action must be one of: $1, $2"},
	{regexp.MustCompile(`不能调高或取消(.+?)（只能调低）`), "$1 cannot be raised or removed (can only be lowered)"},
}

// fragments maps Chinese message text (whole messages, or the fixed parts of
// composed ones) to English. Longer entries win over their substrings.
var fragments = map[string]string{
	// MCP servers (mcp.go)
	"allowed_tools 必须是工具名数组或 null":                        "allowed_tools must be an array of tool names or null",
	"名称只能用小写字母、数字和 -，以字母或数字开头，最多 63 个字符":                  "Name may only contain lowercase letters, digits and -, must start with a letter or digit, and be at most 63 characters",
	"说明不超过 500 个字符":                                       "Description must be at most 500 characters",
	"MCP 服务地址必须是 http(s) URL，例如 http://10.0.0.8:3000/mcp": "The MCP server address must be an http(s) URL, e.g. http://10.0.0.8:3000/mcp",
	"MCP 服务地址里不能带用户名和密码，请填到认证信息":                          "The MCP server address must not contain a user name or password; enter them as the credential",
	"认证方式只能是 none、bearer 或 header":                        "auth_type must be none, bearer or header",
	"请填写有效的请求头名称，例如 X-Api-Key":                            "Enter a valid header name, e.g. X-Api-Key",
	"这个请求头由网关使用，不能作为认证请求头":                                "The gateway uses this header itself; it cannot carry the credential",
	"工具或项目数量过多":                                           "Too many tools or projects",
	"工具名不能为空，且不超过 200 个字符":                                "Tool names must not be empty and must be at most 200 characters",
	"认证信息需为 8–4096 个可打印的 ASCII 字符":                        "The credential must be 8–4096 printable ASCII characters",
	"加密密钥不可用，无法保存认证信息，请检查服务日志":                            "The encryption key is unavailable, so the credential cannot be saved; check the server log",
	"请填写认证信息":                                             "Enter the credential",
	"服务地址或认证方式已更改，请重新填写认证信息":                              "The server address or authentication method changed; enter the credential again",
	// generic
	"服务器内部错误":                           "Internal server error",
	"请求体不是合法 JSON":                      "Request body is not valid JSON",
	"请求体过大":                             "Request body is too large",
	"音频文件不能超过 25 MB":                    "The audio file must be at most 25 MB",
	"请求内容不能超过 1 MB":                     "The request must be at most 1 MB",
	"Content-Type 必须为 application/json": "Content-Type must be application/json",
	"记录不存在":                             "Not found",
	"名称已存在":                             "The name is already in use",
	"引用的项目不存在":                          "The referenced project does not exist",
	"请先登录":                              "Please sign in",
	"会话已过期，请重新登录":                       "Your session has expired, please sign in again",
	"需要管理员权限":                           "Administrator permission required",
	"没有写权限":                             "You do not have write permission",
	"这是企业版功能，需要有效的 License":             "This is an enterprise feature and needs a valid license",
	"API 令牌无效或已过期":                      "The API token is invalid or expired",
	"expires_at 格式错误":                   "Invalid expires_at format",
	" 必须是 RFC3339 时间":                   " must be an RFC 3339 timestamp",
	"到期时间必须晚于现在":                        "The expiry time must be in the future",
	"名称不能为空且不超过 100 字符":                 "Name is required and must be at most 100 characters",
	"分组不超过 50 字":                        "Group must be at most 50 characters",
	"备注不超过 500 字":                       "Note must be at most 500 characters",
	"描述不超过 500 字符":                      "Description must be at most 500 characters",
	"备注不超过 200 字符":                      "Note must be at most 200 characters",

	// auth, 2FA, accounts
	"用户名或密码错误":                                "Incorrect username or password",
	"登录失败次数过多，请 15 分钟后再试":                     "Too many failed sign-in attempts. Try again in 15 minutes",
	"验证失败次数过多，请 15 分钟后再试":                     "Too many failed verification attempts. Try again in 15 minutes",
	"账号已被禁用，请联系管理员":                           "This account is disabled. Contact your administrator",
	"账号尚未开通，请联系管理员":                           "This account has not been provisioned. Contact your administrator",
	"系统中已存在同名账号，请联系管理员处理":                     "An account with the same username already exists. Contact your administrator",
	"你的目录账号不在允许登录本系统的用户组中，请联系管理员":             "Your directory account is not in a group allowed to sign in. Contact your administrator",
	"目录服务暂时不可用，请稍后重试或联系管理员":                   "The directory service is unavailable. Try again later or contact your administrator",
	"你的账号由单点登录 / 飞书 / LDAP 管理，请在对应的身份系统中修改密码": "Your account is managed by SSO / Feishu / LDAP. Change your password in that identity system",
	"该账号由单点登录 / 飞书 / LDAP 管理，密码请在对应的身份系统中修改":  "This account is managed by SSO / Feishu / LDAP. Its password is changed in that identity system",
	"当前密码不正确":                                 "The current password is incorrect",
	"密码不正确":                                   "Incorrect password",
	"新密码至少 8 位":                               "The new password must be at least 8 characters",
	"密码至少 8 位":                                "The password must be at least 8 characters",
	"用户名为 3–64 位字母、数字或 . _ -":                 "Username must be 3–64 characters: letters, digits, . _ -",
	"角色只能是 owner 或 member":                    "Role must be owner or member",
	"默认角色只能是 admin、viewer 或 member":           "Default role must be admin, viewer or member",
	"默认角色只能是 admin 或 viewer":                  "Default role must be admin or viewer",
	"不能修改自己的角色":                               "You cannot change your own role",
	"不能删除自己":                                  "You cannot delete yourself",
	"不能禁用自己":                                  "You cannot disable yourself",
	"请在个人设置中修改自己的密码或双因素认证":                    "Change your own password or two-factor authentication in Personal settings",
	"系统至少需要一个可用的管理员":                          "At least one active administrator is required",
	"验证码不正确，请确认手机时间准确":                        "Incorrect code. Make sure your phone's clock is accurate",
	"验证码不正确":                                  "Incorrect code",
	"验证已过期，请重新登录":                             "Verification expired, please sign in again",
	"已开启双因素认证，如需更换请先关闭":                       "Two-factor authentication is already on. Turn it off first to change it",
	"请先为账号开启双因素认证":                            "Turn on two-factor authentication for your account first",
	"请先生成密钥":                                  "Generate a secret first",

	// SSO / Feishu / LDAP
	"未启用单点登录": "Single sign-on is not enabled",
	"未启用飞书登录": "Feishu sign-in is not enabled",
	"登录会话无效，请从登录页重新发起单点登录": "Invalid sign-in session. Start single sign-on again from the sign-in page",
	"登录会话无效，请从登录页重新发起飞书登录": "Invalid sign-in session. Start Feishu sign-in again from the sign-in page",
	"单点登录失败，请联系管理员查看审计日志":  "Single sign-on failed. Ask an administrator to check the audit log",
	"飞书登录失败，请联系管理员查看审计日志":  "Feishu sign-in failed. Ask an administrator to check the audit log",
	"已取消飞书授权":                      "Feishu authorization was cancelled",
	"身份提供方拒绝登录":                    "The identity provider refused the sign-in",
	"无法连接身份提供方：":                   "Cannot reach the identity provider: ",
	"无法连接身份提供方":                    "Cannot reach the identity provider",
	"已存在同名本地账号 ":                   "A local account with the same name already exists: ",
	"已存在同名账号 ":                     "An account with the same name already exists: ",
	"，请联系管理员处理":                    ". Contact your administrator",
	" 未开通，请联系管理员":                  " has not been provisioned. Contact your administrator",
	"账号 ":                          "Account ",
	"该飞书企业未被允许登录":                  "This Feishu organization is not allowed to sign in",
	"飞书未返回用户标识":                    "Feishu did not return a user ID",
	"飞书 App ID 未配置":                "Feishu App ID is not configured",
	"飞书换取令牌失败: ":                   "Feishu token exchange failed: ",
	"读取飞书用户信息失败: ":                 "Failed to read the Feishu user profile: ",
	"Issuer 必须是 http(s) URL":       "Issuer must be an http(s) URL",
	"请填写 Client ID":                "Client ID is required",
	"请填写飞书应用的 App ID 和 App Secret": "Enter the Feishu app's App ID and App Secret",
	"域名只能是 feishu、lark 或 custom":   "Domain must be feishu, lark or custom",
	"私有化飞书地址必须是 https URL":         "The private Feishu address must be an https URL",
	"企业账号登录":                       "Sign in with SSO",
	"飞书登录":                         "Sign in with Feishu",

	"无法确认飞书应用所属企业，暂不能开通新账号。请管理员为应用开通“获取企业信息”权限，或在“允许的企业”中填写 tenant_key": "Cannot determine which Feishu organization owns the app, so new accounts cannot be created yet. Ask an administrator to grant the app the permission to read organization information (tenant:tenant:readonly), or to enter the tenant_key under Allowed tenants",

	"服务器地址必须是 ldap://主机[:389] 或 ldaps://主机[:636]": "Server URL must be ldap://host[:389] or ldaps://host[:636]",
	"ldaps 已经加密，不要同时开启 StartTLS":                  "ldaps is already encrypted; do not also enable StartTLS",
	"请填写用户搜索的 Base DN":                            "Enter the Base DN for user search",
	"用户过滤器必须包含 {username}":                        "The user filter must contain {username}",
	"组过滤器必须包含 {dn} 或 {username}":                  "The group filter must contain {dn} or {username}",
	"CA 证书不是有效的 PEM":                              "The CA certificate is not valid PEM",
	"请填写用于测试的用户名":                                 "Enter a username to test with",
	"未找到该用户，或密码错误":                                "User not found, or wrong password",
	"用户不在允许登录的组中":                                 "The user is not in an allowed group",
	"连接 LDAP 服务器失败: ":                             "Cannot connect to the LDAP server: ",
	"StartTLS 失败: ":                               "StartTLS failed: ",
	"服务账号绑定失败（检查 Bind DN 和密码）: ":                  "Service account bind failed (check Bind DN and password): ",
	"搜索用户失败（检查 Base DN 和用户过滤器）: ":                 "User search failed (check Base DN and user filter): ",
	"搜索用户组失败（检查组 Base DN 和组过滤器）: ":                "Group search failed (check group Base DN and group filter): ",
	"用户过滤器匹配到多个条目，请收紧过滤条件":                        "The user filter matched more than one entry; make it more specific",
	"用户绑定失败: ":                                    "User bind failed: ",

	// projects, keys, members, wallet
	"项目名不能为空且不超过 100 字符":     "Project name is required and must be at most 100 characters",
	"默认项目不能删除":               "The default project cannot be deleted",
	"项目下还有 API Key，请先移走或删除":  "The project still has API keys. Move or delete them first",
	"预算不能为负数":                "Budgets cannot be negative",
	"计费模式只能是 none 或 prepaid": "Billing mode must be none or prepaid",
	"请选择项目":                  "Select a project",
	"不能在该项目下创建 Key":          "You cannot create keys in this project",
	"不能把 Key 移到该项目":          "You cannot move the key to this project",
	"只有管理员可以重新启用 Key":        "Only administrators can re-enable a key",
	"只有管理员或项目负责人可以管理成员":      "Only administrators or project owners can manage members",
	"无法添加：用户不存在，或不是“项目成员”角色（管理员和只读账号本来就能看到全部项目）": "Cannot add: the user does not exist or does not have the Project member role (administrators and viewers can already see all projects)",
	"不能放开模型限制":        "You cannot remove the model restriction",
	"不能取消 IP 白名单":     "You cannot remove the IP allowlist",
	"不能向 IP 白名单添加地址：": "You cannot add addresses to the IP allowlist: ",

	// masked secrets reused only for the endpoint they were entered for
	"Issuer 已更改，请重新输入 Client Secret": "The issuer changed; enter the client secret again",
	"服务地址已更改，请重新输入 App Secret":       "The service address changed; enter the App Secret again",
	"LDAP 地址已更改，请重新输入绑定密码":           "The LDAP URL changed; enter the bind password again",
	"SMTP 服务器已更改，请重新输入密码":            "The SMTP server changed; enter the password again",

	// bootstrap admin
	"请先修改初始密码":                       "Change the initial password first",
	"不能增加可用模型：":                      "You cannot add allowed models: ",
	"不能延长或取消到期时间":                    "You cannot extend or remove the expiry time",
	"限额不能为负数":                        "Limits cannot be negative",
	"priority 只能是 high、normal 或 low": "priority must be high, normal or low",
	"status 只能是 active 或 disabled":   "status must be active or disabled",
	"IP 白名单最多 100 条":                 "The IP allowlist can have at most 100 entries",
	"IP 白名单格式错误: ":                   "Invalid IP allowlist entry: ",
	"每分钟请求数":                         "Requests per minute",
	"每分钟 Token 数":                    "Tokens per minute",
	"最大并发":                           "Max concurrency",
	"日预算":                            "Daily budget",
	"月预算":                            "Monthly budget",
	"总额度":                            "Total quota",
	"单次最大输出":                         "Max output per request",
	"该项目未开启预付费，请先把计费模式改为预付费": "This project is not prepaid. Change its billing mode to prepaid first",
	"金额不能为 0，且绝对值不超过 10 亿":   "Amount cannot be 0 and must not exceed 1 billion in absolute value",
	"扣减余额时请填写备注":             "Enter a note when deducting balance",

	// models
	"至少配置一个上游":                      "Configure at least one upstream",
	"上游最多 64 个":                     "At most 64 upstreams",
	"模型名不能为空且不超过 200 字符":            "Model name is required and must be at most 200 characters",
	"价格不能为负数":                       "Prices cannot be negative",
	"参考价格不能为负数":                     "Reference prices cannot be negative",
	"对标说明不超过 100 个字符":               "The reference label must be at most 100 characters",
	"每月固定成本超出范围":                    "The monthly fixed cost is out of range",
	"并发上限不能为负数":                     "Concurrency limit cannot be negative",
	"思考模式只能是空（跟随请求）、off 或 on":       "Thinking must be empty (follow the request), off or on",
	"缓存模式只能是空（关闭）、exact 或 reworded": "Cache mode must be empty (off), exact or reworded",
	"单次输出上限不能为负数":                   "The output token cap cannot be negative",
	"降级模型不能是自己":                     "A model cannot fall back to itself",
	"上游可达，但没有名为 ":                   "The upstream is reachable but has no model named ",
	" 的模型":                          "",
	" 由系统设置，不能自定义":                  " is set by the system and cannot be customized",

	// model routing
	"超长转向模型不能是自己":            "A model cannot be its own long-context model",
	"上下文长度超出范围（0–100000000）": "Context length is out of range (0–100000000)",

	// usage, logs
	"from/to 必须是 YYYY-MM-DD":            "from/to must be YYYY-MM-DD",
	"结束日期不能早于开始日期":                      "The end date cannot be before the start date",
	"查询区间不能超过一年":                        "The range cannot exceed one year",
	"group 只能是 project、key、model 或 day": "group must be project, key, model or day",
	"group 只能是 project、key 或 model":     "group must be project, key or model",
	"range 只能是 24h、7d 或 30d":            "range must be 24h, 7d or 30d",
	"range 只能是 1h、24h 或 7d":             "range must be 1h, 24h or 7d",
	"month 格式应为 YYYY-MM":                "month must be YYYY-MM",
	"无效的日志 ID":                          "Invalid log ID",
	"该请求没有留存内容":                         "No content was retained for this request",

	// settings, alerts, safety
	"产品名不超过 64 个字符":                               "Product name must be at most 64 characters",
	"主题色应为预设名或 #RRGGBB":                           "Theme color must be a preset name or #RRGGBB",
	"辅助色格式应为 #RRGGBB":                             "Accent color must be #RRGGBB",
	"导航栏样式只能是空或 brand":                            "sidebar_style must be empty or brand",
	"Logo 必须是 PNG/JPEG/SVG 的 data URL，且不超过 256KB": "Logo must be a PNG/JPEG/SVG data URL of at most 256 KB",
	"SMTP 端口或发件人地址不正确":                            "Invalid SMTP port or sender address",
	"类型只能是 webhook、feishu、wecom、dingtalk 或 email": "Type must be webhook, feishu, wecom, dingtalk or email",
	"请填写目标地址":                                     "Enter a target",
	"目标地址必须是 http(s) URL":                         "The target must be an http(s) URL",
	"邮箱地址格式不正确: ":                                 "Invalid email address: ",
	"预警百分比需在 0–99 之间，GPU 温度阈值需在 0–120 之间，License 提醒天数需在 0–365 之间，余额预警不能为负数": "The warning percentage must be 0–99, the GPU temperature threshold 0–120, license reminder days 0–365, and the balance warning cannot be negative",
	"该节点上还有部署，请先删除这些部署（agent 会停止并删除对应容器），再删除节点":                             "The node still has deployments. Delete them first (the agent stops and removes their containers), then delete the node",
	"该节点上的端口已被其他部署占用":              "This port is already used by another deployment on the node",
	"action 只能是 block 或 mask":      "action must be block or mask",
	"日志保留天数需在 0–3650 之间（0 表示永久保留）": "Log retention must be 0–3650 days (0 keeps logs forever)",
	"名称前缀不能为空且不超过 90 字符":           "Name prefix is required and must be at most 90 characters",

	// personal information masking
	"个人信息处理方式只能是 mask 或 block":          "The personal information action must be mask or block",
	"个人信息打码方式只能是 placeholder 或 partial": "The personal information mask style must be placeholder or partial",
	"未知的个人信息类型":                         "Unknown personal information type",
	"测试文本不能超过 64KB":                     "Test text must be at most 64 KB",

	// reply screening, prompt injection, external moderation
	"模型回复的处理方式只能是 mask 或 block":        "The reply action must be mask or block",
	"提示词注入的处理方式只能是 log 或 block":        "The prompt injection action must be log or block",
	"审核服务地址必须是 http(s) URL，且不能包含用户名密码": "The moderation service address must be an http(s) URL without a username or password",
	"外部审核至少选择请求或回复中的一项":                "Select requests, replies or both for external moderation",
	"审核超时需在 200–10000 毫秒之间":            "The moderation timeout must be 200–10000 ms",
	"审核服务不可用时的处理只能是 allow 或 block":     "The action when the moderation service is unavailable must be allow or block",
	"审核服务地址已更改，请重新输入或清除令牌":             "The moderation service address has changed; enter the token again or remove it",
	"审核服务令牌格式不正确":                      "Invalid moderation service token",
	"加密密钥不可用，无法保存审核服务令牌":               "The encryption key is unavailable, so the moderation service token cannot be saved",
	// autoscaling
	"最少副本数至少为 1":                                "The minimum number of replicas is at least 1",
	"最多副本数不能小于最少副本数，且不超过 64":                    "The maximum number of replicas must not be below the minimum, and at most 64",
	"每副本请求数需在 1–10000 之间":                       "Requests per replica must be between 1 and 10000",
	"扩容持续时间需在 10–3600 秒之间":                      "The scale-up time must be between 10 and 3600 seconds",
	"缩容空闲时间需在 60–86400 秒之间":                     "The scale-down idle time must be between 60 and 86400 seconds",
	"排队等待和首 Token 时间需在 100–600000 毫秒之间，0 表示不使用": "Queue wait and time to first token must be between 100 and 600000 ms; 0 = not used",
	"提前启动时间需在 0–120 分钟之间":                       "The lead time must be between 0 and 120 minutes",
	"时段最多 20 个":                                 "At most 20 time windows",
	"时段的开始和结束时间需为 HH:MM":                        "A time window needs a start and an end time (HH:MM)",
	"每个时段至少选择一天（1 为周一，7 为周日）":                   "Select at least one day for each time window (1 = Monday, 7 = Sunday)",
	"时段的副本数需在 1 和最多副本数之间":                       "The replicas of a time window must be between 1 and the maximum replicas",

	// nodes, deployments
	"节点名称不能为空且不超过 100 字符": "Node name is required and must be at most 100 characters",
	"节点不存在": "Node not found",
	"节点的上报内容已变化，请刷新后重试":         "What the node reports has changed. Refresh and try again",
	"该节点的远程管理还没有获得允许，请在节点详情页确认": "Remote management of this node has not been allowed yet. Confirm it on the node's page",
	"节点不存在：":                "Node not found: ",
	"有多个同名节点：":              "More than one node has this name: ",
	"该节点上的端口已被其他部署占用：":      "This port is already used by another deployment on the node: ",
	"文件中有重复的部署":             "The file contains this deployment twice",
	"无法从发布站获取模型目录，现有目录不受影响": "Could not get the model catalog from the update site; the current one is unchanged",
	"不是有效的模型目录文件，请先下载当前目录，在它的基础上修改":        "Not a valid model catalog file; download the current catalog and edit that",
	"输入长度需在 1–200000 Token 之间":             "Input length must be between 1 and 200000 tokens",
	"输出长度需在 2–8192 Token 之间":               "Output length must be between 2 and 8192 tokens",
	"最大并发需在 1–512 之间":                      "Maximum concurrency must be between 1 and 512",
	"每级时长需在 5–300 秒之间":                     "Seconds per step must be between 5 and 300",
	"延迟目标超出范围":                             "The latency target is out of range",
	"没有可压测的上游：只支持正在提供服务、使用 OpenAI 兼容接口的上游": "No upstream to test: only upstreams that are in service and speak the OpenAI API can be tested",
	"已有压测正在进行，请等它结束或先停止":                   "Another benchmark is running; wait for it to end or stop it first",
	"该压测已经结束":                              "This benchmark has already ended",
	"文件中没有部署":                              "The file contains no deployments",
	"文件版本较新，请先升级网关":                        "The file was written by a newer version; upgrade the gateway first",
	"YAML 格式不正确：":                          "Invalid YAML: ",
	"请选择节点":                                "Select a node",
	"该节点的 Agent 未开启远程管理（在节点上设置 RST_FABRIC_AGENT_MANAGE=1 后重启 agent）": "Remote management is not enabled on this node's agent (set RST_FABRIC_AGENT_MANAGE=1 on the node and restart the agent)",
	"该节点的 Agent 版本较旧，只能运行 vLLM，请先升级 Agent":                           "This node's agent is older and runs vLLM only. Upgrade the agent first",
	"该节点未允许自定义引擎（在节点上设置 RST_FABRIC_ALLOW_CUSTOM_ENGINE=1 后重启 agent）": "This node does not allow the custom engine (set RST_FABRIC_ALLOW_CUSTOM_ENGINE=1 on the node and restart the agent)",
	"不支持的推理引擎：":                               "Unsupported inference engine: ",
	"就绪检查路径需以 / 开头，且只用于自定义引擎":                 "The readiness path must start with / and is only for the custom engine",
	"该节点的 Agent 版本较旧，不支持 LoRA 适配器，请先升级 Agent": "This node's agent is older and does not support LoRA adapters. Upgrade the agent first",
	"该节点不是 K8s 集群，请选择 GPU 编号而不是数量":            "This node is not a Kubernetes cluster: choose GPUs by index, not by count",
	"部署到 K8s 集群需要填写 GPU 数量":                   "A deployment on a Kubernetes cluster needs a GPU count",
	"GPU 数量需在 1–16 之间":                        "The GPU count must be between 1 and 16",
	"GPU 型号格式不正确":                             "Invalid GPU type",
	"LoRA 适配器目前只支持 vLLM":                      "LoRA adapters are supported on vLLM only",
	"LoRA 适配器的名称或路径格式不正确：":                    "Invalid name or path of the LoRA adapter: ",
	"LoRA 适配器的名称重复，或与对外模型名相同：":                "Two LoRA adapters have this name, or it is the served model name: ",
	"该部署没有这个 LoRA 适配器":                        "The deployment has no such LoRA adapter",
	"该节点只允许运行这些镜像：":                           "This node only allows these images: ",
	"名称只能包含小写字母、数字和 -，且以字母或数字开头":              "Name may only contain lowercase letters, digits and -, starting with a letter or digit",
	"镜像名格式不正确":                                "Invalid image name",
	"模型格式不正确（HuggingFace 仓库名如 Qwen/Qwen2.5-7B-Instruct，或节点上的 /models/... 路径）": "Invalid model (a HuggingFace repo such as Qwen/Qwen2.5-7B-Instruct, or a /models/... path on the node)",
	"对外模型名格式不正确":                "Invalid served model name",
	"端口需在 1024–65535 之间":        "Port must be between 1024 and 65535",
	"该节点没有 MIG 切片 ":             "The node has no MIG slice ",
	"（Agent 1.2.24 起上报 MIG 切片）": " (agents report MIG slices from 1.2.24)",
	" 已开启 MIG，请选择它的切片":          " has MIG enabled: choose its slices",
	"自动选择节点需要填写放置设置（GPU 数量）":    "Automatic placement needs placement settings (number of GPUs)",
	"部署已迁移：":                    "Deployment moved: ",
	"节点 ":                       "Node ",
	" 离线超过 ":                    " has been offline for more than ",
	" 分钟，部署 ":                   " minutes; deployment ",
	" 已迁移到节点 ":                  " was moved to node ",
	"（GPU ":                     " (GPU ",
	"，端口 ":                      ", port ",
	"）。":                        ").",
	"离线":                        "offline",
	"镜像与该节点的 GPU 厂商不符":          "the image does not match the node's GPU vendor",
	"副本数需在 1–8 之间":              "Replicas must be between 1 and 8",
	"K8s 集群上的部署不能设置副本数":         "Deployments on a Kubernetes cluster have no replica count",
	"已有 ":                       "",
	" 个副本，无法再增加：":               " replicas running; cannot add more: ",
	// Benchmark rate mode and datasets.
	"压测模式只能是 concurrency 或 rate":                                   "The benchmark mode must be concurrency or rate",
	"请求速率需填 1–16 级":                                                "Enter 1 to 16 request rates",
	"每级请求速率需在 0.1–1000 req/s 之间":                                   "Each request rate must be between 0.1 and 1000 req/s",
	"数据集不存在，请重新上传":                                                 "The dataset no longer exists; upload it again",
	"文件超过 20 MB，请截取一部分再上传":                                         "The file is larger than 20 MB; upload part of it",
	"不是 ShareGPT 格式的 JSON：需要一个数组，每项含 conversations 列表（from、value）": "Not a ShareGPT JSON file: it must be an array whose items each have a conversations list (from, value)",
	"文件中没有可用的提问：conversations 里需要 from 为 human 或 user 的内容":         "The file has no usable question: conversations need entries whose from is human or user",
	"读取文件失败": "Could not read the file",
	// Punctuation joining composed messages (longer fragments that contain it win).
	"：":             ": ",
	"；":             "; ",
	"（":             " (",
	"）":             ")",
	"已有同名部署":        "a deployment with this name exists",
	"空闲 GPU 不足（需要 ": "not enough free GPUs (needs ",
	" 块":            "",
	"，每块至少 ":        ", each with at least ",
	" GiB 显存":       " GiB of memory",
	"没有可以自动部署的节点":   "No node can take this deployment",
	"（只考虑带有标签 ":     " (only nodes labelled ",
	" 的节点）":         " are considered)",
	"标签最多 20 个":     "At most 20 labels",
	"标签格式不正确：":      "Invalid label: ",
	"（字母、数字和 . _ / -，最长 63 个字符）":            " (letters, digits and . _ / -, at most 63 characters)",
	"放置设置只用于自动选择节点的部署":                      "Placement settings are for automatically placed deployments only",
	"显存需求不能为负数":                             "GPU memory needed cannot be negative",
	"放置策略只能是 binpack 或 spread":              "Placement strategy must be binpack or spread",
	"GPU 填 all 或逗号分隔的编号，如 0,1；MIG 切片写成 0:1": "GPUs must be all or comma-separated indexes, e.g. 0,1; a MIG slice is written 0:1",
	"参数最多 50 个、环境变量最多 30 个":                 "At most 50 arguments and 30 environment variables",
	"参数过长或包含非法字符：":                          "Argument too long or contains invalid characters: ",
	"环境变量格式不正确：":                            "Invalid environment variable: ",
	"参数 ":                                   "Argument ",
	"期望状态只能是 running 或 stopped":             "Desired state must be running or stopped",
	"无法确定节点地址，请填写 host":                     "Cannot determine the node address; enter a host",
	"该部署已是模型 ":                              "This deployment is already an upstream of model ",
	" 的上游":                                  "",
	"该部署已被模型 ":                              "This deployment is scaled down, or being started or stopped, by autoscaling of model ",
	" 的自动伸缩停止，或正在启停。请先启动它，恢复服务后再登记": ". Start it and wait until it serves, then register it",

	// online update
	"升级助手没有报告这次升级的结果":                                   "The upgrade helper did not report a result for this upgrade",
	"在线更新检查已关闭（RST_FABRIC_UPDATE_URL 为空）":               "Online update checks are disabled (RST_FABRIC_UPDATE_URL is empty)",
	"检查过于频繁，请稍后再试":                                      "Checked too recently. Try again shortly",
	"升级只能在控制台登录后操作，不接受 API 令牌":                          "Upgrades must be started from a signed-in console session; API tokens are not accepted",
	"升级助手未安装或未运行，请按《部署运维手册》安装 rst-ai-fabric-updater 服务": "The upgrade helper is not installed or not running. Install the rst-ai-fabric-updater service as described in the deployment guide",
	"已有升级任务在进行中":                                        "An upgrade is already in progress",
	"发布站已有更新的版本，请查看新版本的更新说明后再升级":                        "A newer version has been published. Review its release notes before upgrading",
	"只有管理员可以迁移历史用量":                                     "Only administrators can move usage history",
	"Key 已保存，但迁移历史用量未完成，请重新保存并勾选迁移历史用量":                 "The key was saved, but moving its usage history did not finish. Save again with the option selected",
	"没有可在线升级的新版本，请先检查更新":                                "No newer version is available online. Check for updates first",
	"当前版本不能直接升级到该版本":                                    "This version cannot be upgraded to the target version directly",
	"请先上传离线升级包":                                         "Upload an offline upgrade package first",
	"source 必须是 online 或 offline":                       "source must be online or offline",
	"只能升级到比当前更新的版本":                                     "You can only upgrade to a version newer than the current one",
	"Content-Type 必须为 multipart/form-data":              "Content-Type must be multipart/form-data",
	"已有升级包正在上传":                                         "Another upgrade package is being uploaded",
	"请求体不是合法的 multipart":                                "The request body is not valid multipart data",
	"上传中断或超过大小限制":                                       "The upload was interrupted or exceeded the size limit",
	"签名文件无效":                                            "The signature file is invalid",
	"需要同时上传升级包（.tar.gz）和签名文件（.tar.gz.sig）":              "Upload both the package (.tar.gz) and its signature file (.tar.gz.sig)",
	"升级包签名校验失败：文件不完整、被修改，或不是官方发布的升级包":                   "Package signature check failed: the file is incomplete, modified, or not an official release package",
	"不是有效的 RST AI Fabric 离线升级包":                         "Not a valid RST AI Fabric offline upgrade package",
	"升级包架构与本机不一致":                                       "The package architecture does not match this host",
	"未配置一键升级（RST_FABRIC_UPDATER_DIR）":                   "One-click upgrade is not configured (RST_FABRIC_UPDATER_DIR)",
	"没有备用网关在线，不能切换":                                     "No standby gateway is online, cannot switch over",
	"备用网关的 License 不可用，切换后企业版功能会停用。请先在 License 页为它授权":   "The standby's license is not usable: enterprise features would stop after the switch-over. License it on the License page first",
	"备用网关的版本比当前数据库旧，不能切换。请先升级备用网关":                      "The standby runs a version older than the database, cannot switch over. Upgrade the standby first",
	"正在切换，请稍候":                                          "A switch-over is in progress, please wait",
	"主备部署不支持一键升级，请按《部署运维手册》逐台升级":                        "One-click upgrade is not available with active/standby gateways; upgrade the hosts one by one as described in the deployment guide",

	// viewing API keys again
	"查看 Key 只能在控制台登录后操作，不接受 API 令牌":                "Keys can only be viewed from a signed-in console session, not with an API token",
	"只有 Key 的创建者和管理员可以查看":                          "Only the key's creator and admins can view it",
	"只有 Key 的创建者和管理员可以重新生成":                        "Only the key's creator and admins can regenerate it",
	"管理员已关闭再次查看 Key，Key 只在创建时显示一次":                 "An admin has turned off viewing keys again; keys are shown only once, when created",
	"这个 Key 创建时没有保存，无法再次查看；如已遗失，请删除后重新创建":          "This key was not stored when it was created and cannot be viewed again; if it is lost, delete it and create a new one",
	"Key 加密密钥不可用，暂时无法查看，请联系管理员检查服务日志":              "The key encryption key is unavailable, so keys cannot be viewed now; ask an admin to check the service logs",
	"无法解密这个 Key：加密密钥已更换，或与创建它的网关不一致。如已遗失，请删除后重新创建": "This key cannot be decrypted: the encryption key was replaced or differs from the gateway that created it. If it is lost, delete it and create a new one",
	"请输入登录密码": "Enter your sign-in password",
	"License 已失效，目录账号暂时只有管理员可以登录，请联系管理员":     "The license is no longer valid: until it is renewed only administrators can sign in with a directory account. Contact an administrator",
	"License 已失效，飞书账号暂时只有管理员可以登录，请联系管理员":     "The license is no longer valid: until it is renewed only administrators can sign in with Feishu. Contact an administrator",
	"请输入目录账号（LDAP）密码":                        "Enter your directory (LDAP) password",
	"你的目录账号已不在允许登录本系统的用户组中":                  "Your directory account is no longer in a group allowed to sign in",
	"目录服务暂时不可用，请稍后重试":                        "The directory service is temporarily unavailable; try again later",
	"请输入两步验证码":                               "Enter your two-factor code",
	"你的账号通过单点登录，请退出后重新登录，登录后 10 分钟内可以查看 Key": "Your account signs in through SSO: sign out and sign in again, then view the key within 10 minutes",

	// auditor role and log forwarding
	"角色只能是 admin、viewer、auditor 或 member": "Role must be admin, viewer, auditor or member",
	"角色只能是 admin、viewer 或 auditor":        "Role must be admin, viewer or auditor",
	"需要管理员或审计员权限":                         "Administrator or auditor permission required",
	"协议只能是 udp、tcp 或 tls":                 "Protocol must be udp, tcp or tls",
	"日志服务器地址格式应为 主机:端口":                   "The collector address must be host:port",
	// batches
	"只有管理员、项目负责人或创建该 Key 的成员可以取消批量任务":      "Only admins, project owners and the member who created the key can cancel this batch",
	"批量任务已结束，无法取消":                         "The batch has ended and cannot be cancelled",
	"运行时段需同时填写开始和结束时间（HH:MM），且两者不能相同":      "The daily window needs both a start and an end time (HH:MM), and they must differ",
	"批量任务并发数需在 1–64 之间":                    "Batch concurrency must be between 1 and 64",
	"请选择你可以使用的 Key":                        "Choose a key you can use",
	"请选择同一项目的 Key":                         "Choose a key of the same project",
	"这个 Key 已停用，请换一个":                      "This key is disabled; choose another one",
	"这个 Key 已过期，请换一个":                      "This key has expired; choose another one",
	"这个 Key 限制了来源 IP，你当前的 IP 不在允许范围内，请换一个": "This key only accepts certain IP addresses and yours is not one of them; choose another key",
	"这个 Key 的 Token 总额度已用完，请换一个":           "This key has used up its token quota; choose another one",
	"批量任务未开启，请联系管理员":                       "Batch jobs are off; ask an administrator to turn them on",
	"请选择文件":                         "Choose a file",
	"只支持 .csv、.txt 和 .jsonl 文件":     "Only .csv, .txt and .jsonl files are supported",
	"系统提示词不能超过 64 KB":               "The system prompt can be at most 64 KB",
	"文件中有错误，请修改后重新选择":               "The file has errors; fix them and choose it again",
	"正在上传的文件过多，请稍后重试":               "Too many uploads at the moment; try again later",
	"这个项目未结束的批量任务已达 20 个，请等待完成后再创建": "This project already has 20 batch jobs that have not ended; wait for one to finish",
	"这个项目的批量文件和结果已占满 5 GB，请等待旧文件到期，或通过 API 删除": "This project's batch files and results fill its 5 GB; wait for old files to expire or delete them through the API",
	"文件转换后的大小不能超过 200 MB，请拆分后再上传":              "A file can be at most 200 MB after conversion; split it",
	"一个文件最多 50000 条请求，请拆分后再上传":                 "A file can have at most 50,000 requests; split it",
	"内容超过 8 MB": "longer than 8 MB",
	"文件里没有请求":   "The file has no requests",
	"无法识别文字编码，请另存为“CSV UTF-8”或 UTF-8 文本": "Unknown text encoding; save the file as CSV UTF-8 or UTF-8 text",
	"引号不成对，请用 Excel 重新另存为 CSV":           "Unbalanced quotes; save the file as CSV from Excel again",
	"最多支持 200 列，请删除不需要的列":                "At most 200 columns are supported; delete those you do not need",
	"文件中没有所选的问题列":                        "The file does not have the chosen question column",
	"模型不存在或已停用":                          "The model does not exist or is disabled",
	"这个 Key 不能使用所选模型":                    "This key cannot use the chosen model",
	"上传中断，请重试":                           "The upload was interrupted; try again",
	"批量任务还没有结束":                          "The batch has not ended yet",
	"失败的请求已经重新运行过":                       "The failed requests were already run again",
	"没有失败的请求，或文件已过期":                     "There are no failed requests, or the files have expired",
	"只有项目成员和管理员可以下载结果":                   "Only project members and admins can download results",
	"file 只能是 csv、output 或 errors":       "file must be csv, output or errors",
	"结果还没有生成，或已过期":                       "The results are not ready yet or have expired",

	"任务的部分文件已被删除，无法生成结果表格，请下载其余的 JSONL 文件": "Some of the job's files were deleted, so there is no result table; download the remaining JSONL file",

	// license
	"请提供 token 或 bundle":               "Provide a token or a bundle",
	"这是离线授权，请上传 .lic 文件":               "This is an offline license; upload the .lic file",
	"激活失败: ":                           "Activation failed: ",
	"授权已过期":                            "The license has expired",
	"授权已被吊销 ":                          "The license has been revoked ",
	"检测到系统时间被回拨":                       "The system clock was moved backwards",
	"暂时无法连接授权服务器，宽限期至 ":                "Cannot reach the license server; grace period until ",
	"当前版本过低，请尽快升级 RST AI Fabric，宽限期至 ": "This version is too old. Upgrade RST AI Fabric soon; grace period until ",
	"当前版本过低，授权服务器拒绝续期，请升级 RST AI Fabric：": "This version is too old and the license server refused renewal. Upgrade RST AI Fabric: ",

	// Model files (modelfiles.go, store/modelfiles.go)
	"该节点的 Agent 不支持模型文件管理（Kubernetes 集群或旧版 Agent，请先升级 Agent）：": "This node's agent does not manage model files (a Kubernetes cluster or an older agent; upgrade the agent first): ",
	"该模型正被运行中的部署使用，请先停止或删除该部署：":                                "A running deployment uses this model. Stop or delete it first: ",
	"该节点上已有这个模型的未完成任务":                                         "The node already has an unfinished task for this model",
	"任务已结束":                                "The task has ended",
	"请选择 1–50 个节点":                         "Select 1–50 nodes",
	"HF_ENDPOINT 格式不正确":                    "Invalid HF_ENDPOINT",
	"HF_TOKEN 格式不正确":                       "Invalid HF_TOKEN",
	"不支持的任务类型":                             "Unsupported task type",
	"模型名格式不正确（如 Qwen/Qwen2.5-7B-Instruct）": "Invalid model id (e.g. Qwen/Qwen2.5-7B-Instruct)",
	"模型来源只能是 huggingface 或 modelscope":     "The model source must be huggingface or modelscope",
	"版本格式不正确（分支、标签或提交号）":                   "Invalid revision (a branch, tag or commit)",
}

var replacer = func() *strings.Replacer {
	keys := make([]string, 0, len(fragments))
	for k := range fragments {
		keys = append(keys, k)
	}
	// strings.Replacer tries patterns in argument order at each position, so
	// longer fragments must come first.
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	args := make([]string, 0, 2*len(keys))
	for _, k := range keys {
		args = append(args, k, fragments[k])
	}
	return strings.NewReplacer(args...)
}()
