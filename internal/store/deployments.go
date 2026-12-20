// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	neturl "net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// DeploymentSpec is what the agent needs to run one inference container.
type DeploymentSpec struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Image           string            `json:"image"`
	Model           string            `json:"model"`
	ServedModelName string            `json:"served_model_name"`
	Port            int               `json:"port"`
	GPUs            string            `json:"gpus"`
	Args            []string          `json:"args"`
	Env             map[string]string `json:"env"`
	DesiredState    string            `json:"desired_state"`
	Engine          string            `json:"engine,omitempty"`      // see EngineName
	HealthPath      string            `json:"health_path,omitempty"` // custom engine only, see Health
	Loras           []Lora            `json:"loras,omitempty"`
	// On a Kubernetes cluster, instead of GPUs: how many, and the kind ("" = any).
	GPUCount int    `json:"gpu_count,omitempty"`
	GPUType  string `json:"gpu_type,omitempty"`
}

// Hash identifies the container configuration; a change means recreate.
func (d DeploymentSpec) Hash() string {
	keys := make([]string, 0, len(d.Env))
	for k := range d.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, p := range []string{d.Image, d.Model, d.ServedModelName, d.GPUs, strings.Join(d.Args, "\x1f")} {
		b.WriteString(p + "\x1e")
	}
	for _, k := range keys {
		b.WriteString(k + "=" + d.Env[k] + "\x1f")
	}
	fmt.Fprintf(&b, "\x1e%d", d.Port)
	// Containers from before engines existed must keep their hash, or an
	// upgrade would recreate all of them.
	if e := d.EngineName(); e != EngineVLLM {
		b.WriteString("\x1e" + e)
	}
	for _, l := range d.Loras { // nothing without adapters, for the same reason
		b.WriteString("\x1elora\x1f" + l.Name + "\x1f" + l.Path)
	}
	if d.GPUCount > 0 { // likewise
		fmt.Fprintf(&b, "\x1egpu\x1f%d\x1f%s", d.GPUCount, d.GPUType)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:8])
}

// DeploymentKeyEnv carries a deployment's API key in its Env (vLLM reads it
// as the default of --api-key; for other engines see the agent's engineArgs).
// The gateway generates it for new deployments, uses it as the upstream key
// when registering the deployment, and never shows it in the console; agents
// pass Env to the container as is.
const DeploymentKeyEnv = "VLLM_API_KEY"

// DeploymentStatus is reported by the agent.
type DeploymentStatus struct {
	ID          string `json:"id"`
	Status      string `json:"status"` // starting | running | stopped | error
	Message     string `json:"message"`
	ContainerID string `json:"container_id"`
	LogsTail    string `json:"logs_tail"`
}

type Deployment struct {
	DeploymentSpec
	NodeID        string     `json:"node_id"`
	NodeName      string     `json:"node_name"`
	Status        string     `json:"status"`
	StatusMessage string     `json:"status_message"`
	LogsTail      string     `json:"logs_tail"`
	ContainerID   string     `json:"container_id"`
	StatusAt      *time.Time `json:"status_at"`
	CreatedAt     time.Time  `json:"created_at"`
	// Placement: set when the gateway chose the node (see Placement).
	Placement *Placement `json:"placement,omitempty"`

	// Recorded with the revision that saving d creates.
	ChangedBy    string `json:"-"`
	RestoredFrom int    `json:"-"`
}

const deploymentSelect = `SELECT d.id, d.name, d.image, d.model, d.served_model_name, d.port, d.gpus, d.args, d.env, d.desired_state, d.engine, d.health_path, d.loras, d.gpu_count, d.gpu_type,
	d.node_id, COALESCE(n.name, ''), d.status, d.status_message, d.logs_tail, d.container_id, d.status_at, d.created_at, d.placement
	FROM deployments d LEFT JOIN nodes n ON n.id = d.node_id`

