// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package telemetry

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultServiceName is service.name when OTEL_SERVICE_NAME is unset.
const DefaultServiceName = "rst-ai-fabric"

// Config is the tracing setup derived from OTEL_* environment variables.
type Config struct {
	Enabled  bool
	Endpoint string // full traces URL
	Headers  map[string]string
	Timeout  time.Duration
	Resource []Attr
	Sampler  Sampler
	Batch    BatchOptions
}

func first(getenv func(string) string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// parseKV parses the comma-separated key=value lists used by
// OTEL_EXPORTER_OTLP_HEADERS and OTEL_RESOURCE_ATTRIBUTES; values are
// percent-decoded. Bad entries are reported by key only (values may be secret).
func parseKV(s, envName string, warn func(string)) [][2]string {
	var out [][2]string
	for _, item := range strings.Split(s, ",") {
		if strings.TrimSpace(item) == "" {
			continue
		}
		k, v, ok := strings.Cut(item, "=")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			warn(fmt.Sprintf("%s: ignoring malformed entry without key=value", envName))
			continue
		}
		dk, err1 := url.PathUnescape(k)
		dv, err2 := url.PathUnescape(strings.TrimSpace(v))
		if err1 != nil || err2 != nil {
			warn(fmt.Sprintf("%s: ignoring entry %q with invalid percent-encoding", envName, k))
			continue
		}
		out = append(out, [2]string{dk, dv})
	}
	return out
}

func envMillis(getenv func(string) string, warn func(string), def time.Duration, keys ...string) time.Duration {
	for _, k := range keys {
		v := strings.TrimSpace(getenv(k))
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			warn(fmt.Sprintf("%s must be a positive number of milliseconds; using the default", k))
			return def
		}
		return time.Duration(n) * time.Millisecond
	}
	return def
}

func envPositive(getenv func(string) string, warn func(string), key string, def int) int {
	v := strings.TrimSpace(getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		warn(fmt.Sprintf("%s must be a positive integer; using %d", key, def))
		return def
	}
	return n
}

// ConfigFromEnv reads the standard OTEL_* variables. Tracing is enabled only
// when a traces endpoint is configured and the SDK is not disabled. Warnings
// describe settings that were ignored or replaced; err means the endpoint is
// unusable (tracing is then off).
func ConfigFromEnv(getenv func(string) string, version string) (cfg Config, warnings []string, err error) {
	warn := func(s string) { warnings = append(warnings, s) }
	if strings.EqualFold(strings.TrimSpace(getenv("OTEL_SDK_DISABLED")), "true") {
		return cfg, warnings, nil
	}
	switch exp := strings.ToLower(first(getenv, "OTEL_TRACES_EXPORTER")); exp {
	case "", "otlp":
	case "none":
		return cfg, warnings, nil
	default:
		warn(fmt.Sprintf("OTEL_TRACES_EXPORTER %q is not supported; using otlp", exp))
	}

	if ep := first(getenv, "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"); ep != "" {
		cfg.Endpoint = ep // signal-specific endpoints are used as is
	} else if base := first(getenv, "OTEL_EXPORTER_OTLP_ENDPOINT"); base != "" {
		cfg.Endpoint = strings.TrimRight(base, "/") + "/v1/traces"
	} else {
		return cfg, warnings, nil
	}
	u, perr := url.Parse(cfg.Endpoint)
	if perr != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Config{}, warnings, fmt.Errorf("OTLP traces endpoint %q must be an http(s) URL", cfg.Endpoint)
	}

	if p := strings.ToLower(first(getenv, "OTEL_EXPORTER_OTLP_TRACES_PROTOCOL", "OTEL_EXPORTER_OTLP_PROTOCOL")); p != "" && p != "http/json" {
		warn(fmt.Sprintf("OTLP protocol %q is not supported; exporting with http/json instead (point the endpoint at the collector's OTLP/HTTP port, usually 4318)", p))
	}

	cfg.Headers = map[string]string{}
	for _, key := range []string{"OTEL_EXPORTER_OTLP_HEADERS", "OTEL_EXPORTER_OTLP_TRACES_HEADERS"} { // signal-specific wins
		for _, kv := range parseKV(getenv(key), key, warn) {
			cfg.Headers[http.CanonicalHeaderKey(kv[0])] = kv[1]
		}
	}
	cfg.Timeout = envMillis(getenv, warn, 10*time.Second, "OTEL_EXPORTER_OTLP_TRACES_TIMEOUT", "OTEL_EXPORTER_OTLP_TIMEOUT")

	res := map[string]string{}
	var order []string
	set := func(k, v string) {
		if _, ok := res[k]; !ok {
			order = append(order, k)
		}
		res[k] = v
	}
	set("service.name", DefaultServiceName)
	if version != "" {
		set("service.version", version)
	}
	set("telemetry.sdk.name", "rst-ai-fabric")
	set("telemetry.sdk.language", "go")
	for _, kv := range parseKV(getenv("OTEL_RESOURCE_ATTRIBUTES"), "OTEL_RESOURCE_ATTRIBUTES", warn) {
		set(kv[0], kv[1])
	}
	if n := first(getenv, "OTEL_SERVICE_NAME"); n != "" {
		set("service.name", n)
	}
	for _, k := range order {
		cfg.Resource = append(cfg.Resource, String(k, res[k]))
	}

	s, w := SamplerFromEnv(getenv("OTEL_TRACES_SAMPLER"), getenv("OTEL_TRACES_SAMPLER_ARG"))
	if w != "" {
		warn(w)
	}
	cfg.Sampler = s
	cfg.Batch = BatchOptions{
		QueueSize: envPositive(getenv, warn, "OTEL_BSP_MAX_QUEUE_SIZE", 2048),
		BatchSize: envPositive(getenv, warn, "OTEL_BSP_MAX_EXPORT_BATCH_SIZE", 512),
		Interval:  envMillis(getenv, warn, 5*time.Second, "OTEL_BSP_SCHEDULE_DELAY"),
	}
	cfg.Enabled = true
	return cfg, warnings, nil
}

// NewFromEnv returns a running tracer configured from the environment, or
// nil (tracing disabled, zero overhead) when no endpoint is set.
func NewFromEnv(getenv func(string) string, version string) (*Tracer, []string, error) {
	cfg, warnings, err := ConfigFromEnv(getenv, version)
	if err != nil || !cfg.Enabled {
		return nil, warnings, err
	}
	exp := &OTLPExporter{URL: cfg.Endpoint, Headers: cfg.Headers, Timeout: cfg.Timeout, Resource: cfg.Resource,
		Version: version, Client: &http.Client{}}
	return NewTracer(cfg.Sampler, exp, cfg.Batch), warnings, nil
}
