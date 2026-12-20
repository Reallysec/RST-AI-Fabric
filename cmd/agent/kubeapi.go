// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const serviceAccountDir = "/var/run/secrets/kubernetes.io/serviceaccount"

// kubeAPI is the little of the Kubernetes API that the agent uses, with the
// pod's own service account.
type kubeAPI struct {
	base  string
	token func() (string, error)
	hc    *http.Client
}

// kubeError is an answer of the API server other than success.
type kubeError struct {
	Code    int
	Message string
}

func (e *kubeError) Error() string {
	return fmt.Sprintf("Kubernetes API %d: %s", e.Code, e.Message)
}

// inCluster returns the client for the cluster this pod runs in, and the
// pod's namespace.
func inCluster() (*kubeAPI, string, error) {
	host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
	if host == "" || port == "" {
		return nil, "", errors.New("not running in a Kubernetes pod")
	}
	ca, err := os.ReadFile(serviceAccountDir + "/ca.crt")
	if err != nil {
		return nil, "", err
	}
	ns, err := os.ReadFile(serviceAccountDir + "/namespace")
	if err != nil {
		return nil, "", err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, "", errors.New("no certificate in the service account's ca.crt")
	}
	return &kubeAPI{
		base: "https://" + net.JoinHostPort(host, port),
		token: func() (string, error) { // rotated about every hour: read each time
			b, err := os.ReadFile(serviceAccountDir + "/token")
			return strings.TrimSpace(string(b)), err
		},
		// No proxy: the API server is inside the cluster.
		hc: &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}},
	}, strings.TrimSpace(string(ns)), nil
}

// do sends body (nil = none) as contentType and decodes the answer into out:
// a *string gets the text, nil ignores it.
func (k *kubeAPI) do(ctx context.Context, method, path string, q url.Values, contentType string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	u := k.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return err
	}
	token, err := k.token()
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("User-Agent", "rst-ai-fabric-agent/"+Version)
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := k.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var st struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(b, &st) != nil || st.Message == "" {
			st.Message = strings.TrimSpace(string(b[:min(len(b), 300)]))
		}
		return &kubeError{resp.StatusCode, st.Message}
	}
	switch out := out.(type) {
	case nil:
		return nil
	case *string:
		*out = string(b)
		return nil
	default:
		return json.Unmarshal(b, out)
	}
}

func (k *kubeAPI) get(ctx context.Context, path string, q url.Values, out any) error {
	return k.do(ctx, http.MethodGet, path, q, "", nil, out)
}

// apply creates the object or makes it equal to body (server-side apply):
// fields that body no longer has are removed, those set by others stay.
func (k *kubeAPI) apply(ctx context.Context, path string, body, out any) error {
	return k.do(ctx, http.MethodPatch, path, url.Values{"fieldManager": {"rst-ai-fabric-agent"}, "force": {"true"}},
		"application/apply-patch+yaml", body, out) // JSON is YAML
}

// merge changes only the fields in body.
func (k *kubeAPI) merge(ctx context.Context, path string, body any) error {
	return k.do(ctx, http.MethodPatch, path, nil, "application/merge-patch+json", body, nil)
}

// delete removes the object and what it owns; one that is gone is no error.
func (k *kubeAPI) delete(ctx context.Context, path string) error {
	err := k.do(ctx, http.MethodDelete, path, url.Values{"propagationPolicy": {"Background"}}, "", nil, nil)
	if e := (*kubeError)(nil); errors.As(err, &e) && e.Code == http.StatusNotFound {
		return nil
	}
	return err
}
