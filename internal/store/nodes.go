// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// GPU is one accelerator reported by the agent.
type GPU struct {
	Index       int     `json:"index"`
	Name        string  `json:"name"`
	UUID        string  `json:"uuid"`
	Utilization float64 `json:"utilization"` // %, instantaneous
	// UtilizationAvg is the mean of the last minute (agent 1.2.7+, sampled
	// every 2 s); the charts use it when present.
	UtilizationAvg *float64 `json:"utilization_avg_1m,omitempty"`
	MemoryUsed     float64  `json:"memory_used_mib"`
	MemoryTotal    float64  `json:"memory_total_mib"`
	Temperature    float64  `json:"temperature_c"`
	PowerDraw      float64  `json:"power_w"`

	// Extended telemetry (agent 1.1+). Pointers are nil when the GPU or
	// driver does not report the value (e.g. no fan on passively cooled
	// data-center cards, no ECC on consumer cards).
	PowerLimit *float64     `json:"power_limit_w,omitempty"`
	FanPct     *float64     `json:"fan_pct,omitempty"`
	ECCErrors  *int64       `json:"ecc_errors,omitempty"` // uncorrected, since driver load
	SMClock    float64      `json:"sm_clock_mhz,omitempty"`
	SMClockMax float64      `json:"sm_clock_max_mhz,omitempty"`
	MemClock   float64      `json:"mem_clock_mhz,omitempty"`
	PState     string       `json:"pstate,omitempty"`
	PCIe       string       `json:"pcie,omitempty"` // e.g. "Gen4 x16"
	Processes  []GPUProcess `json:"processes,omitempty"`

	// MIG lists the GPU's NVIDIA MIG slices (agent 1.2.24+). A GPU with MIG
	// enabled runs containers only on its slices, not as a whole.
	MIG []MIGDevice `json:"mig,omitempty"`
}

// MIGDevice is one MIG slice of a GPU.
type MIGDevice struct {
	ID        string  `json:"id"`      // GPU:instance as deployments select it, e.g. "0:1"
	Profile   string  `json:"profile"` // e.g. "3g.20gb"
	UUID      string  `json:"uuid"`
	MemoryMiB float64 `json:"memory_mib"` // from the profile
}

// GPUProcess is a compute process holding GPU memory.
type GPUProcess struct {
	PID       int     `json:"pid"`
	Name      string  `json:"name"`
	MemoryMiB float64 `json:"memory_mib"`
}

// Disk is a filesystem the agent watches (root, Docker data, model cache).
type Disk struct {
	Path       string `json:"path"`
	TotalBytes uint64 `json:"total_bytes"`
	FreeBytes  uint64 `json:"free_bytes"`
}

// NodeInfo is the agent's latest report.
type NodeInfo struct {
	OS           string  `json:"os"`
	Arch         string  `json:"arch"`
	AgentVersion string  `json:"agent_version"`
	Driver       string  `json:"driver_version"`
	CPUs         int     `json:"cpus"`
	Load1        float64 `json:"load1"`
	MemTotalMiB  float64 `json:"mem_total_mib"`
	MemAvailMiB  float64 `json:"mem_available_mib"`
	GPUs         []GPU   `json:"gpus"`

	// Host details (agent 1.1+, Linux).
	OSName        string  `json:"os_name,omitempty"` // /etc/os-release PRETTY_NAME
	Kernel        string  `json:"kernel,omitempty"`
	CPUModel      string  `json:"cpu_model,omitempty"`
	CUDA          string  `json:"cuda_version,omitempty"`
	GPUVendor     string  `json:"gpu_vendor,omitempty"` // "amd" (agent 1.2.24+); "" is NVIDIA
	ROCm          string  `json:"rocm_version,omitempty"`
	UptimeSeconds float64 `json:"uptime_seconds,omitempty"`
	Load5         float64 `json:"load5,omitempty"`
	Load15        float64 `json:"load15,omitempty"`
	Disks         []Disk  `json:"disks,omitempty"`

	Error string `json:"error,omitempty"` // e.g. nvidia-smi unavailable

	// Remote management capability (RST_FABRIC_AGENT_MANAGE=1 on the node).
	Manage        bool     `json:"manage"`
	Docker        string   `json:"docker,omitempty"` // docker server version, "" if unavailable
	AllowedImages []string `json:"allowed_images,omitempty"`
	AdvertiseHost string   `json:"advertise_host,omitempty"` // address the gateway should use for this node
	Engines       []string `json:"engines,omitempty"`        // see Runs
	Loras         bool     `json:"loras,omitempty"`          // the agent starts LoRA adapters
	ModelFiles    bool     `json:"model_files,omitempty"`    // the agent reports its model cache and runs model file tasks

	Cluster *ClusterInfo `json:"cluster,omitempty"` // the node is a Kubernetes cluster

	// Pending is set by the gateway, never by the agent.
	Pending *PendingApproval `json:"pending,omitempty"`
}

