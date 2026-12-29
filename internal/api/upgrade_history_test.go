// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/release"
	"github.com/reallysec/rst-ai-fabric/internal/upgrade"
)

var t0 = time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)

func knownNotes(versions ...string) []release.VersionNotes {
	set := release.NotesSet{}
	for _, v := range versions {
		set.Add(v+".zh.md", []byte("说明 "+v))
	}
	return set.List()
}

func listed(v []release.NotesView) string {
	var s []string
	for _, n := range v {
		s = append(s, n.Version)
	}
	return strings.Join(s, " ")
}

func job(id, from, to, state string) *upgrade.Job {
	j := &upgrade.Job{ID: id, Source: "online", From: from, To: to, State: state, RequestedBy: "admin", StartedAt: t0}
	if state != upgrade.StateRunning {
		end := t0.Add(time.Minute)
		j.FinishedAt = &end
	}
	return j
}

func TestUpgradeHistoryFreshInstall(t *testing.T) {
	var h upgradeHistory
	if !h.observe("1.5.0", nil, false, true, t0) || h.observe("1.5.0", nil, false, true, t0) {
		t.Fatal("version not recorded once")
	}
	r := h.response("1.5.0", knownNotes("1.6.0", "1.5.0", "1.4.1", "1.4.0", "1.3.0"), false)
	if len(r.Items) != 0 || r.Notice != nil || listed(r.Recent) != "1.5.0 1.4.1 1.4.0" {
		t.Fatalf("%+v", r)
	}
}

func TestUpgradeHistoryAcrossVersions(t *testing.T) {
	h := upgradeHistory{Version: "1.4.1", Records: []upgradeRecord{{ID: "a", From: "1.4.1", To: "1.6.0", State: "running", StartedAt: t0}}}
	known := knownNotes("1.6.0", "1.5.0", "1.4.1")
	// The new version starts while the helper still checks its health.
	h.observe("1.6.0", job("a", "1.4.1", "1.6.0", "running"), false, true, t0)
	if r := h.response("1.6.0", known, false); len(r.Items) != 1 || r.Items[0].State != "running" || r.Notice != nil {
		t.Fatalf("%+v", r)
	}
	h.observe("1.6.0", job("a", "1.4.1", "1.6.0", "succeeded"), false, true, t0)
	r := h.response("1.6.0", known, false)
	if len(r.Items) != 1 || listed(r.Items[0].Versions) != "1.6.0 1.5.0" || r.Items[0].Running != "1.6.0" || len(r.Recent) != 0 {
		t.Fatalf("%+v", r)
	}
	if r.Notice == nil || r.Notice.From != "1.4.1" || listed(r.Notice.Versions) != "1.6.0 1.5.0" {
		t.Fatalf("%+v", r.Notice)
	}
	// A second upgrade before anybody looked: one notice for both.
	h.observe("1.7.0", job("a", "1.4.1", "1.6.0", "succeeded"), false, true, t0.Add(time.Hour))
	r = h.response("1.7.0", known, false)
	if len(r.Items) != 2 || r.Items[0].Source != sourceManual || r.Notice == nil || r.Notice.From != "1.4.1" || r.Notice.To != "1.7.0" {
		t.Fatalf("%+v", r)
	}
	h.Records[0].Acked = true
	if r = h.response("1.7.0", known, false); r.Notice != nil {
		t.Fatalf("%+v", r.Notice)
	}
}

func TestUpgradeHistoryRolledBack(t *testing.T) {
	// The restored database has the record written before the backup.
	h := upgradeHistory{Version: "1.4.1", Records: []upgradeRecord{{ID: "a", From: "1.4.1", To: "1.5.0", State: "running", StartedAt: t0, Notes: knownNotes("1.5.0")}}}
	j := job("a", "1.4.1", "1.5.0", "rolled_back")
	j.Error = "not healthy"
	h.observe("1.4.1", j, false, true, t0)
	r := h.response("1.4.1", knownNotes("1.4.1"), false)
	it := r.Items[0]
	if len(r.Items) != 1 || it.State != "rolled_back" || it.Running != "1.4.1" || it.Error != "not healthy" || it.Versions[0].Notes != "说明 1.5.0" || r.Notice != nil {
		t.Fatalf("%+v", r)
	}
	// Then by hand: a new record.
	if h.observe("1.5.0", j, false, true, t0); len(h.Records) != 2 || h.Records[0].Source != sourceManual {
		t.Fatalf("%+v", h.Records)
	}
}

func TestUpgradeHistoryFirstVersionWithHistory(t *testing.T) {
	// The gateway that started the upgrade kept no history.
	var h upgradeHistory
	h.observe("1.4.1", job("a", "1.3.0", "1.4.1", "running"), false, true, t0)
	h.observe("1.4.1", job("a", "1.3.0", "1.4.1", "succeeded"), false, true, t0)
	r := h.response("1.4.1", knownNotes("1.4.1", "1.4.0", "1.3.0"), false)
	if len(r.Items) != 1 || listed(r.Items[0].Versions) != "1.4.1 1.4.0" || r.Notice == nil {
		t.Fatalf("%+v", r)
	}
	// Upgraded by hand after an older one-click upgrade: nothing to tell.
	h = upgradeHistory{}
	h.observe("1.4.1", job("a", "1.2.0", "1.3.0", "succeeded"), false, true, t0)
	if len(h.Records) != 0 {
		t.Fatalf("%+v", h.Records)
	}
}

func TestUpgradeHistoryLimitsAndEdges(t *testing.T) {
	h := upgradeHistory{Version: "1.0.0"}
	for _, v := range []string{"1.1.0", "1.2.0", "1.3.0", "1.4.0"} {
		h.observe(v, nil, false, true, t0)
	}
	if r := h.response("1.4.0", nil, false); len(r.Items) != 3 || r.Items[0].To != "1.4.0" || r.Items[2].To != "1.2.0" || r.Items[0].Versions[0].Notes != "" {
		t.Fatalf("%+v", r)
	}
	// The older gateway of a pair starts again: neither a downgrade nor an upgrade.
	if h.observe("1.3.0", nil, false, false, t0) || h.observe("1.4.0", nil, false, false, t0) {
		t.Fatal("pair changed the history")
	}
	// A request the helper never took.
	h.add(upgradeRecord{ID: "x", From: "1.4.0", To: "1.5.0", State: "running", StartedAt: t0})
	if h.observe("1.4.0", nil, false, true, t0.Add(time.Minute)) || h.observe("1.4.0", nil, true, true, t0.Add(time.Hour)) {
		t.Fatal("gave up too early")
	}
	if h.observe("1.4.0", nil, false, true, t0.Add(time.Hour)); h.Records[0].State != "failed" || h.Records[0].Running != "1.4.0" {
		t.Fatalf("%+v", h.Records[0])
	}
	if h.observe("dev", nil, false, true, t0) {
		t.Fatal("development build recorded")
	}
}