func scanDeployment(row pgx.Row) (*Deployment, error) {
	var d Deployment
	var env, loras, placement []byte
	err := row.Scan(&d.ID, &d.Name, &d.Image, &d.Model, &d.ServedModelName, &d.Port, &d.GPUs, &d.Args, &env, &d.DesiredState, &d.Engine, &d.HealthPath, &loras, &d.GPUCount, &d.GPUType,
		&d.NodeID, &d.NodeName, &d.Status, &d.StatusMessage, &d.LogsTail, &d.ContainerID, &d.StatusAt, &d.CreatedAt, &placement)
	if err == nil {
		d.Placement = scanPlacement(placement)
		_ = json.Unmarshal(loras, &d.Loras)
		_ = json.Unmarshal(env, &d.Env)
		if d.Env == nil {
			d.Env = map[string]string{}
		}
		if d.Args == nil {
			d.Args = []string{}
		}
	}
	return &d, notFound(err)
}

func (s *Store) ListDeployments(ctx context.Context, nodeID string) ([]*Deployment, error) {
	q, args := deploymentSelect, []any{}
	if nodeID != "" {
		q += ` WHERE d.node_id = $1`
		args = append(args, nodeID)
	}
	rows, err := s.DB.Query(ctx, q+` ORDER BY d.created_at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Deployment{}
	for rows.Next() {
		d, err := scanDeployment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) GetDeployment(ctx context.Context, id string) (*Deployment, error) {
	return scanDeployment(s.DB.QueryRow(ctx, deploymentSelect+` WHERE d.id = $1`, id))
}

// lorasJSON stores "no adapters" as an empty list.
func lorasJSON(l []Lora) []byte {
	b, _ := json.Marshal(append([]Lora{}, l...))
	return b
}

func (s *Store) CreateDeployment(ctx context.Context, d *Deployment) error {
	env, _ := json.Marshal(d.Env)
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO deployments (id, node_id, name, image, model, served_model_name, port, gpus, args, env, desired_state, engine, health_path, loras, gpu_count, gpu_type, placement)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) RETURNING created_at`,
			d.ID, d.NodeID, d.Name, d.Image, d.Model, d.ServedModelName, d.Port, d.GPUs, d.Args, env, d.DesiredState, d.EngineName(), d.HealthPath, lorasJSON(d.Loras), d.GPUCount, d.GPUType, placementJSON(d.Placement)).Scan(&d.CreatedAt); err != nil {
			return err
		}
		return saveRevision(ctx, tx, nil, d)
	})
}

// UpdateDeployment saves d. A changed port or served model name makes the
// agent recreate the container under the new address/name, so the model
// upstreams registered for the deployment are repointed in the same
// transaction; otherwise the gateway keeps sending requests to a dead port
// or asking vLLM for a model name it no longer serves.
//
// desired_state is written only with setState: autoscaling may have changed it
// since d was read, and saving another field must not undo that.
func (s *Store) UpdateDeployment(ctx context.Context, d *Deployment, setState bool) error {
	env, _ := json.Marshal(d.Env)
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		old, hosts, err := lockDeployment(ctx, tx, d.ID)
		if err != nil {
			return err
		}
		state := old.DesiredState // the row is locked
		if setState {
			state = d.DesiredState
		}
		if _, err := tx.Exec(ctx, `UPDATE deployments SET name=$2, image=$3, model=$4, served_model_name=$5, port=$6, gpus=$7,
			args=$8, env=$9, desired_state=$10, engine=$11, health_path=$12, loras=$13, gpu_count=$14, gpu_type=$15, placement=$16, status = CASE WHEN desired_state <> $10 THEN 'pending' ELSE status END WHERE id=$1`,
			d.ID, d.Name, d.Image, d.Model, d.ServedModelName, d.Port, d.GPUs, d.Args, env, state, d.EngineName(), d.HealthPath, lorasJSON(d.Loras), d.GPUCount, d.GPUType, placementJSON(d.Placement)); err != nil {
			return err
		}
		if err := saveRevision(ctx, tx, old, d); err != nil {
			return err
		}
		if old.Port == d.Port && slices.Equal(old.Names(), d.Names()) {
			return nil
		}
		ups, err := registeredUpstreams(ctx, tx, old, hosts)
		if err != nil {
			return err
		}
		for _, u := range ups {
			model, ok := servedAs(old, d, u.UpstreamModel) // leaves a deliberately different name alone
			if !ok {
				name, err := upstreamModelName(ctx, tx, u.ID)
				if err != nil {
					return err
				}
				return &LoraInUseError{Lora: u.UpstreamModel, Model: name}
			}
			if _, err := tx.Exec(ctx, `UPDATE model_upstreams SET url=$2, upstream_model=$3 WHERE id=$1`,
				u.ID, withPort(u.URL, d.Port), model); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteDeployment removes the deployment and the model upstreams that were
// registered for it: the agent removes the container, so those upstreams
// would point at a dead port, and with the deployment's key they would make
// a later deployment on the same port answer 401. Models left without
// upstreams are kept (they may be referenced as fallbacks); the gateway
// treats them as unavailable until an upstream is added.
func (s *Store) DeleteDeployment(ctx context.Context, id string) error {
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		d, hosts, err := lockDeployment(ctx, tx, id)
		if err != nil {
			return err
		}
		ups, err := registeredUpstreams(ctx, tx, d, hosts)
		if err != nil {
			return err
		}
		for _, u := range ups {
			if _, err := tx.Exec(ctx, `DELETE FROM model_upstreams WHERE id=$1`, u.ID); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `DELETE FROM deployments WHERE id=$1`, id)
		return err
	})
}

