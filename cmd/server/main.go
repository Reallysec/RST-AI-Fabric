// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Command server runs the RST AI Fabric gateway, control-plane API and console.
package main

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	_ "time/tzdata" // timezone database for minimal images and Windows

	"github.com/reallysec/rst-ai-fabric/internal/alerts"
	"github.com/reallysec/rst-ai-fabric/internal/api"
	"github.com/reallysec/rst-ai-fabric/internal/autoscale"
	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/keyvault"
	"github.com/reallysec/rst-ai-fabric/internal/release"
	"github.com/reallysec/rst-ai-fabric/internal/store"
	"github.com/reallysec/rst-ai-fabric/internal/telemetry"
	"github.com/reallysec/rst-ai-fabric/internal/upgrade"
	"github.com/reallysec/rst-ai-fabric/web"
)

// Version is set at build time: -ldflags "-X main.Version=1.0.0".
var Version = "dev"

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a non-negative integer", key)
	}
	return n, nil
}

func main() {
	if len(os.Args) > 1 {
		if cmd := subcommands[os.Args[1]]; cmd != nil {
			cmd(os.Args[2:])
			return
		}
	}
	slog.SetDefault(slog.New(telemetry.LogHandler(slog.NewJSONHandler(os.Stdout, nil)))) // adds trace_id when tracing
	if err := run(); errors.Is(err, errHandedOver) {
		slog.Info(err.Error())
		os.Exit(1)
	} else if err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Budgets and daily reports follow local days; default to China time.
	tzName := env("RST_FABRIC_TIMEZONE", env("TZ", "Asia/Shanghai"))
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		return fmt.Errorf("RST_FABRIC_TIMEZONE: %w", err)
	}
	time.Local = loc
	queueTimeout, err := envInt("RST_FABRIC_QUEUE_TIMEOUT", 30)
	if err != nil {
		return err
	}
	retentionDays, err := envInt("RST_FABRIC_LOG_RETENTION_DAYS", 90)
	if err != nil {
		return err
	}
	trusted, err := gateway.ParseCIDRs(env("RST_FABRIC_TRUSTED_PROXIES", ""))
	if err != nil {
		return fmt.Errorf("RST_FABRIC_TRUSTED_PROXIES: %w", err)
	}

	databaseURL := env("RST_FABRIC_DATABASE_URL", "postgres://fabric:fabric@localhost:5432/fabric?sslmode=disable")
	httpSrv := &http.Server{
		Addr:              env("RST_FABRIC_LISTEN", ":8080"),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No WriteTimeout: streaming completions can run for minutes.
	}
	// Active/standby (ee/ha): a standby waits here, before migrations and any
	// state, so whatever runs below runs only on the active instance.
	haOn, err := pairWanted()
	if err != nil {
		return err
	}
	var pair pair // nil = no standby
	stopCtx := ctx
	if haOn {
		if pair, err = startPair(ctx, databaseURL, httpSrv); err != nil {
			if ctx.Err() != nil {
				return nil // a standby was stopped
			}
			return err
		}
		defer pair.Release() // no-op after the regular release below
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		defer cancel()
		defer context.AfterFunc(pair.Serving(), cancel)()
	}

	st, err := store.Open(ctx, databaseURL)
	if err != nil {
		return err
	}
	defer st.Close()
	if pair == nil {
		if err := st.CheckNoPair(ctx); err != nil {
			return err
		}
	} else if newer, err := st.UnknownMigrations(ctx); err != nil {
		return err
	} else if len(newer) > 0 {
		slog.Warn("the database was upgraded by a newer version; upgrade this gateway too", "migrations", newer)
	}
	if err := st.Migrate(ctx); err != nil {
		return err
	}
	if err := api.EnsureAdmin(ctx, st, os.Getenv("RST_FABRIC_ADMIN_PASSWORD")); err != nil {
		return err
	}

	lic, err := openLicense(ctx, st, haOn)
	if err != nil {
		return err
	}

	catalog := gateway.NewCatalog(st)
	recorder := gateway.NewRecorder(st)
	gw := gateway.New(catalog, recorder, st, time.Duration(queueTimeout)*time.Second, trusted)
	gw.Metrics.Version = Version
	gw.Nodes = st.ListNodes
	gw.LicenseLapsed = func() bool { return lic.Status().Lapsed() }
	for _, x := range extensions {
		if x.gateway != nil {
			x.gateway(gw, st, lic)
		}
	}
	tracer, warnings, err := telemetry.NewFromEnv(os.Getenv, Version)
	for _, w := range warnings {
		slog.Warn("tracing config", "warning", w)
	}
	if err != nil {
		slog.Warn("tracing disabled", "err", err) // observability must not stop the gateway
	} else if tracer != nil {
		gw.Tracer = tracer
		slog.Info("tracing enabled", "protocol", "http/json")
	}

	bg, cancelBG := context.WithCancel(context.Background())
	defer cancelBG()
	// The recorder outlives the other jobs: losing the active role ends them
	// at once, while usage waits for the database.
	recCtx, cancelRec := context.WithCancel(context.Background())
	defer cancelRec()
	recorderDone := make(chan struct{})
	go func() { recorder.Run(recCtx); close(recorderDone) }()
	go gw.Run(bg)
	agents := loadAgentBundle()
	srv := api.New(st, gw, lic, env("RST_FABRIC_COOKIE_SECURE", "false") == "true", trusted, api.SystemInfo{
		Version: Version, Timezone: loc.String(), LogRetentionDays: retentionDays, QueueTimeoutSeconds: queueTimeout,
		AgentVersion: agents.Version,
	})
	srv.Agents = agents
	// Encryption key for viewing API keys again: RST_FABRIC_SECRET_KEY, else a
	// key generated on first start into its own volume (docker-compose.yml).
	// Never in the database. Without it keys are shown once only.
	if box, src, err := keyvault.Load(os.Getenv("RST_FABRIC_SECRET_KEY"),
		env("RST_FABRIC_SECRET_KEY_FILE", "/var/lib/rst-ai-fabric/secrets/key-encryption.key")); err != nil {
		slog.Warn("API key encryption unavailable; keys can only be shown once", "err", err)
	} else {
		srv.Secrets, srv.SecretsSource = box, src
		slog.Info("API key encryption ready", "key", src)
	}
	if err := st.InterruptBenchmarks(ctx); err != nil {
		slog.Warn("close interrupted benchmarks", "err", err)
	}
	srv.Updates = updateChecker()
	go srv.Updates.Run(bg, 30*time.Second, 24*time.Hour)
	go srv.RunModelCatalog(bg, 45*time.Second, 24*time.Hour)
	// One-click upgrade: directory shared with the host updater (mounted by
	// docker-compose.yml); empty disables the feature.
	updaterDir, set := os.LookupEnv("RST_FABRIC_UPDATER_DIR")
	if !set {
		updaterDir = "/var/lib/rst-ai-fabric/updater"
	}
	srv.UpgradeDir = upgrade.Dir(strings.TrimSpace(updaterDir))
	go srv.RunUpgradeAudit(bg, 15*time.Second)
	if err := srv.LoadSettings(ctx); err != nil {
		return err
	}
	retentionKick := make(chan struct{}, 1)
	srv.RetentionChanged = func() {
		select {
		case retentionKick <- struct{}{}:
		default:
		}
	}
	go retention(bg, st, srv.RetentionDays, retentionKick)
	if err := srv.LoadSafety(ctx); err != nil {
		return err
	}
	if err := srv.LoadSSO(ctx); err != nil {
		return err
	}
	srv.Alerts = alerts.NewEngine(st, gw, lic, func() alerts.SMTP { return srv.SystemSettings().SMTP })
	mux := http.NewServeMux()
	var handover <-chan struct{} // nil = never
	if pair != nil {
		pair.Register(bg, srv, mux)
		handover = pair.Handover()
	}
	go srv.Alerts.Run(bg)
	srv.Autoscale = autoscale.New(st, gw, srv.Alerts)
	go srv.Autoscale.Run(bg)
	go srv.RunFailover(bg, 30*time.Second)
	gw.MCP = gateway.NewMCP(st, srv.Secrets)
	mcpDone := make(chan struct{})
	go func() { gw.MCP.Run(recCtx); close(mcpDone) }() // records calls, like the recorder
	stopBatches := gw.StartBatches(bg)

	gw.Register(mux)
	srv.Register(mux)
	for _, x := range extensions {
		if err := x.register(ctx, srv, mux); err != nil {
			return err
		}
		if x.run != nil {
			go x.run(bg)
		}
	}
	mux.HandleFunc("GET /healthz", healthz)
	mux.HandleFunc("GET /readyz", readyz)
	mux.Handle("GET /metrics", metricsAuth(os.Getenv("RST_FABRIC_METRICS_TOKEN"), gw.MetricsHandler()))
	mux.Handle("/", spa(web.FS()))

	httpSrv.RegisterOnShutdown(gw.MCP.CloseStreams) // or Shutdown would wait for open MCP streams
	var inflight atomic.Int64                       // requests being handled
	next := api.WithLang(mux)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		inflight.Add(1)
		defer inflight.Add(-1)
		next.ServeHTTP(w, r)
	})
	var failed <-chan error
	if pair != nil { // listening already
		defer context.AfterFunc(pair.Serving(), cancelBG)() // also while draining
		pair.Serve(handler)
		failed = pair.Failed()
		slog.Info("serving", "role", "active", "version", Version, "license", lic.Status().State, "timezone", loc.String())
	} else {
		httpSrv.Handler = handler
		errCh := make(chan error, 1)
		failed = errCh
		go func() {
			slog.Info("listening", "addr", httpSrv.Addr, "version", Version, "license", lic.Status().State, "timezone", loc.String())
			errCh <- httpSrv.ListenAndServe()
		}()
	}

	select {
	case err := <-failed:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		slog.Info("shutting down")
	case <-handover:
		slog.Info("switching over to the standby")
	}
	var lost error // non-nil: restart as standby
	switch {
	case pair == nil:
		endServing(httpSrv, &inflight, 30*time.Second, stopBatches)
	case pair.Serving().Err() != nil:
		cancelBG()                        // the batch worker too: another instance may go on with its lines
		drained(&inflight, 5*time.Second) // cut already
		pair.AwaitDatabase(stopCtx, st)
		lost = fmt.Errorf("lost the active role: %w", context.Cause(pair.Serving()))
		stopBatches()
	default:
		endServing(httpSrv, &inflight, pairDrain, stopBatches)
		select {
		case <-handover:
			lost = errHandedOver
			pair.AwaitDatabase(stopCtx, st) // it may have gone away during the drain
		default:
		}
	}
	cancelBG()
	cancelRec()
	<-recorderDone // flush pending usage logs
	<-mcpDone
	if pair != nil {
		pair.Release()
		pair.LimitExit() // closing connections to a lost database can block
	}
	traceCtx, cancelTrace := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelTrace()
	if err := gw.Tracer.Shutdown(traceCtx); err != nil { // flush pending spans (nil-safe)
		slog.Warn("trace flush", "err", err)
	}
	return lost
}

