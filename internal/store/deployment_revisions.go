// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"encoding/json"
	neturl "net/url"
	"reflect"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// maxRevisions is how many revisions a deployment keeps.
const maxRevisions = 50

// MaskedEnv stands for a secret in a revision or an exported file.
const MaskedEnv = "******"

// RevisionSpec is the part of a deployment that a revision records: what
// decides how the container runs. Starting, stopping and renaming are not
// configuration changes.
type RevisionSpec struct {
	Engine          string            `json:"engine"`
	Image           string            `json:"image"`
	Model           string            `json:"model"`
	ServedModelName string            `json:"served_model_name"`
	Port            int               `json:"port"`
	GPUs            string            `json:"gpus"`
	Args            []string          `json:"args"`
	Env             map[string]string `json:"env"`
	HealthPath      string            `json:"health_path"`
	Loras           []Lora            `json:"loras,omitempty"`
	GPUCount        int               `json:"gpu_count,omitempty"`
	GPUType         string            `json:"gpu_type,omitempty"`
}

type DeploymentRevision struct {
	Number       int          `json:"number"`
	Spec         RevisionSpec `json:"spec"`
	ChangedBy    string       `json:"changed_by"`
	RestoredFrom int          `json:"restored_from"` // 0 = not a restore
	CreatedAt    time.Time    `json:"created_at"`
}

var reSecretEnv = regexp.MustCompile(`(^|_)(TOKEN|SECRET|PASSWORD|PASSWD|PWD|CREDENTIALS?|[A-Z]*KEY)(_|$)`)

func secretEnv(k, v string) bool {
	if reSecretEnv.MatchString(k) {
		return true
	}
	u, err := neturl.Parse(v) // a proxy or index URL with a login
	return err == nil && u.User != nil
}

// SpecRevision returns d's configuration with secrets masked: a revision
// outlives a rotated token, and an exported file leaves the system. The
// generated API key is left out, it never changes.
func SpecRevision(d DeploymentSpec) RevisionSpec {
	r := RevisionSpec{Engine: d.EngineName(), Image: d.Image, Model: d.Model, ServedModelName: d.ServedModelName, Port: d.Port,
		GPUs: d.GPUs, Args: append([]string{}, d.Args...), Env: map[string]string{}, HealthPath: d.HealthPath,
		Loras: append([]Lora(nil), d.Loras...), GPUCount: d.GPUCount, GPUType: d.GPUType}
	for k, v := range d.Env {
		if k == DeploymentKeyEnv {
			continue
		}
		if v != "" && secretEnv(k, v) {
			v = MaskedEnv
		}
		r.Env[k] = v
	}
	return r
}

// Apply sets d to the recorded configuration. Masked values are taken from
// d's current environment; missing lists those that d does not have, which
// are left out.
func (r RevisionSpec) Apply(d *DeploymentSpec) (missing []string) {
	env := map[string]string{}
	for k, v := range r.Env {
		if v == MaskedEnv {
			cur, ok := d.Env[k]
			if !ok {
				missing = append(missing, k)
				continue
			}
			v = cur
		}
		env[k] = v
	}
	if key, ok := d.Env[DeploymentKeyEnv]; ok {
		env[DeploymentKeyEnv] = key
	} else {
		delete(env, DeploymentKeyEnv)
	}
	slices.Sort(missing)
	d.Engine, d.Image, d.Model, d.ServedModelName, d.Port = r.Engine, r.Image, r.Model, r.ServedModelName, r.Port
	d.GPUs, d.Args, d.Env, d.HealthPath = r.GPUs, append([]string{}, r.Args...), env, r.HealthPath
	d.Loras = append([]Lora(nil), r.Loras...)
	d.GPUCount, d.GPUType = r.GPUCount, r.GPUType
	return missing
}

// saveRevision records d's configuration. old is the one it replaces, nil for
// a new deployment; nothing is recorded when the two are the same. A
// deployment from before revisions existed gets old as its first one.
func saveRevision(ctx context.Context, tx pgx.Tx, old, d *Deployment) error {
	insert := func(d *Deployment, by string, from int, at time.Time) error {
		spec, _ := json.Marshal(SpecRevision(d.DeploymentSpec))
		_, err := tx.Exec(ctx, `INSERT INTO deployment_revisions (deployment_id, number, spec, changed_by, restored_from, created_at)
			SELECT $1, COALESCE(max(number), 0) + 1, $2, $3, $4, $5 FROM deployment_revisions WHERE deployment_id = $1`, d.ID, spec, by, from, at)
		return err
	}
	if old != nil {
		if reflect.DeepEqual(SpecRevision(old.DeploymentSpec), SpecRevision(d.DeploymentSpec)) {
			return nil
		}
		var any bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM deployment_revisions WHERE deployment_id = $1)`, d.ID).Scan(&any); err != nil {
			return err
		}
		if !any {
			if err := insert(old, "", 0, old.CreatedAt); err != nil {
				return err
			}
		}
	}
	if err := insert(d, d.ChangedBy, d.RestoredFrom, time.Now()); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM deployment_revisions WHERE deployment_id = $1
		AND number <= (SELECT max(number) FROM deployment_revisions WHERE deployment_id = $1) - $2`, d.ID, maxRevisions)
	return err
}

// ListDeploymentRevisions returns the revisions, newest first.
func (s *Store) ListDeploymentRevisions(ctx context.Context, id string) ([]DeploymentRevision, error) {
	rows, err := s.DB.Query(ctx, `SELECT number, spec, changed_by, restored_from, created_at FROM deployment_revisions
		WHERE deployment_id = $1 ORDER BY number DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DeploymentRevision{}
	for rows.Next() {
		var r DeploymentRevision
		var spec []byte
		if err := rows.Scan(&r.Number, &spec, &r.ChangedBy, &r.RestoredFrom, &r.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(spec, &r.Spec); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
