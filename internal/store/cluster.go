// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"regexp"
	"strings"
)

// ClusterInfo is set in NodeInfo when the node is a Kubernetes cluster: its
// agent runs in the cluster and turns each deployment into a workload there.
type ClusterInfo struct {
	Version   string `json:"version"` // of Kubernetes
	Namespace string `json:"namespace"`
	// NodePort: models are reached on AdvertiseHost and the deployment's port.
	// Otherwise by the name of their service, from inside the cluster only.
	NodePort bool `json:"node_port,omitempty"`
	// Cache is where downloaded models are kept: pvc, host or none (they are
	// downloaded again whenever the pod is replaced).
	Cache string `json:"cache"`
	// GPUs is empty when the agent may not list the cluster's nodes.
	GPUs []GPUPool `json:"gpus"`
}

// GPUPool is the cluster's GPUs of one kind.
type GPUPool struct {
	Type      string `json:"type"` // the nvidia.com/gpu.product label, "" = not labelled
	MemoryMiB int    `json:"memory_mib,omitempty"`
	Nodes     int    `json:"nodes"`
	Count     int    `json:"count"`
	// PerNode is the most GPUs one node has: a deployment cannot use more.
	PerNode int `json:"per_node"`
}

// maxGPUCount bounds the GPUs of one pod, which runs on one machine.
const maxGPUCount = 16

// reLabelValue is what Kubernetes accepts as the value of a label.
var reLabelValue = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9_.-]{0,61}[A-Za-z0-9])?$`)

func (d DeploymentSpec) validateCluster() string {
	switch {
	case d.GPUCount < 0 || d.GPUCount > maxGPUCount:
		return "GPU 数量需在 1–16 之间"
	case d.GPUType != "" && (d.GPUCount == 0 || !reLabelValue.MatchString(d.GPUType)):
		return "GPU 型号格式不正确"
	}
	return ""
}

// WorkloadName is the name of a deployment's objects in a cluster. It does not
// depend on the deployment's name, which can be changed.
func WorkloadName(deploymentID string) string {
	return "rst-fabric-" + strings.ToLower(strings.ReplaceAll(deploymentID, "_", "-"))
}

// HostOf is the address at which the gateway reaches d on n, "" if unknown.
func (n *Node) HostOf(d *Deployment) string {
	if rest, ok := strings.CutPrefix(n.Address, "*."); ok {
		return WorkloadName(d.ID) + "." + rest
	}
	return n.Address
}