// updateChecker reads RST_FABRIC_UPDATE_URL: unset means the vendor default,
// set but empty disables every online update check (air-gapped installs).
func updateChecker() *release.Checker {
	u, set := os.LookupEnv("RST_FABRIC_UPDATE_URL")
	if !set {
		u = release.DefaultUpdateURL
	}
	u = strings.TrimSpace(u)
	c := &release.Checker{
		URL: u, Current: Version, OS: runtime.GOOS, Arch: runtime.GOARCH,
		Client:   release.NewHTTPClient(30 * time.Second), // proxy from environment, like the license client
		AllowDev: os.Getenv("RST_FABRIC_UPDATE_CHECK_DEV") == "1",
	}
	switch {
	case u == "":
		slog.Info("online update checks disabled (RST_FABRIC_UPDATE_URL is empty)")
	case !release.DefaultVerifier().HasKeys():
		slog.Warn("no release public key embedded; update checks will fail (see internal/release/keys)")
	}
	return c
}

// loadAgentBundle loads the signed agent binaries bundled into the image
// for node auto-update. Without them (unsigned build) nodes are not offered
// updates.
func loadAgentBundle() *release.AgentBundle {
	dir := env("RST_FABRIC_AGENT_BUNDLE_DIR", "/usr/local/share/rst-ai-fabric/agent")
	b, warns := release.LoadAgentBundle(dir, release.DefaultVerifier())
	for _, w := range warns {
		slog.Warn("agent bundle", "dir", dir, "err", w)
	}
	if b.Len() > 0 {
		slog.Info("agent auto-update available", "version", b.Version, "binaries", b.Len())
	}
	return b
}

