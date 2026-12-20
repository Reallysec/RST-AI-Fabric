// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"testing"
)

// Request options round-trip through create, read and update, and a model
// created without them follows the request and accepts every input.
func TestModelRequestOptionsDB(t *testing.T) {
	st := openTestDB(t)
	ctx := context.Background()
	if _, err := st.DB.Exec(ctx, `DELETE FROM models WHERE id IN ('mdl_opts', 'mdl_plain')`); err != nil {
		t.Fatal(err)
	}
	up := func(id string) []Upstream {
		return []Upstream{{ID: id, URL: "http://10.0.0.5:8000/v1", UpstreamModel: "qwen", Weight: 1, Enabled: true, Provider: "openai"}}
	}

	m := &Model{ID: "mdl_opts", Name: "opts-test", Enabled: true, Aliases: []string{}, Upstreams: up("ups_opts"),
		Thinking: "off", MaxTokensCap: 2048, BlockImage: true, RequestPrice: 0.25}
	if err := st.CreateModel(ctx, m); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetModel(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Thinking != "off" || got.MaxTokensCap != 2048 || !got.BlockImage || got.BlockAudio || got.RequestPrice != 0.25 {
		t.Fatalf("created: %+v", got)
	}

	got.Thinking, got.MaxTokensCap, got.BlockImage, got.BlockAudio, got.RequestPrice = "on", 0, false, true, 1.5
	if err := st.UpdateModel(ctx, got); err != nil {
		t.Fatal(err)
	}
	if got, err = st.GetModel(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	if got.Thinking != "on" || got.MaxTokensCap != 0 || got.BlockImage || !got.BlockAudio || got.RequestPrice != 1.5 {
		t.Fatalf("updated: %+v", got)
	}

	// Rows written without the new columns (as by older versions) get the defaults.
	if _, err := st.DB.Exec(ctx, `INSERT INTO models (id, name) VALUES ('mdl_plain', 'plain-test')`); err != nil {
		t.Fatal(err)
	}
	if got, err = st.GetModel(ctx, "mdl_plain"); err != nil {
		t.Fatal(err)
	}
	if got.Thinking != "" || got.MaxTokensCap != 0 || got.BlockImage || got.BlockAudio || got.RequestPrice != 0 {
		t.Fatalf("defaults: %+v", got)
	}
	if _, err := st.DB.Exec(ctx, `DELETE FROM models WHERE id IN ('mdl_opts', 'mdl_plain')`); err != nil {
		t.Fatal(err)
	}
}
