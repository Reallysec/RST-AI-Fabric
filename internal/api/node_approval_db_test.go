// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// A node token must not be enough to become a target for models or to point the
// gateway at another address: what changes after the first report waits for an
// administrator.
func TestNodeApprovalDB(t *testing.T) {
	st, s := auditDB(t)
	ctx := context.Background()
	clean := func() { _, _ = st.DB.Exec(ctx, `DELETE FROM nodes WHERE id LIKE 'node_appr%'`) }
	clean()
	t.Cleanup(clean)
	for _, id := range []string{"node_appr_a", "node_appr_b"} {
		if err := st.CreateNode(ctx, &store.Node{ID: id, Name: id, TokenHash: gateway.HashKey("fnd_" + id)}); err != nil {
			t.Fatal(err)
		}
	}
	beat := func(token, info string) (int, map[string]any) {
		r := httptest.NewRequest(http.MethodPost, "/api/agent/heartbeat", strings.NewReader(`{"hostname":"h","info":`+info+`}`))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		s.agentHeartbeat(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	post := func(h http.HandlerFunc, id, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		h(w, r)
		return w
	}
	node := func(id string) *store.Node {
		t.Helper()
		n, err := st.GetNode(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	const managed = `{"manage":true,"advertise_host":"10.0.0.5","engines":["vllm"]}`

	// A new node is taken as it first reports, without another step.
	if _, out := beat("fnd_node_appr_a", managed); out["deployments"] == nil && !node("node_appr_a").Info.Manage {
		t.Fatalf("first report of a managed node: %v", out)
	}
	// Another address: still managed, at the old one.
	beat("fnd_node_appr_a", `{"manage":true,"advertise_host":"169.254.169.254"}`)
	if i := node("node_appr_a"); !i.Info.Manage || i.Address != "10.0.0.5" || i.Info.Pending == nil || i.Info.Pending.Address != "169.254.169.254" {
		t.Fatalf("new address: %+v", i)
	}
	// Nor does it help to give up management, or to call itself a cluster.
	beat("fnd_node_appr_a", `{"manage":false,"advertise_host":"169.254.169.254"}`)
	if i := node("node_appr_a"); i.Address != "10.0.0.5" {
		t.Fatalf("address of a node that is no longer managed: %+v", i)
	}
	beat("fnd_node_appr_a", `{"manage":true,"cluster":{"namespace":"evil"}}`)
	if i := node("node_appr_a"); i.Address != "10.0.0.5" || i.Info.Pending == nil || i.Info.Pending.Address != "*.evil.svc" {
		t.Fatalf("turned into a cluster: %+v", i)
	}
	// Going back leaves nothing to approve.
	beat("fnd_node_appr_a", managed)
	if i := node("node_appr_a"); i.Info.Pending != nil || !i.Info.Manage {
		t.Fatalf("back to the approved state: %+v", i)
	}

	// A monitored node that claims to take models gets none, whatever else it says.
	beat("fnd_node_appr_b", `{"gpus":[]}`)
	_, out := beat("fnd_node_appr_b", `{"manage":true,"advertise_host":"10.0.0.6","model_files":true,"engines":["vllm"]}`)
	if _, ok := out["deployments"]; ok || out["model_tasks"] != nil {
		t.Fatalf("specs handed to an unapproved node: %v", out)
	}
	i := node("node_appr_b")
	if i.Info.Manage || i.Info.Pending == nil || refuseEngine(i.Info, &store.Deployment{}) == "" {
		t.Fatalf("unapproved node: %+v", i)
	}
	// Only what was shown can be accepted, and it holds from then on.
	if w := post(s.approveNode, "node_appr_b", `{"address":"10.0.0.7"}`); w.Code != http.StatusConflict {
		t.Fatalf("approved something else: %d %s", w.Code, w.Body)
	}
	if w := post(s.approveNode, "node_appr_b", `{"address":"10.0.0.6"}`); w.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", w.Code, w.Body)
	}
	if i := node("node_appr_b"); !i.Info.Manage || i.Address != "10.0.0.6" || i.Info.Pending != nil {
		t.Fatalf("after approval: %+v", i)
	}
	if _, out = beat("fnd_node_appr_b", `{"manage":true,"advertise_host":"10.0.0.6"}`); !node("node_appr_b").Info.Manage {
		t.Fatalf("heartbeat after approval: %v", out)
	}
	// The agent cannot say itself that nothing is pending, nor name a URL.
	beat("fnd_node_appr_b", `{"manage":true,"advertise_host":"evil/x?","pending":null}`)
	if i := node("node_appr_b"); i.Address != "10.0.0.6" || i.Info.Pending == nil || i.Info.Pending.Address != "192.0.2.1" {
		t.Fatalf("invalid address: %+v", i)
	}

	// Without an advertised address the one it first reported from is kept.
	if err := st.CreateNode(ctx, &store.Node{ID: "node_appr_c", Name: "node_appr_c", TokenHash: "node_appr_c"}); err != nil {
		t.Fatal(err)
	}
	for _, ip := range []string{"10.0.0.8", "10.6.6.6"} {
		if _, err := st.ReportNode(ctx, "node_appr_c", "h", ip, store.NodeInfo{Manage: true}); err != nil {
			t.Fatal(err)
		}
	}
	if i := node("node_appr_c"); i.HostOf(&store.Deployment{}) != "10.0.0.8" || i.AgentIP != "10.6.6.6" || i.Info.Pending == nil {
		t.Fatalf("other agent address: %+v", i)
	}

	w := post(s.regenerateNodeToken, "node_appr_b", "")
	var tok struct{ Token string }
	if err := json.Unmarshal(w.Body.Bytes(), &tok); err != nil || w.Code != http.StatusOK {
		t.Fatalf("token: %d %s", w.Code, w.Body)
	}
	if c, _ := beat("fnd_node_appr_b", `{}`); c != http.StatusUnauthorized {
		t.Fatalf("old token: %d", c)
	}
	if c, _ := beat(tok.Token, `{}`); c != http.StatusOK {
		t.Fatalf("new token: %d", c)
	}
}
