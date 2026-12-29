// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/release"
	"github.com/reallysec/rst-ai-fabric/internal/upgrade"
)

func TestUpgradeHistoryDB(t *testing.T) {
	st, _ := auditDB(t)
	s, d, _ := upgradeServer(t)
	s.Store = st
	ctx := context.Background()
	get := func(english bool) (r upgradeHistoryResponse) {
		t.Helper()
		w := httptest.NewRecorder()
		if english {
			s.getUpgradeHistory(&langWriter{ResponseWriter: w}, httptest.NewRequest("GET", "/", nil))
		} else {
			s.getUpgradeHistory(w, httptest.NewRequest("GET", "/", nil))
		}
		if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return r
	}
	if r := get(false); len(r.Items) != 0 || len(r.Recent) != 1 || r.Notice != nil {
		t.Fatalf("fresh: %+v", r)
	}

	// The record and the notes from the package are stored before the request.
	req := &upgrade.Request{ID: upgrade.NewID(), Source: "offline", Version: "1.2.2", RequestedBy: "admin", RequestedAt: t0}
	s.recordUpgradeStart(ctx, req, &upgradeResponse{Upload: &uploadInfo{Version: "1.2.2", Notes: []release.VersionNotes{{Version: "1.2.2", NotesZh: "包里的说明"}}}})
	j := job(req.ID, "1.2.0", "1.2.2", "running")
	heartbeat(t, d, j)
	if r := get(false); len(r.Items) != 1 || r.Items[0].State != "running" {
		t.Fatalf("%+v", r)
	}
	heartbeat(t, d, job(req.ID, "1.2.0", "1.2.2", "succeeded"))
	s.System.Version = "1.2.2"
	r := get(true)
	if r.Notice == nil || listed(r.Notice.Versions) != "1.2.2 1.2.1" || !strings.Contains(r.Items[0].Versions[0].Notes, "Upgrade notes") {
		t.Fatalf("%+v", r)
	}

	ack := func(version string) {
		w := httptest.NewRecorder()
		q := httptest.NewRequest("POST", "/", strings.NewReader(`{"version":"`+version+`"}`))
		q.Header.Set("Content-Type", "application/json")
		if s.ackUpgrade(w, q); w.Code != 204 {
			t.Fatalf("ack: %d %s", w.Code, w.Body)
		}
	}
	if ack("1.2.1"); get(false).Notice == nil {
		t.Fatal("a stale page ended the notice")
	}
	if ack("1.2.2"); get(false).Notice != nil {
		t.Fatal("notice shown again")
	}
	s.recordUpgradeStart(ctx, &upgrade.Request{ID: "gone", Version: "1.2.3"}, &upgradeResponse{})
	s.dropUpgradeRecord(ctx, "gone")
	if r := get(false); len(r.Items) != 1 {
		t.Fatalf("%+v", r)
	}
}