// PendingApproval is what an agent reports and an administrator has not
// accepted yet: remote management on a node that had none, or models reached at
// another address. Until then Manage stays off, or Node.Address as it was.
type PendingApproval struct {
	Address string `json:"address"`
}

var (
	reHost      = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,251}[A-Za-z0-9])?$`)
	reNamespace = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// validHost: a host name or IP address, which becomes part of upstream URLs.
func validHost(h string) bool {
	return reHost.MatchString(h) || net.ParseIP(strings.Trim(h, "[]")) != nil
}

// address is where the gateway reaches the models of a node that reports i from
// ip, in the form of Node.Address. It is "" when the report names none.
func (i *NodeInfo) address(ip string) string {
	c := i.Cluster
	switch {
	case c != nil && !c.NodePort:
		if !reNamespace.MatchString(c.Namespace) {
			return ""
		}
		return "*." + c.Namespace + ".svc"
	case i.AdvertiseHost != "" && validHost(i.AdvertiseHost):
		return i.AdvertiseHost
	case c != nil: // a pod's address is of no use
		return ""
	}
	return ip
}

type Node struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	TokenHash string `json:"-"`
	Hostname  string `json:"hostname"`
	AgentIP   string `json:"agent_ip"`
	// Address is where the gateway reaches the node's models; "*" stands for a
	// deployment's service in a cluster. On a managed node only an administrator
	// changes it, see PendingApproval.
	Address    string            `json:"address"`
	Info       NodeInfo          `json:"info"`
	Labels     map[string]string `json:"labels"` // set by the admin, see Placement
	LastSeenAt *time.Time        `json:"last_seen_at"`
	Online     bool              `json:"online"` // computed: seen within 60s
	CreatedAt  time.Time         `json:"created_at"`
}

const nodeCols = `id, name, token_hash, hostname, agent_ip, approved_host, info, last_seen_at, created_at, labels`

func scanNode(row pgx.Row) (*Node, error) {
	var n Node
	var info, labels []byte
	err := row.Scan(&n.ID, &n.Name, &n.TokenHash, &n.Hostname, &n.AgentIP, &n.Address, &info, &n.LastSeenAt, &n.CreatedAt, &labels)
	if err == nil {
		_ = json.Unmarshal(labels, &n.Labels)
		if n.Labels == nil {
			n.Labels = map[string]string{}
		}
		_ = json.Unmarshal(info, &n.Info)
		if n.Info.GPUs == nil {
			n.Info.GPUs = []GPU{}
		}
		n.Online = n.LastSeenAt != nil && time.Since(*n.LastSeenAt) < 60*time.Second
	}
	return &n, notFound(err)
}

func (s *Store) ListNodes(ctx context.Context) ([]*Node, error) {
	rows, err := s.DB.Query(ctx, `SELECT `+nodeCols+` FROM nodes ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Node{}
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func (s *Store) CreateNode(ctx context.Context, n *Node) error {
	return s.DB.QueryRow(ctx, `INSERT INTO nodes (id, name, token_hash) VALUES ($1,$2,$3) RETURNING created_at`,
		n.ID, n.Name, n.TokenHash).Scan(&n.CreatedAt)
}

// ErrNodeHasDeployments: a node with deployments cannot be deleted.
var ErrNodeHasDeployments = errors.New("node still has deployments")

