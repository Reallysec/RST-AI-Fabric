// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package api is the console control-plane REST API (docs/api.md).
package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/reallysec/rst-ai-fabric/internal/alerts"
	"github.com/reallysec/rst-ai-fabric/internal/autoscale"
	"github.com/reallysec/rst-ai-fabric/internal/edition"
	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/keyvault"
	"github.com/reallysec/rst-ai-fabric/internal/mfa"
	"github.com/reallysec/rst-ai-fabric/internal/release"
	"github.com/reallysec/rst-ai-fabric/internal/store"
	"github.com/reallysec/rst-ai-fabric/internal/upgrade"
)

// SystemInfo is static server configuration shown in the console.
type SystemInfo struct {
	Version             string `json:"version"`
	Timezone            string `json:"timezone"`
	LogRetentionDays    int    `json:"log_retention_days"`
	QueueTimeoutSeconds int    `json:"queue_timeout_seconds"`
	// AgentVersion is the signed agent bundled for auto-update ("" if none).
	AgentVersion string `json:"agent_version,omitempty"`
	// HA describes the active/standby pair (admins only; absent without one).
	HA any `json:"ha,omitempty"`
}

type Server struct {
	// RetentionChanged, if set, is called after the log retention setting
	// changes so the cleanup job applies it right away.
	RetentionChanged func()
	Store            *store.Store
	Catalog          *gateway.Catalog
	Gateway          *gateway.Gateway
	License          edition.License
	// Branding is the customized name, logos and colors (nil = DefaultBranding).
	Branding     func() Branding
	CookieSecure bool
	Trusted      []*net.IPNet
	System       SystemInfo
	logins       *loginThrottle
	challenges   *mfaChallenges
	totp         *mfa.Verifier
	settings     settingsCache
	sso          ssoState
	Alerts       *alerts.Engine
	Autoscale    *autoscale.Controller
	// Updates checks the vendor release manifest (nil = not configured).
	Updates *release.Checker
	// Agents holds the signed agent binaries offered to nodes for auto-update.
	Agents *release.AgentBundle
	// UpgradeDir is the directory shared with the host updater ("" = one-click
	// upgrade not configured); UpgradeVerifier overrides the embedded release
	// keys (tests).
	UpgradeDir      upgrade.Dir
	UpgradeVerifier *release.Verifier
	upgrade         upgradeState
	bench           benchState
	lookupNode      nodeLookup
	// Secrets encrypts API key secrets so they can be viewed again (nil =
	// encryption key unavailable); SecretsSource says where the key is.
	Secrets       *keyvault.Box
	SecretsSource string
	// Directory signs in accounts whose password a directory keeps (nil = none).
	Directory Directory
	// FeishuButton is the Feishu sign-in on the login page (nil = none).
	FeishuButton func() (enabled bool, name string)
	// AdvancedSafety reports whether the prompt-injection and moderation
	// settings may be changed (nil = no).
	AdvancedSafety func() bool
	// AuditorRole reports whether the auditor role may be assigned (nil = no).
	AuditorRole func() bool
	placeMu     sync.Mutex // one automatic placement at a time, so two never take the same GPUs
	// Pair describes the active/standby pair, shown to admins as "ha" in
	// GET /api/system (nil = there is none). With one, one-click upgrade is off.
	Pair func(context.Context) (any, error)
}

func New(s *store.Store, g *gateway.Gateway, lic edition.License, cookieSecure bool, trusted []*net.IPNet, sys SystemInfo) *Server {
	return &Server{Store: s, Catalog: g.Catalog, Gateway: g, License: lic, CookieSecure: cookieSecure, Trusted: trusted,
		System: sys, logins: newLoginThrottle(), challenges: newMFAChallenges(), totp: mfa.NewVerifier()}
}

