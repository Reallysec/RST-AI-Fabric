// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package adapter

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
)

type obj = map[string]any

func str(v any) string { s, _ := v.(string); return s }

func asObj(v any) obj { m, _ := v.(map[string]any); return m }

func asArr(v any) []any { a, _ := v.([]any); return a }

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

func toInt(v any) int { f, _ := toFloat(v); return int(f) }

// decode parses a JSON object keeping numbers as json.Number.
func decode(b []byte) (obj, error) {
	var m obj
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

func decodeAny(b []byte) any {
	var v any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return nil
	}
	return v
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func clone(m obj) obj {
	out := make(obj, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	return out
}

// setThinking sets chat_template_kwargs.enable_thinking (Qwen3-style chat
// templates) on a copy of the kwargs, so the client's map is not changed.
func setThinking(out obj, on bool) {
	kw, _ := out["chat_template_kwargs"].(obj)
	kw = clone(kw)
	kw["enable_thinking"] = on
	out["chat_template_kwargs"] = kw
}

// copyKeys copies the listed keys from src to dst when present and non-nil.
func copyKeys(dst, src obj, keys ...string) {
	for _, k := range keys {
		if v, ok := src[k]; ok && v != nil {
			dst[k] = v
		}
	}
}

// randomID and now are variables so tests can make output deterministic.
var randomID = func(prefix string) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

var now = func() int64 { return time.Now().Unix() }

// parseDataURL splits "data:image/png;base64,AAAA" into media type and data.
func parseDataURL(u string) (mediaType, data string, ok bool) {
	rest, found := strings.CutPrefix(u, "data:")
	if !found {
		return "", "", false
	}
	meta, data, found := strings.Cut(rest, ",")
	if !found {
		return "", "", false
	}
	mediaType, enc, _ := strings.Cut(meta, ";")
	if enc != "base64" {
		return "", "", false
	}
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	return mediaType, data, true
}

// guessImageType picks a MIME type from an image URL's extension.
func guessImageType(u string) string {
	p, _, _ := strings.Cut(strings.ToLower(u), "?")
	switch {
	case strings.HasSuffix(p, ".png"):
		return "image/png"
	case strings.HasSuffix(p, ".gif"):
		return "image/gif"
	case strings.HasSuffix(p, ".webp"):
		return "image/webp"
	case strings.HasSuffix(p, ".heic"):
		return "image/heic"
	}
	return "image/jpeg"
}

// parseArgs turns an OpenAI tool-call arguments string into an object.
func parseArgs(s string) obj {
	if strings.TrimSpace(s) == "" {
		return obj{}
	}
	if m, err := decode([]byte(s)); err == nil && m != nil {
		return m
	}
	return obj{} // malformed arguments: send an empty input rather than fail the turn
}

// textOf joins the text of an OpenAI message content (string or parts).
func textOf(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, p := range c {
			pm := asObj(p)
			if t := str(pm["text"]); t != "" && (pm["type"] == "text" || pm["type"] == nil || pm["type"] == "input_text") {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}