// retention deletes request logs older than the configured number of days
// (0 = keep forever) every 6h, and right away when the console changes the
// setting (kick). days is read each time so a change applies without restart.
func retention(ctx context.Context, st *store.Store, days func() int, kick <-chan struct{}) {
	t := time.NewTicker(6 * time.Hour)
	defer t.Stop()
	for {
		if d := days(); d > 0 {
			n, err := st.DeleteLogsBefore(ctx, time.Now().AddDate(0, 0, -d))
			if err != nil && ctx.Err() == nil {
				slog.Error("log retention", "err", err, "deleted", n) // batches before the error stay deleted
			} else if n > 0 {
				slog.Info("log retention", "deleted", n, "days", d)
			}
		}
		if _, err := st.DeleteNodeMetricsBefore(ctx, time.Now().Add(-store.NodeMetricsRetention)); err != nil && ctx.Err() == nil {
			slog.Error("node metrics retention", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-kick:
		}
	}
}

// metricsAuth requires "Authorization: Bearer <token>" when a token is
// configured. Without one, /metrics is served only to direct loopback
// clients: per-model and per-upstream metrics are not public information,
// and a request relayed by a local reverse proxy (which would also arrive
// from loopback) carries forwarding headers and is refused.
func metricsAuth(token string, h http.Handler) http.Handler {
	if token == "" {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !directLoopback(r) {
				http.Error(w, "metrics are only served to localhost; set RST_FABRIC_METRICS_TOKEN to scrape remotely", http.StatusForbidden)
				return
			}
			h.ServeHTTP(w, r)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// spa serves the embedded console with index.html fallback for client routes.
func spa(fsys fs.FS) http.Handler {
	if fsys == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "console not embedded in this build; use the Vite dev server (web/) or build with -tags embedweb", http.StatusNotFound)
		})
	}
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if _, err := fs.Stat(fsys, p); err != nil {
			r = r.Clone(r.Context())
			r.URL.Path = "/"
		} else if strings.HasPrefix(p, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		files.ServeHTTP(w, r)
	})
}

func directLoopback(r *http.Request) bool {
	if r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" || r.Header.Get("Forwarded") != "" {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