func (s *Server) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/login", s.login)
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	mux.HandleFunc("GET /api/auth/me", s.user(s.me))
	mux.HandleFunc("POST /api/auth/password", s.user(s.changePassword))
	mux.HandleFunc("POST /api/auth/mfa/verify", s.mfaVerify)
	mux.HandleFunc("POST /api/auth/mfa/setup", s.user(s.mfaSetup))
	mux.HandleFunc("POST /api/auth/mfa/enable", s.user(s.mfaEnable))
	mux.HandleFunc("POST /api/auth/mfa/disable", s.user(s.mfaDisable))
	mux.HandleFunc("GET /api/branding", s.getBranding)
	mux.HandleFunc("GET /api/sso/info", s.ssoInfo)
	mux.HandleFunc("GET /api/openapi.yaml", s.user(s.openapi))
	mux.HandleFunc("GET /api/sso", s.admin(s.getSSO))
	mux.HandleFunc("PUT /api/sso", s.admin(s.putSSO))
	mux.HandleFunc("GET /api/auth/sso/start", s.ssoStart)
	mux.HandleFunc("GET /api/auth/sso/callback", s.ssoCallback)
	mux.HandleFunc("GET /api/settings", s.admin(s.getSettings))
	mux.HandleFunc("PUT /api/settings", s.admin(s.putSettings))
	mux.HandleFunc("GET /api/alerts/channels", s.admin(s.listChannels))
	mux.HandleFunc("POST /api/alerts/channels", s.admin(s.createChannel))
	mux.HandleFunc("PATCH /api/alerts/channels/{id}", s.admin(s.updateChannel))
	mux.HandleFunc("DELETE /api/alerts/channels/{id}", s.admin(s.deleteChannel))
	mux.HandleFunc("POST /api/alerts/channels/{id}/test", s.admin(s.testChannel))
	mux.HandleFunc("GET /api/alerts/rules", s.admin(s.getRules))
	mux.HandleFunc("PUT /api/alerts/rules", s.admin(s.putRules))
	mux.HandleFunc("GET /api/alerts/history", s.admin(s.alertHistory))
	mux.HandleFunc("POST /api/playground/chat", s.admin(s.playground))
	mux.HandleFunc("POST /api/playground/embeddings", s.admin(s.playgroundOn("/v1/embeddings", playgroundJSONLimit)))
	mux.HandleFunc("POST /api/playground/rerank", s.admin(s.playgroundOn("/v1/rerank", playgroundJSONLimit)))
	mux.HandleFunc("POST /api/playground/images/generations", s.admin(s.playgroundOn("/v1/images/generations", playgroundJSONLimit)))
	mux.HandleFunc("POST /api/playground/audio/speech", s.admin(s.playgroundOn("/v1/audio/speech", playgroundJSONLimit)))
	mux.HandleFunc("POST /api/playground/audio/transcriptions", s.admin(s.playgroundOn("/v1/audio/transcriptions", playgroundUploadLimit)))
	mux.HandleFunc("GET /api/nodes", s.admin(s.listNodes))
	mux.HandleFunc("POST /api/nodes", s.admin(s.createNode))
	mux.HandleFunc("DELETE /api/nodes/{id}", s.admin(s.deleteNode))
	mux.HandleFunc("PATCH /api/nodes/{id}", s.admin(s.updateNode))
	mux.HandleFunc("POST /api/nodes/{id}/approve", s.admin(s.approveNode))
	mux.HandleFunc("POST /api/nodes/{id}/token", s.admin(s.regenerateNodeToken))
	mux.HandleFunc("GET /api/nodes/{id}", s.admin(s.nodeDetail))
	mux.HandleFunc("GET /api/nodes/{id}/model-files", s.admin(s.listModelFiles)) // modelfiles.go
	mux.HandleFunc("DELETE /api/nodes/{id}/model-files", s.admin(s.deleteModelFiles))
	mux.HandleFunc("POST /api/model-files/downloads", s.admin(s.downloadModelFiles))
	mux.HandleFunc("POST /api/model-files/tasks/{id}/cancel", s.admin(s.cancelModelTask))
	mux.HandleFunc("POST /api/agent/heartbeat", s.agentHeartbeat)
	mux.HandleFunc("GET /api/agent/binary", s.agentBinary)
	mux.HandleFunc("GET /api/agent/binary.sig", s.agentBinarySig)
	mux.HandleFunc("GET /api/deployments", s.admin(s.listDeployments))
	mux.HandleFunc("POST /api/deployments", s.admin(s.createDeployment))
	mux.HandleFunc("PATCH /api/deployments/{id}", s.admin(s.updateDeployment))
	mux.HandleFunc("DELETE /api/deployments/{id}", s.admin(s.deleteDeployment))
	mux.HandleFunc("GET /api/model-catalog", s.admin(s.getModelCatalog))
	mux.HandleFunc("POST /api/model-catalog/refresh", s.admin(s.refreshModelCatalog))
	mux.HandleFunc("PUT /api/model-catalog/custom", s.admin(s.putCustomCatalog))
	mux.HandleFunc("DELETE /api/model-catalog/custom", s.admin(s.deleteCustomCatalog))
	mux.HandleFunc("GET /api/deployments/export", s.admin(s.exportDeployments))
	mux.HandleFunc("POST /api/deployments/import", s.admin(s.importDeployments))
	mux.HandleFunc("GET /api/deployments/{id}/revisions", s.admin(s.listDeploymentRevisions))
	mux.HandleFunc("POST /api/deployments/{id}/revisions/{number}/restore", s.admin(s.restoreDeploymentRevision))
	mux.HandleFunc("POST /api/deployments/{id}/register", s.admin(s.registerDeployment))
	mux.HandleFunc("POST /api/deployments/{id}/replicas", s.admin(s.setReplicas))
	mux.HandleFunc("GET /api/tokens", s.admin(s.listTokens))
	mux.HandleFunc("POST /api/tokens", s.admin(s.createToken))
	mux.HandleFunc("DELETE /api/tokens/{id}", s.admin(s.deleteToken))
	mux.HandleFunc("GET /api/content-safety", s.admin(s.getSafety))
	mux.HandleFunc("PUT /api/content-safety", s.admin(s.putSafety))
	mux.HandleFunc("POST /api/content-safety/test", s.admin(s.testPII))
	mux.HandleFunc("GET /api/logs/{id}/content", s.admin(s.logContent))

	mux.HandleFunc("GET /api/users", s.admin(s.listUsers))
	mux.HandleFunc("POST /api/users", s.admin(s.createUser))
	mux.HandleFunc("PATCH /api/users/{id}", s.admin(s.updateUser))
	mux.HandleFunc("DELETE /api/users/{id}", s.admin(s.deleteUser))
	mux.HandleFunc("POST /api/users/batch", s.admin(s.batchUsers))

	mux.HandleFunc("GET /api/projects", s.user(s.listProjects))
	mux.HandleFunc("POST /api/projects", s.admin(s.createProject))
	mux.HandleFunc("PATCH /api/projects/{id}", s.admin(s.updateProject))
	mux.HandleFunc("DELETE /api/projects/{id}", s.admin(s.deleteProject))

	mux.HandleFunc("GET /api/keys", s.user(s.listKeys))
	mux.HandleFunc("POST /api/keys", s.writer(s.createKey))
	mux.HandleFunc("PATCH /api/keys/{id}", s.writer(s.updateKey))
	mux.HandleFunc("DELETE /api/keys/{id}", s.writer(s.deleteKey))
	mux.HandleFunc("POST /api/keys/batch", s.writer(s.batchKeys))
	mux.HandleFunc("POST /api/keys/bulk", s.writer(s.bulkCreateKeys))
	mux.HandleFunc("GET /api/keys/{id}/stats", s.user(s.keyStats))
	mux.HandleFunc("POST /api/keys/{id}/reveal", s.writer(s.revealKey))
	mux.HandleFunc("POST /api/keys/{id}/regenerate", s.writer(s.regenerateKey))
	mux.HandleFunc("GET /api/projects/{id}/members", s.user(s.listMembers))
	mux.HandleFunc("PUT /api/projects/{id}/members", s.writer(s.putMember))
	mux.HandleFunc("DELETE /api/projects/{id}/members/{user_id}", s.writer(s.removeMember))

	mux.HandleFunc("GET /api/models", s.user(s.listModels))
	mux.HandleFunc("POST /api/models", s.admin(s.createModel))
	mux.HandleFunc("PATCH /api/models/{id}", s.admin(s.updateModel))
	mux.HandleFunc("DELETE /api/models/{id}", s.admin(s.deleteModel))
	mux.HandleFunc("POST /api/models/{id}/test", s.admin(s.testModel))
	mux.HandleFunc("GET /api/models/{id}/benchmarks", s.admin(s.listBenchmarks))
	mux.HandleFunc("POST /api/models/{id}/benchmarks", s.admin(s.startBenchmark))
	mux.HandleFunc("POST /api/benchmarks/{id}/stop", s.admin(s.stopBenchmark))
	mux.HandleFunc("POST /api/benchmark-datasets", s.admin(s.uploadBenchmarkDataset))
	mux.HandleFunc("GET /api/models/{id}/stats", s.user(s.modelStats))
	s.registerCache(mux)

	s.registerAutoscale(mux)

	mux.HandleFunc("GET /api/logs", s.user(s.listLogs))
	mux.HandleFunc("GET /api/logs/export", s.user(s.logsExport))
	mux.HandleFunc("GET /api/logs/summary", s.user(s.logsSummary))
	mux.HandleFunc("GET /api/logs/histogram", s.user(s.logsHistogram))
	mux.HandleFunc("GET /api/stats/overview", s.user(s.overview))
	mux.HandleFunc("GET /api/usage", s.user(s.usage))
	mux.HandleFunc("GET /api/usage/export", s.user(s.usageExport))
	mux.HandleFunc("GET /api/usage/trend", s.user(s.usageTrend))
	mux.HandleFunc("GET /api/usage/value", s.user(s.usageValue))
	mux.HandleFunc("GET /api/audit", s.auditReader(s.listAudit))
	mux.HandleFunc("GET /api/audit/export", s.auditReader(s.auditExport))
	mux.HandleFunc("GET /api/system", s.user(s.system))
	mux.HandleFunc("GET /api/system/update", s.admin(s.getUpdate))
	mux.HandleFunc("POST /api/system/update/check", s.admin(s.checkUpdate))
	mux.HandleFunc("GET /api/system/upgrade", s.admin(s.getUpgrade))
	mux.HandleFunc("POST /api/system/upgrade", s.admin(s.startUpgrade))
	mux.HandleFunc("GET /api/system/upgrade/history", s.admin(s.getUpgradeHistory))
	mux.HandleFunc("POST /api/system/upgrade/history/ack", s.admin(s.ackUpgrade))
	mux.HandleFunc("POST /api/system/upgrade/package", s.admin(s.uploadUpgradePackage))
	mux.HandleFunc("DELETE /api/system/upgrade/package", s.admin(s.deleteUpgradePackage))

	s.registerMCP(mux) // mcp.go

	mux.HandleFunc("GET /api/license", s.user(s.getLicense))

	s.registerBatches(mux)
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
	})
}