// DeleteNode deletes a node without deployments. Deleting one with
// deployments would cascade away their rows while the agent, whose token
// is now rejected, never learns about it and keeps the vLLM containers
// running on the GPUs; the deployments must be deleted first, while the
// agent can still remove the containers.
func (s *Store) DeleteNode(ctx context.Context, id string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// Inserting a deployment key-share locks its node row, so this lock
		// keeps one from being added between the count and the delete.
		if err := tx.QueryRow(ctx, `SELECT id FROM nodes WHERE id=$1 FOR UPDATE`, id).Scan(&id); err != nil {
			return notFound(err)
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM deployments WHERE node_id=$1`, id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrNodeHasDeployments
		}
		_, err := tx.Exec(ctx, `DELETE FROM nodes WHERE id=$1`, id)
		return err
	})
}

// ReportNode stores an agent heartbeat for the node owning tokenHash. The first
// one settles whether the node is managed and at which address; see
// PendingApproval for later changes. The returned node has the settled values.
func (s *Store) ReportNode(ctx context.Context, tokenHash, hostname, ip string, info NodeInfo) (n *Node, err error) {
	address := info.address(ip)
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var first, manage bool
		var host string
		if err := tx.QueryRow(ctx, `SELECT last_seen_at IS NULL, manage_approved, approved_host FROM nodes WHERE token_hash=$1 FOR UPDATE`,
			tokenHash).Scan(&first, &manage, &host); err != nil {
			return notFound(err)
		}
		if first {
			manage = info.Manage
		}
		if first || !manage {
			host = address
		}
		info.Pending = nil
		if info.Manage && (!manage || host != address) {
			info.Pending = &PendingApproval{Address: address}
		}
		info.Manage = info.Manage && manage
		raw, _ := json.Marshal(info)
		n, err = scanNode(tx.QueryRow(ctx, `UPDATE nodes SET hostname=$2, agent_ip=$3, info=$4, last_seen_at=now(),
			manage_approved=$5, approved_host=$6 WHERE token_hash=$1 RETURNING `+nodeCols, tokenHash, hostname, ip, raw, manage, host))
		return err
	})
	return n, err
}

// ApproveNode accepts remote management of the node at address, which must be
// what its agent is waiting for (ErrNotFound otherwise).
func (s *Store) ApproveNode(ctx context.Context, id, address string) (*Node, error) {
	return scanNode(s.DB.QueryRow(ctx, `UPDATE nodes SET manage_approved=true, approved_host=$2,
		info=(info - 'pending') || '{"manage": true}'
		WHERE id=$1 AND info->'pending'->>'address' = $2 RETURNING `+nodeCols, id, address))
}

// SetNodeToken replaces the node's token; the old one stops working at once.
func (s *Store) SetNodeToken(ctx context.Context, id, tokenHash string) error {
	tag, err := s.DB.Exec(ctx, `UPDATE nodes SET token_hash=$2 WHERE id=$1`, id, tokenHash)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) GetNode(ctx context.Context, id string) (*Node, error) {
	return scanNode(s.DB.QueryRow(ctx, `SELECT `+nodeCols+` FROM nodes WHERE id=$1`, id))
}

// NodeByToken returns the node owning tokenHash without recording a heartbeat.
func (s *Store) NodeByToken(ctx context.Context, tokenHash string) (*Node, error) {
	return scanNode(s.DB.QueryRow(ctx, `SELECT `+nodeCols+` FROM nodes WHERE token_hash=$1`, tokenHash))
}

// nodeSample is one GPU in a node_metrics row (short keys keep rows small).
type nodeSample struct {
	Index    int     `json:"i"`
	Util     float64 `json:"u"`
	MemUsed  float64 `json:"m"`
	MemTotal float64 `json:"mt"`
	Temp     float64 `json:"t"`
	Power    float64 `json:"p"`
}

// RecordNodeMetrics keeps at most one sample per node per minute for the
// node detail charts; heartbeats arrive every 5-15s.
func (s *Store) RecordNodeMetrics(ctx context.Context, nodeID string, info NodeInfo) error {
	gpus := make([]nodeSample, 0, len(info.GPUs))
	for _, g := range info.GPUs {
		util := g.Utilization
		if g.UtilizationAvg != nil {
			util = *g.UtilizationAvg
		}
		gpus = append(gpus, nodeSample{g.Index, util, g.MemoryUsed, g.MemoryTotal, g.Temperature, g.PowerDraw})
	}
	raw, _ := json.Marshal(gpus)
	memUsed := info.MemTotalMiB - info.MemAvailMiB
	if info.MemTotalMiB == 0 {
		memUsed = 0
	}
	_, err := s.DB.Exec(ctx, `INSERT INTO node_metrics (node_id, load1, mem_used_mib, mem_total_mib, gpus)
		SELECT $1, $2, $3, $4, $5
		WHERE NOT EXISTS (SELECT 1 FROM node_metrics WHERE node_id=$1 AND ts > now() - interval '55 seconds')`,
		nodeID, info.Load1, memUsed, info.MemTotalMiB, raw)
	return err
}

// DeleteNodeMetricsBefore drops chart samples older than t.
func (s *Store) DeleteNodeMetricsBefore(ctx context.Context, t time.Time) (int64, error) {
	tag, err := s.DB.Exec(ctx, `DELETE FROM node_metrics WHERE ts < $1`, t)
	return tag.RowsAffected(), err
}

// NodeMetricsRetention is how long node chart samples are kept.
const NodeMetricsRetention = 7 * 24 * time.Hour

// GPUPoint is one GPU's averages in a bucket (temperature is the maximum).
type GPUPoint struct {
	Index       int     `json:"index"`
	Utilization float64 `json:"utilization"`
	MemoryUsed  float64 `json:"memory_used_mib"`
	MemoryTotal float64 `json:"memory_total_mib"`
	Temperature float64 `json:"temperature_c"`
	PowerDraw   float64 `json:"power_w"`
}

// NodePoint is one chart bucket. Buckets without samples (node offline or
// agent not yet reporting) have nil fields so charts show a gap.
type NodePoint struct {
	Bucket     time.Time  `json:"bucket"`
	Load1      *float64   `json:"load1"`
	MemUsedMiB *float64   `json:"mem_used_mib"`
	GPUs       []GPUPoint `json:"gpus"`
}

// NodeMetrics returns per-bucket host and GPU averages since `since`.
func (s *Store) NodeMetrics(ctx context.Context, nodeID string, since time.Time, step time.Duration) ([]NodePoint, error) {
	stepArg := fmt.Sprintf("%d seconds", int(step.Seconds()))
	const origin = `TIMESTAMPTZ '2000-01-01 00:00:00Z'`
	start := since.Truncate(step)
	var points []NodePoint
	index := map[int64]int{}
	for t := start; !t.After(time.Now()); t = t.Add(step) {
		index[t.Unix()] = len(points)
		points = append(points, NodePoint{Bucket: t, GPUs: []GPUPoint{}})
	}
	at := func(b time.Time) *NodePoint {
		if i, ok := index[b.Unix()]; ok {
			return &points[i]
		}
		return nil
	}

	rows, err := s.DB.Query(ctx, `SELECT date_bin($3::interval, ts, `+origin+`) AS b, avg(load1), avg(mem_used_mib)
		FROM node_metrics WHERE node_id=$1 AND ts >= $2 GROUP BY b`, nodeID, start, stepArg)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var b time.Time
		var load, mem float64
		if err := rows.Scan(&b, &load, &mem); err != nil {
			rows.Close()
			return nil, err
		}
		if p := at(b); p != nil {
			p.Load1, p.MemUsedMiB = &load, &mem
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = s.DB.Query(ctx, `SELECT date_bin($3::interval, m.ts, `+origin+`) AS b, (g->>'i')::int AS idx,
		avg((g->>'u')::float8), avg((g->>'m')::float8), max((g->>'mt')::float8), max((g->>'t')::float8), avg((g->>'p')::float8)
		FROM node_metrics m, jsonb_array_elements(m.gpus) g
		WHERE m.node_id=$1 AND m.ts >= $2 GROUP BY b, idx ORDER BY b, idx`, nodeID, start, stepArg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b time.Time
		var g GPUPoint
		if err := rows.Scan(&b, &g.Index, &g.Utilization, &g.MemoryUsed, &g.MemoryTotal, &g.Temperature, &g.PowerDraw); err != nil {
			return nil, err
		}
		if p := at(b); p != nil {
			p.GPUs = append(p.GPUs, g)
		}
	}
	return points, rows.Err()
}
