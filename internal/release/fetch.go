// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package release

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrTooLarge means a download exceeded its size limit.
var ErrTooLarge = errors.New("response exceeds the size limit")

// NewHTTPClient returns a client for release downloads. Like the license
// client it uses the default transport, so HTTPS_PROXY / HTTP_PROXY /
// NO_PROXY from the environment apply.
func NewHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout}
}

// UserAgent identifies the caller in release bucket access logs.
func UserAgent(component, version string) string {
	return "rst-ai-fabric-" + component + "/" + version
}

func get(ctx context.Context, hc *http.Client, rawURL, userAgent string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	if hc == nil {
		hc = NewHTTPClient(30 * time.Second)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s: HTTP %d", redact(rawURL), resp.StatusCode)
	}
	return resp, nil
}

// redact drops the query string (signed bucket URLs) from error messages.
func redact(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "<url>"
	}
	u.RawQuery, u.User = "", nil
	return u.String()
}

// SigHeader carries the content of latest.json.sig on the latest.json object
// itself (COS user metadata, set by relsign upload), so one GET returns the
// manifest and its signature. Servers without it (an intranet mirror, older
// uploads) cost the second request for latest.json.sig as before.
const SigHeader = "X-Cos-Meta-Rst-Manifest-Sig"

// Fetch GETs a small document, failing on non-200 status or when the body is
// larger than limit bytes. The client's timeout bounds the whole request.
func Fetch(ctx context.Context, hc *http.Client, rawURL, userAgent string, limit int64) ([]byte, error) {
	b, _, err := fetchWithHeader(ctx, hc, rawURL, userAgent, limit)
	return b, err
}

func fetchWithHeader(ctx context.Context, hc *http.Client, rawURL, userAgent string, limit int64) ([]byte, http.Header, error) {
	resp, err := get(ctx, hc, rawURL, userAgent)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.ContentLength > limit {
		return nil, nil, fmt.Errorf("GET %s: %w (%d > %d bytes)", redact(rawURL), ErrTooLarge, resp.ContentLength, limit)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(b)) > limit {
		return nil, nil, fmt.Errorf("GET %s: %w (%d bytes)", redact(rawURL), ErrTooLarge, limit)
	}
	return b, resp.Header, nil
}

// FetchManifest downloads latest.json from manifestURL with its signature
// (from SigHeader, else latest.json.sig), verifies it and parses the
// manifest. Relative package URLs in the result resolve against manifestURL
// (see ResolveURL).
func FetchManifest(ctx context.Context, hc *http.Client, v *Verifier, manifestURL, userAgent string) (*Manifest, error) {
	if !v.HasKeys() {
		return nil, ErrNoKeys
	}
	raw, hdr, err := fetchWithHeader(ctx, hc, manifestURL, userAgent, MaxManifestSize)
	if err != nil {
		return nil, err
	}
	if s := strings.TrimSpace(hdr.Get(SigHeader)); s != "" && len(s) <= MaxSignatureSize {
		if m, err := v.VerifyManifest(raw, []byte(s)); err == nil {
			return m, nil
		}
		// A header that does not verify (stale metadata, a proxy) is not trusted;
		// the .sig file decides.
	}
	sig, err := Fetch(ctx, hc, manifestURL+".sig", userAgent, MaxSignatureSize)
	if err != nil {
		return nil, err
	}
	return v.VerifyManifest(raw, sig)
}

// Download streams rawURL into w, failing unless exactly size bytes arrive
// and their SHA-256 equals wantSHA256 (hex). It returns the digest so the
// caller can also check a detached signature with Verifier.VerifyDigest.
// The caller must discard what was written to w when an error is returned.
func Download(ctx context.Context, hc *http.Client, rawURL, userAgent string, w io.Writer, size int64, wantSHA256 string) ([]byte, error) {
	if size <= 0 {
		return nil, errors.New("download size must be positive")
	}
	resp, err := get(ctx, hc, rawURL, userAgent)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.ContentLength >= 0 && resp.ContentLength != size {
		return nil, fmt.Errorf("GET %s: size %d, want %d", redact(rawURL), resp.ContentLength, size)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), io.LimitReader(resp.Body, size+1))
	if err != nil {
		return nil, err
	}
	if n != size {
		return nil, fmt.Errorf("GET %s: got %d bytes, want %d", redact(rawURL), n, size)
	}
	sum := h.Sum(nil)
	if hex.EncodeToString(sum) != wantSHA256 {
		return nil, fmt.Errorf("GET %s: sha256 mismatch", redact(rawURL))
	}
	return sum, nil
}