// ---------- helpers ----------

type ctxKey int

const (
	userKey ctxKey = iota
	sessionKey
	recheckKey // see stillSignedIn
)

func currentUser(r *http.Request) *store.User {
	u, _ := r.Context().Value(userKey).(*store.User)
	return u
}

func currentSessionHash(r *http.Request) string {
	h, _ := r.Context().Value(sessionKey).(string)
	return h
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": localize(w, msg)}})
}

func internalError(w http.ResponseWriter, err error) {
	slog.Error("api", "err", err)
	writeError(w, http.StatusInternalServerError, "internal", "服务器内部错误")
}

func storeError(w http.ResponseWriter, err error) {
	var pgErr *pgconn.PgError
	var lora *store.LoraInUseError
	switch {
	case errors.As(err, &lora):
		writeError(w, http.StatusConflict, "lora_in_use", fmt.Sprintf("LoRA 适配器 %s 正作为模型 %s 的上游，请先在该模型中移除", lora.Lora, lora.Model))
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "记录不存在")
	case errors.Is(err, store.ErrProjectNotEmpty):
		writeError(w, http.StatusConflict, "project_not_empty", "项目下还有 API Key，请先移走或删除")
	case errors.Is(err, store.ErrNodeHasDeployments):
		writeError(w, http.StatusConflict, "node_has_deployments", "该节点上还有部署，请先删除这些部署（agent 会停止并删除对应容器），再删除节点")
	case errors.Is(err, store.ErrDefaultProject):
		writeError(w, http.StatusConflict, "default_project", "默认项目不能删除")
	case errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "deployments_node_id_port_key":
		writeError(w, http.StatusConflict, "port_in_use", "该节点上的端口已被其他部署占用")
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		writeError(w, http.StatusConflict, "conflict", "名称已存在")
	case errors.As(err, &pgErr) && pgErr.Code == "23503":
		writeError(w, http.StatusBadRequest, "invalid_reference", "引用的项目不存在")
	default:
		internalError(w, err)
	}
}

