// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package alerts

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// An upstream that autoscaling stopped is unreachable on purpose: no
// "upstream down" alert. The same upstream in rotation does alert.
func TestParkedUpstreamDoesNotAlertDB(t *testing.T) {
	url := os.Getenv("RST_FABRIC_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("RST_FABRIC_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	clean := func() {
		_, _ = st.DB.Exec(ctx, `DELETE FROM models WHERE id='mdl_park'; DELETE FROM nodes WHERE id='node_park'; DELETE FROM alert_events; DELETE FROM alert_channels`)
	}
	clean()
	defer clean()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(st.CreateNode(ctx, &store.Node{ID: "node_park", Name: "park", TokenHash: "park"}))
	must(st.CreateDeployment(ctx, &store.Deployment{NodeID: "node_park", DeploymentSpec: store.DeploymentSpec{ID: "dep_park", Name: "park",
		Image: "vllm/vllm-openai:latest", Model: "m", ServedModelName: "m", Port: 18300, GPUs: "all", Args: []string{}, DesiredState: "stopped"}}))
	must(st.CreateModel(ctx, &store.Model{ID: "mdl_park", Name: "park", Enabled: true, Aliases: []string{},
		Upstreams: []store.Upstream{{ID: "ups_park", URL: "http://127.0.0.1:18300/v1", UpstreamModel: "m", Weight: 1, Enabled: true}}}))
	must(st.CreateReplica(ctx, &store.AutoscaleReplica{DeploymentID: "dep_park", ModelID: "mdl_park", UpstreamID: "ups_park",
		State: store.ReplicaStopped, StateSince: time.Now()}))

	gw := gateway.New(gateway.NewCatalog(st), gateway.NewRecorder(st), st, time.Second, nil)
	e := NewEngine(st, gw, nil, func() SMTP { return SMTP{} })
	alerts := func() (n int) {
		t.Helper()
		gw.Balancer.MarkFailed("ups_park", time.Now())
		e.checkUpstreams(ctx, DefaultRules(), time.Now())
		must(st.DB.QueryRow(ctx, `SELECT count(*) FROM alert_events WHERE kind='upstream_down'`).Scan(&n))
		return n
	}
	if n := alerts(); n != 0 {
		t.Fatalf("%d alerts for a stopped replica", n)
	}
	must(st.DeleteReplica(ctx, "dep_park"))
	gw.Catalog.Invalidate()
	if n := alerts(); n != 1 {
		t.Fatalf("%d alerts for an upstream in rotation", n)
	}
}
