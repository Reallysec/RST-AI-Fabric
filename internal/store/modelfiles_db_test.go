// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestModelTaskValidate(t *testing.T) {
	ok := ModelTaskSpec{ID: "mft_1", Action: ModelTaskDownload, Source: ModelSourceHF, Model: "Qwen/Qwen2.5-7B-Instruct",
		Revision: "refs/pr/1", Image: "vllm/vllm-openai:v0.11.0", HFEndpoint: "https://hf-mirror.com", HFToken: "hf_abc"}
	if msg := ok.Validate(); msg != "" {
		t.Fatalf("valid task rejected: %s", msg)
	}
	for name, mut := range map[string]func(*ModelTaskSpec){
		"action":           func(s *ModelTaskSpec) { s.Action = "exec" },
		"source":           func(s *ModelTaskSpec) { s.Source = "s3" },
		"traversal":        func(s *ModelTaskSpec) { s.Model = "../x" },
		"absolute":         func(s *ModelTaskSpec) { s.Model = "/etc/passwd" },
		"dash":             func(s *ModelTaskSpec) { s.Model = "-x/y" },
		"revision dots":    func(s *ModelTaskSpec) { s.Revision = "a/../b" },
		"revision dash":    func(s *ModelTaskSpec) { s.Revision = "--force" },
		"image flag":       func(s *ModelTaskSpec) { s.Image = "--privileged" },
		"endpoint scheme":  func(s *ModelTaskSpec) { s.HFEndpoint = "file:///etc" },
		"endpoint newline": func(s *ModelTaskSpec) { s.HFEndpoint = "https://a\n-e X=1" },
		"token space":      func(s *ModelTaskSpec) { s.HFToken = "a b" },
	} {
		s := ok
		mut(&s)
		if s.Validate() == "" {
			t.Errorf("%s accepted", name)
		}
	}
}

// Tasks are queued once per node and model, report progress, end once (a late
// report cannot revive a canceled task), drop the token when they end, and
// the cache report round-trips.
func TestModelTasksDB(t *testing.T) {
	st := openTestDB(t)
	ctx := context.Background()
	if _, err := st.DB.Exec(ctx, `DELETE FROM nodes WHERE id IN ('node_mf1','node_mf2')`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"node_mf1", "node_mf2"} {
		if err := st.CreateNode(ctx, &Node{ID: id, Name: id, TokenHash: id + "-hash"}); err != nil {
			t.Fatal(err)
		}
	}
	task := func(id, node, model string) *ModelFileTask {
		return &ModelFileTask{ID: id, NodeID: node, Action: ModelTaskDownload, Source: ModelSourceHF, Model: model, HFToken: "hf_tok", CreatedBy: "admin"}
	}
	if err := st.CreateModelTask(ctx, task("mft_t1", "node_mf1", "Qwen/A")); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateModelTask(ctx, task("mft_t2", "node_mf1", "qwen/a")); !errors.Is(err, ErrModelTaskActive) {
		t.Fatalf("duplicate: %v", err)
	}
	if err := st.CreateModelTask(ctx, task("mft_t3", "node_mf2", "Qwen/A")); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateModelTask(ctx, task("mft_t4", "node_none", "Qwen/A")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown node: %v", err)
	}
	active, err := st.ActiveModelTasks(ctx, "node_mf1")
	if err != nil || len(active) != 1 || active[0].ID != "mft_t1" || active[0].HFToken != "hf_tok" {
		t.Fatalf("active = %+v, %v", active, err)
	}
	// Reports are scoped to the reporting node.
	if err := st.ReportModelTasks(ctx, "node_mf2", []ModelTaskStatus{{ID: "mft_t1", State: ModelTaskDone}}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReportModelTasks(ctx, "node_mf1", []ModelTaskStatus{{ID: "mft_t1", State: ModelTaskDownloading, Bytes: 1234}, {ID: "mft_t1", State: "bogus"}}); err != nil {
		t.Fatal(err)
	}
	got, _ := st.GetModelTask(ctx, "mft_t1")
	if got.State != ModelTaskDownloading || got.Bytes != 1234 || got.Final() {
		t.Fatalf("progress = %+v", got)
	}
	if err := st.ReportModelTasks(ctx, "node_mf1", []ModelTaskStatus{{ID: "mft_t1", State: ModelTaskFailed, Bytes: 2000, Message: "boom"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReportModelTasks(ctx, "node_mf1", []ModelTaskStatus{{ID: "mft_t1", State: ModelTaskDownloading}}); err != nil {
		t.Fatal(err)
	}
	got, _ = st.GetModelTask(ctx, "mft_t1")
	if got.State != ModelTaskFailed || got.Message != "boom" || got.FinishedAt == nil || got.HFToken != "" {
		t.Fatalf("final = %+v", got)
	}
	if active, _ = st.ActiveModelTasks(ctx, "node_mf1"); len(active) != 0 {
		t.Fatalf("finished task still active: %+v", active)
	}
	// Ended: a new task for the model can be queued.
	if err := st.CreateModelTask(ctx, task("mft_t2", "node_mf1", "Qwen/A")); err != nil {
		t.Fatal(err)
	}
	if c, err := st.CancelModelTask(ctx, "mft_t2"); err != nil || c.State != ModelTaskCanceled || c.HFToken != "" {
		t.Fatalf("cancel = %+v, %v", c, err)
	}
	if _, err := st.CancelModelTask(ctx, "mft_t2"); !errors.Is(err, ErrModelTaskFinal) {
		t.Fatalf("cancel twice: %v", err)
	}
	if _, err := st.CancelModelTask(ctx, "mft_nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cancel unknown: %v", err)
	}
	if list, err := st.ListModelTasks(ctx, "node_mf1"); err != nil || len(list) != 2 || list[0].ID != "mft_t2" {
		t.Fatalf("list = %+v, %v", list, err)
	}

	if c, err := st.GetModelCache(ctx, "node_mf1"); err != nil || c != nil {
		t.Fatalf("no report yet: %+v %v", c, err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	if err := st.SaveModelCache(ctx, "node_mf1", &ModelCache{ScannedAt: at, Models: []CachedModel{{Source: ModelSourceHF, Model: "Qwen/A", Bytes: 99, Complete: true}}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveModelCache(ctx, "node_mf1", &ModelCache{ScannedAt: at}); err != nil { // same scan: kept
		t.Fatal(err)
	}
	c, err := st.GetModelCache(ctx, "node_mf1")
	if err != nil || c == nil || len(c.Models) != 1 || c.Models[0].Bytes != 99 || !c.ScannedAt.Equal(at) {
		t.Fatalf("cache = %+v, %v", c, err)
	}
	// Deleting the node removes its tasks and cache.
	if err := st.DeleteNode(ctx, "node_mf1"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetModelTask(ctx, "mft_t2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("task kept: %v", err)
	}
}