// decode reads a JSON body. Requiring application/json also blocks
// cross-site form posts (in addition to the SameSite=Strict cookie).
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeLimit(w, r, v, 1<<20)
}

// decodeLimit is decode with a body limit other than 1 MiB.
func decodeLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "bad_content_type", "Content-Type 必须为 application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if err := dec.Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "请求体过大")
			return false
		}
		writeError(w, http.StatusBadRequest, "bad_request", "请求体不是合法 JSON")
		return false
	}
	return stillSignedIn(w, r)
}

// stillSignedIn checks the caller again after the body was read: a client can
// hold a body back for as long as it likes, and the account may have been
// disabled, demoted or signed out since user() let the request in.
func stillSignedIn(w http.ResponseWriter, r *http.Request) bool {
	err := signedIn(r)
	var e *apiErr
	switch {
	case errors.As(err, &e):
		e.write(w)
	case err != nil:
		internalError(w, err)
	}
	return err == nil
}

// signedIn is the check of stillSignedIn: an *apiErr when the account has
// changed, another error when that could not be found out.
func signedIn(r *http.Request) error {
	check, ok := r.Context().Value(recheckKey).(func(context.Context) (*store.User, error))
	if !ok {
		return nil // no sign-in needed here
	}
	u, err := check(r.Context())
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if err != nil || u == nil || u.Role != currentUser(r).Role {
		return &apiErr{http.StatusUnauthorized, "unauthenticated", "会话已过期，请重新登录"}
	}
	return nil
}