// lockDeployment loads and locks a deployment and returns the addresses
// registerDeployment may have used for its node (its address, advertise host, agent IP).
func lockDeployment(ctx context.Context, tx pgx.Tx, id string) (*Deployment, []string, error) {
	d, err := scanDeployment(tx.QueryRow(ctx, deploymentSelect+` WHERE d.id = $1 FOR UPDATE OF d`, id))
	if err != nil {
		return nil, nil, err
	}
	var addr, adv, ip string
	err = tx.QueryRow(ctx, `SELECT approved_host, COALESCE(info->>'advertise_host', ''), agent_ip FROM nodes WHERE id=$1`, d.NodeID).Scan(&addr, &adv, &ip)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, err
	}
	return d, []string{addr, adv, ip}, nil
}

// registeredUpstreams returns (locked) the model upstreams that
// registerDeployment added for d. There is no link column, so they are
// recognised by what registration wrote:
//   - a keyed deployment's upstream carries its random VLLM_API_KEY, which
//     the console never shows (and an upstream's URL cannot be changed
//     without re-entering its key), so key + port identify it exactly, even
//     when registration used a host override;
//   - a keyless (pre-key) deployment's upstream is matched only on the exact
//     URL registration builds from the node address, a name it serves
//     and an empty key, so a manual upstream that merely shares the host is
//     never touched.
func registeredUpstreams(ctx context.Context, tx pgx.Tx, d *Deployment, hosts []string) ([]Upstream, error) {
	key := d.Env[DeploymentKeyEnv]
	q, arg := `SELECT id, url, upstream_model, api_key FROM model_upstreams WHERE api_key = $1 FOR UPDATE`, any(key)
	if key == "" {
		q, arg = `SELECT id, url, upstream_model, api_key FROM model_upstreams WHERE api_key = '' AND upstream_model = ANY($1) FOR UPDATE`, d.Names()
	}
	rows, err := tx.Query(ctx, q, arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Upstream{}
	for rows.Next() {
		var u Upstream
		if err := rows.Scan(&u.ID, &u.URL, &u.UpstreamModel, &u.APIKey); err != nil {
			return nil, err
		}
		if registeredUpstream(d, hosts, u) {
			out = append(out, u)
		}
	}
	return out, rows.Err()
}

// registeredUpstream reports whether u is an upstream registerDeployment
// added for d (see registeredUpstreams).
func registeredUpstream(d *Deployment, hosts []string, u Upstream) bool {
	if key := d.Env[DeploymentKeyEnv]; key != "" {
		p, err := neturl.Parse(u.URL)
		return err == nil && u.APIKey == key && p.Port() == strconv.Itoa(d.Port)
	}
	if u.APIKey != "" || !slices.Contains(d.Names(), u.UpstreamModel) {
		return false
	}
	for _, h := range hosts {
		if h == "" {
			continue
		}
		if strings.Contains(h, ":") && !strings.HasPrefix(h, "[") { // bare IPv6, as registerDeployment brackets it
			h = "[" + h + "]"
		}
		if u.URL == fmt.Sprintf("http://%s:%d/v1", h, d.Port) {
			return true
		}
	}
	return false
}

// withPort returns raw with its port replaced by port.
func withPort(raw string, port int) string {
	p, err := neturl.Parse(raw)
	if err != nil {
		return raw
	}
	p.Host = net.JoinHostPort(p.Hostname(), strconv.Itoa(port))
	return p.String()
}

// ReportDeployments stores the agent's view, scoped to the reporting node.
func (s *Store) ReportDeployments(ctx context.Context, nodeID string, sts []DeploymentStatus) error {
	for _, st := range sts {
		if _, err := s.DB.Exec(ctx, `UPDATE deployments SET status=$3, status_message=$4, container_id=$5, logs_tail=$6, status_at=now()
			WHERE id=$1 AND node_id=$2`, st.ID, nodeID, cleanText(st.Status, 20), cleanText(st.Message, 1000),
			cleanText(st.ContainerID, 80), cleanText(st.LogsTail, 8000)); err != nil {
			return err
		}
	}
	return nil
}

// Specs returns the desired deployments of a node for the agent.
func (s *Store) Specs(ctx context.Context, nodeID string) ([]DeploymentSpec, error) {
	list, err := s.ListDeployments(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	out := make([]DeploymentSpec, len(list))
	for i, d := range list {
		out[i] = d.DeploymentSpec
	}
	return out, nil
}

var (
	reDeployName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	reImage      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9./:_@-]{0,254}$`)
	reModelRef   = regexp.MustCompile(`^[A-Za-z0-9_./@:][A-Za-z0-9_./@:-]{0,299}$`)
	reServed     = regexp.MustCompile(`^[A-Za-z0-9_.][A-Za-z0-9_.:/-]{0,199}$`)
	// A GPU index, or GPU:instance for an NVIDIA MIG slice ("0:1").
	reGPUs   = regexp.MustCompile(`^(all|[0-9]{1,2}(:[0-9]{1,2})?(,[0-9]{1,2}(:[0-9]{1,2})?){0,15})$`)
	reEnvKey = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
)

// Validate checks a spec; both the server (on save) and the agent (before
// running) call it, so a tampered server response can't inject Docker flags.
func (d DeploymentSpec) Validate() string {
	engine := d.EngineName()
	if _, known := reservedArgs[engine]; !known {
		return "不支持的推理引擎：" + engine
	}
	switch {
	case d.HealthPath != "" && (engine != EngineCustom || !reHealthPath.MatchString(d.HealthPath)):
		return "就绪检查路径需以 / 开头，且只用于自定义引擎"
	case !reDeployName.MatchString(d.Name):
		return "名称只能包含小写字母、数字和 -，且以字母或数字开头"
	case !reImage.MatchString(d.Image):
		return "镜像名格式不正确"
	case !reModelRef.MatchString(d.Model) || strings.Contains(d.Model, ".."):
		return "模型格式不正确（HuggingFace 仓库名如 Qwen/Qwen2.5-7B-Instruct，或节点上的 /models/... 路径）"
	case !reServed.MatchString(d.ServedModelName):
		return "对外模型名格式不正确"
	case d.Port < 1024 || d.Port > 65535:
		return "端口需在 1024–65535 之间"
	case !reGPUs.MatchString(d.GPUs):
		return "GPU 填 all 或逗号分隔的编号，如 0,1；MIG 切片写成 0:1"
	case d.DesiredState != "running" && d.DesiredState != "stopped":
		return "期望状态只能是 running 或 stopped"
	case len(d.Args) > 50 || len(d.Env) > 30:
		return "参数最多 50 个、环境变量最多 30 个"
	}
	for _, a := range d.Args {
		if len(a) > 300 || strings.ContainsAny(a, "\x00\r\n") {
			return "参数过长或包含非法字符：" + a
		}
		if r := reservedArg(engine, a); r != "" {
			return "参数 " + r + " 由系统设置，不能自定义"
		}
	}
	for k, v := range d.Env {
		if !reEnvKey.MatchString(k) || len(v) > 1000 || strings.ContainsAny(v, "\x00\r\n") {
			return "环境变量格式不正确：" + k
		}
	}
	if msg := d.validateCluster(); msg != "" {
		return msg
	}
	return d.validateLoras()
}
