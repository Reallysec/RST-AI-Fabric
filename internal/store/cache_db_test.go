// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"testing"
	"time"
)

// Cache settings round-trip, and rows written without them have the cache off.
func TestModelCacheSettingsDB(t *testing.T) {
	st := openTestDB(t)
	ctx := context.Background()
	clean := func() {
		if _, err := st.DB.Exec(ctx, `DELETE FROM models WHERE id IN ('mdl_cache', 'mdl_nocache')`); err != nil {
			t.Fatal(err)
		}
	}
	clean()
	defer clean()
	m := &Model{ID: "mdl_cache", Name: "cache-settings", Enabled: true, Aliases: []string{}, CacheMode: "exact", CacheTTL: 600,
		Upstreams: []Upstream{{ID: "ups_cache", URL: "http://10.0.0.5:8000/v1", UpstreamModel: "q", Weight: 1, Enabled: true}}}
	if err := st.CreateModel(ctx, m); err != nil {
		t.Fatal(err)
	}
	m.CacheMode, m.CacheTTL = "reworded", 60
	if err := st.UpdateModel(ctx, m); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetModel(ctx, m.ID)
	if err != nil || got.CacheMode != "reworded" || got.CacheTTL != 60 {
		t.Fatalf("%v %+v", err, got)
	}
	if _, err := st.DB.Exec(ctx, `INSERT INTO models (id, name) VALUES ('mdl_nocache', 'nocache')`); err != nil {
		t.Fatal(err)
	}
	if got, err = st.GetModel(ctx, "mdl_nocache"); err != nil || got.CacheMode != "" || got.CacheTTL != 3600 {
		t.Fatalf("defaults: %v %+v", err, got)
	}
}

// A hit is logged with what it saved, charges nothing, and still counts as use of the key.
func TestCacheHitLogDB(t *testing.T) {
	st := openTestDB(t)
	ctx := context.Background()
	clean := func() {
		if _, err := st.DB.Exec(ctx, `DELETE FROM request_logs WHERE key_id = 'key_hit'; DELETE FROM usage_daily WHERE key_id = 'key_hit'; DELETE FROM api_keys WHERE id = 'key_hit'`); err != nil {
			t.Fatal(err)
		}
	}
	clean()
	defer clean()
	if _, err := st.DB.Exec(ctx, `INSERT INTO api_keys (id, name, key_hash, prefix, created_by, project_id) VALUES ('key_hit', 'h', 'hash_hit', 'sk', 'admin', 'prj_default')`); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	hit := RequestLog{CreatedAt: now, KeyID: "key_hit", ProjectID: "prj_default", Model: "m", StatusCode: 200, Cache: "reworded-hit", CacheTokens: 120}
	if err := st.InsertLogs(ctx, []RequestLog{hit}); err != nil {
		t.Fatal(err)
	}
	k, err := st.KeyByHash(ctx, "hash_hit")
	if err != nil || k.TokensUsed != 0 {
		t.Fatalf("key after a hit: %v %+v", err, k)
	}
	var used bool
	if err := st.DB.QueryRow(ctx, `SELECT last_used_at IS NOT NULL FROM api_keys WHERE id = 'key_hit'`).Scan(&used); err != nil || !used {
		t.Errorf("last_used_at set = %v, %v", used, err)
	}
	if err := st.InsertLogs(ctx, []RequestLog{{CreatedAt: now, KeyID: "key_hit", ProjectID: "prj_default", Model: "m", Upstream: "u", StatusCode: 200, PromptTokens: 100, CompletionTokens: 20}}); err != nil {
		t.Fatal(err)
	}
	f := LogFilter{Page: 1, PageSize: 10, KeyID: "key_hit"}
	logs, _, err := st.ListLogs(ctx, f)
	if err != nil || len(logs) != 2 || logs[0].Cache != "" || logs[1].Cache != "reworded-hit" || logs[1].CacheTokens != 120 {
		t.Fatalf("%v %+v", err, logs)
	}
	sum, err := st.SummarizeLogs(ctx, f)
	if err != nil || sum.CacheHits != 1 || sum.CacheTokens != 120 || sum.PromptTokens != 100 || sum.Requests != 2 {
		t.Fatalf("%v %+v", err, sum)
	}
}