func newID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

func (s *Server) ip(r *http.Request) string { return gateway.ClientIP(r, s.Trusted) }

// audit records a control-plane event and returns its id; failures are logged,
// never surfaced (id 0).
func (s *Server) audit(r *http.Request, action, targetType, targetID string, detail any) int64 {
	if s.Store == nil { // handler unit tests run without a database
		return 0
	}
	a := &store.Audit{Action: action, TargetType: targetType, TargetID: targetID, IP: s.ip(r)}
	if u := currentUser(r); u != nil {
		a.UserID, a.Username = u.ID, u.Username
	}
	if detail != nil {
		a.Detail, _ = json.Marshal(detail)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Store.InsertAudit(ctx, a); err != nil {
		slog.Error("audit", "err", err, "action", action)
		return 0
	}
	return a.ID
}

func (s *Server) user(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if tu, isToken, err := s.tokenUser(r.Context(), r); isToken {
			switch {
			case err != nil:
				internalError(w, err)
			case tu == nil:
				writeError(w, http.StatusUnauthorized, "unauthenticated", "API 令牌无效或已过期")
			default:
				ctx := context.WithValue(r.Context(), userKey, tu)
				h(w, r.WithContext(context.WithValue(ctx, recheckKey, func(ctx context.Context) (*store.User, error) {
					u, _, err := s.tokenUser(ctx, r)
					return u, err
				})))
			}
			return
		}
		c, err := r.Cookie(sessionCookie)
		if err != nil || c.Value == "" {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "请先登录")
			return
		}
		hash := gateway.HashKey(c.Value)
		u, err := s.Store.SessionUser(r.Context(), hash)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "会话已过期，请重新登录")
			return
		}
		if err != nil {
			internalError(w, err)
			return
		}
		u.MFASetupRequired = s.mfaSetupRequired(u)
		if passwordChangeBlocks(u, r) {
			writeError(w, http.StatusForbidden, "password_change_required", "请先修改初始密码")
			return
		}
		ctx := context.WithValue(context.WithValue(r.Context(), userKey, u), sessionKey, hash)
		ctx = context.WithValue(ctx, recheckKey, func(ctx context.Context) (*store.User, error) { return s.Store.SessionUser(ctx, hash) })
		h(w, r.WithContext(ctx))
	}
}

// passwordChangeBlocks reports whether u still has the generated bootstrap
// password and r is a write other than changing it (logout needs no session).
func passwordChangeBlocks(u *store.User, r *http.Request) bool {
	return u.MustChangePassword && r.Method != http.MethodGet && r.Method != http.MethodHead &&
		r.URL.Path != "/api/auth/password"
}

func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return s.user(func(w http.ResponseWriter, r *http.Request) {
		u := currentUser(r)
		if u.Role != "admin" {
			writeError(w, http.StatusForbidden, "forbidden", "需要管理员权限")
			return
		}
		if u.MFASetupRequired && r.Method != http.MethodGet {
			writeError(w, http.StatusForbidden, "mfa_setup_required", "请先为账号开启双因素认证")
			return
		}
		h(w, r)
	})
}

func period() store.Period { return store.PeriodAt(time.Now()) }
