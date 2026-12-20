// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"reflect"
	"strconv"

	"go.yaml.in/yaml/v3"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func (s *Server) listDeploymentRevisions(w http.ResponseWriter, r *http.Request) {
	d, err := s.Store.GetDeployment(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	items, err := s.Store.ListDeploymentRevisions(r.Context(), d.ID)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// restoreDeploymentRevision makes an earlier configuration the current one.
// It keeps the name and whether the deployment runs.
func (s *Server) restoreDeploymentRevision(w http.ResponseWriter, r *http.Request) {
	d, err := s.Store.GetDeployment(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	revs, err := s.Store.ListDeploymentRevisions(r.Context(), d.ID)
	if err != nil {
		internalError(w, err)
		return
	}
	number, _ := strconv.Atoi(r.PathValue("number"))
	for _, rev := range revs {
		if rev.Number != number {
			continue
		}
		prevKey := d.Env[store.DeploymentKeyEnv]
		missing := rev.Spec.Apply(&d.DeploymentSpec)
		d.RestoredFrom = number
		if saved := s.storeDeployment(w, r, d, prevKey, false, false); saved != nil {
			writeJSON(w, http.StatusOK, map[string]any{"deployment": saved, "missing_env": nonNil(missing)})
		}
		return
	}
	storeError(w, store.ErrNotFound)
}

// deploymentFile is the YAML that export writes and import reads.
type deploymentFile struct {
	Version     int             `yaml:"version"`
	Deployments []deploymentDoc `yaml:"deployments"`
}

// deploymentDoc names the node instead of using its ID, so that a file also
// works in another installation.
type deploymentDoc struct {
	Name            string            `yaml:"name"`
	Node            string            `yaml:"node"`
	Engine          string            `yaml:"engine,omitempty"`
	Image           string            `yaml:"image"`
	Model           string            `yaml:"model"`
	ServedModelName string            `yaml:"served_model_name"`
	Port            int               `yaml:"port"`
	GPUs            string            `yaml:"gpus,omitempty"`
	Args            []string          `yaml:"args,omitempty"`
	Env             map[string]string `yaml:"env,omitempty"`
	HealthPath      string            `yaml:"health_path,omitempty"`
	Loras           []store.Lora      `yaml:"loras,omitempty"`
	GPUCount        int               `yaml:"gpu_count,omitempty"`
	GPUType         string            `yaml:"gpu_type,omitempty"`
	DesiredState    string            `yaml:"desired_state,omitempty"`
}

func (s *Server) exportDeployments(w http.ResponseWriter, r *http.Request) {
	list, err := s.Store.ListDeployments(r.Context(), r.URL.Query().Get("node_id"))
	if err != nil {
		internalError(w, err)
		return
	}
	id, name := r.URL.Query().Get("id"), "deployments"
	file := deploymentFile{Version: 1, Deployments: []deploymentDoc{}}
	for _, d := range list {
		if id != "" && d.ID != id {
			continue
		}
		if id != "" {
			name = d.Name
		}
		c := store.SpecRevision(d.DeploymentSpec)
		if c.GPUCount > 0 {
			c.GPUs = "" // on a cluster only the count matters
		}
		file.Deployments = append(file.Deployments, deploymentDoc{Name: d.Name, Node: d.NodeName, Engine: c.Engine, Image: c.Image, Model: c.Model,
			ServedModelName: c.ServedModelName, Port: c.Port, GPUs: c.GPUs, Args: c.Args, Env: c.Env, HealthPath: c.HealthPath, Loras: c.Loras,
			GPUCount: c.GPUCount, GPUType: c.GPUType, DesiredState: d.DesiredState})
	}
	if id != "" && len(file.Deployments) == 0 {
		storeError(w, store.ErrNotFound)
		return
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(file); err != nil {
		internalError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.yaml"`)
	_, _ = w.Write(out.Bytes())
}

// maxImport is how many deployments one file may hold.
const maxImport = 200

func parseDeploymentFile(text string) ([]deploymentDoc, string) {
	var f deploymentFile
	dec := yaml.NewDecoder(bytes.NewReader([]byte(text)))
	dec.KnownFields(true) // a misspelt field must not silently fall back to its default
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return nil, "YAML 格式不正确：" + err.Error()
	}
	switch {
	case f.Version > 1:
		return nil, "文件版本较新，请先升级网关"
	case len(f.Deployments) == 0:
		return nil, "文件中没有部署"
	case len(f.Deployments) > maxImport:
		return nil, fmt.Sprintf("一次最多导入 %d 个部署", maxImport)
	}
	return f.Deployments, ""
}

// importItem is what an import does with one deployment of the file.
type importItem struct {
	Name       string              `json:"name"`
	Node       string              `json:"node"`
	Action     string              `json:"action"` // create | update | unchanged
	Before     *store.RevisionSpec `json:"before"` // null for a new deployment
	After      store.RevisionSpec  `json:"after"`
	State      string              `json:"state_change"` // running | stopped when the import starts or stops it, else ""
	MissingEnv []string            `json:"missing_env"`
	Error      string              `json:"error"`

	d        *store.Deployment
	prevKey  string
	setState bool
}

// planImport matches the file's deployments to the existing ones by node and
// name and checks each of them. Deployments that the file does not mention
// are left alone.
func (s *Server) planImport(ctx context.Context, docs []deploymentDoc) ([]*importItem, error) {
	nodes, err := s.Store.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	nodeIDs := map[string][]string{}
	for _, n := range nodes {
		nodeIDs[n.Name] = append(nodeIDs[n.Name], n.ID)
	}
	list, err := s.Store.ListDeployments(ctx, "")
	if err != nil {
		return nil, err
	}
	type key struct{ node, v string }
	byName, ports := map[key]*store.Deployment{}, map[key]string{}
	for _, d := range list {
		byName[key{d.NodeID, d.Name}] = d
		ports[key{d.NodeID, strconv.Itoa(d.Port)}] = d.Name
	}
	seen := map[key]bool{}
	items := make([]*importItem, 0, len(docs))
	for _, doc := range docs {
		it := &importItem{Name: doc.Name, Node: doc.Node, Action: "create", MissingEnv: []string{}}
		items = append(items, it)
		ids := nodeIDs[doc.Node]
		if len(ids) != 1 {
			it.Error = "节点不存在：" + doc.Node
			if len(ids) > 1 {
				it.Error = "有多个同名节点：" + doc.Node
			}
			continue
		}
		k := key{ids[0], doc.Name}
		if seen[k] {
			it.Error = "文件中有重复的部署"
			continue
		}
		seen[k] = true
		cur := byName[k]
		if cur != nil {
			c := *cur
			it.d, it.prevKey, it.Action = &c, c.Env[store.DeploymentKeyEnv], "update"
			before := store.SpecRevision(cur.DeploymentSpec)
			it.Before = &before
			delete(ports, key{ids[0], strconv.Itoa(cur.Port)})
		} else {
			it.d = &store.Deployment{NodeID: ids[0], DeploymentSpec: store.DeploymentSpec{ID: newID("dep_"), Name: doc.Name, DesiredState: "running"}}
		}
		if doc.GPUs == "" {
			doc.GPUs = "all"
		}
		if doc.Env == nil {
			doc.Env = map[string]string{}
		}
		rev := store.RevisionSpec{Engine: doc.Engine, Image: doc.Image, Model: doc.Model, ServedModelName: doc.ServedModelName, Port: doc.Port,
			GPUs: doc.GPUs, Args: doc.Args, Env: doc.Env, HealthPath: doc.HealthPath, Loras: doc.Loras, GPUCount: doc.GPUCount, GPUType: doc.GPUType}
		it.MissingEnv = nonNil(rev.Apply(&it.d.DeploymentSpec))
		it.After = store.SpecRevision(it.d.DeploymentSpec)
		if doc.DesiredState != "" && doc.DesiredState != it.d.DesiredState {
			it.d.DesiredState, it.setState, it.State = doc.DesiredState, true, doc.DesiredState
		}
		if cur != nil && !it.setState && maps.Equal(cur.Env, it.d.Env) && reflect.DeepEqual(*it.Before, it.After) {
			it.Action = "unchanged"
			continue
		}
		if _, it.Error, err = s.checkDeployment(ctx, it.d, cur == nil); err != nil {
			return nil, err
		}
		port := key{ids[0], strconv.Itoa(doc.Port)}
		if other, used := ports[port]; it.Error == "" && used && other != doc.Name {
			it.Error = "该节点上的端口已被其他部署占用：" + other
		}
		ports[port] = doc.Name
	}
	return items, nil
}

// importDeployments creates and updates the deployments of a YAML file. With
// dry_run, or when any of them is not valid, it only answers what it would do.
func (s *Server) importDeployments(w http.ResponseWriter, r *http.Request) {
	var in struct {
		YAML   string `json:"yaml"`
		DryRun bool   `json:"dry_run"`
	}
	if !decode(w, r, &in) {
		return
	}
	docs, msg := parseDeploymentFile(in.YAML)
	if msg != "" {
		writeError(w, http.StatusBadRequest, "invalid", msg)
		return
	}
	items, err := s.planImport(r.Context(), docs)
	if err != nil {
		internalError(w, err)
		return
	}
	ok := true
	for _, it := range items {
		it.Error = localize(w, it.Error)
		ok = ok && it.Error == ""
	}
	applied := 0
	if ok && !in.DryRun {
		for _, it := range items {
			if it.Action == "unchanged" {
				continue
			}
			// Each one is saved on its own. If one fails here (another change
			// got in between), the error is returned; importing the same file
			// again continues, as the saved ones are then unchanged.
			if s.storeDeployment(w, r, it.d, it.prevKey, it.Action == "create", it.setState) == nil {
				return
			}
			applied++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "valid": ok, "applied": applied})
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}
