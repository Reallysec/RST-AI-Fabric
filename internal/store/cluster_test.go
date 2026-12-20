// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import "testing"

func TestHostOf(t *testing.T) {
	d := &Deployment{DeploymentSpec: DeploymentSpec{ID: "dep_ab"}}
	for name, tc := range map[string]struct {
		info NodeInfo
		want string
	}{
		"agent address":   {NodeInfo{}, "10.0.0.9"},
		"advertised":      {NodeInfo{AdvertiseHost: "gpu1"}, "gpu1"},
		"service":         {NodeInfo{Cluster: &ClusterInfo{Namespace: "models"}}, "rst-fabric-dep-ab.models.svc"},
		"node port":       {NodeInfo{AdvertiseHost: "10.1.1.1", Cluster: &ClusterInfo{NodePort: true}}, "10.1.1.1"},
		"not a host":      {NodeInfo{AdvertiseHost: "evil/x?"}, "10.0.0.9"},
		"not a namespace": {NodeInfo{Cluster: &ClusterInfo{Namespace: "evil.example:80/x?"}}, ""},
		"node port alone": {NodeInfo{Cluster: &ClusterInfo{NodePort: true}}, ""}, // a pod's address is of no use
	} {
		if got := (&Node{Address: tc.info.address("10.0.0.9")}).HostOf(d); got != tc.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestClusterFields(t *testing.T) {
	d := DeploymentSpec{Name: "a", Image: "vllm/vllm-openai:v1", Model: "org/m", ServedModelName: "m", Port: 8000, GPUs: "all", DesiredState: "running"}
	plain := d.Hash()
	for _, tc := range []struct {
		count int
		kind  string
		ok    bool
	}{{0, "", true}, {1, "", true}, {8, "NVIDIA-A100-SXM4-80GB", true}, {17, "", false}, {-1, "", false}, {0, "A100", false}, {1, "a b", false}, {1, "a,b=c", false}} {
		d.GPUCount, d.GPUType = tc.count, tc.kind
		if msg := d.Validate(); (msg == "") != tc.ok {
			t.Errorf("%d %q: %q", tc.count, tc.kind, msg)
		}
		if (d.Hash() == plain) != (tc.count == 0 && tc.kind == "" || tc.count < 1) {
			t.Errorf("%d %q: hash", tc.count, tc.kind)
		}
	}
}
