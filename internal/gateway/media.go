// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Image, audio and video endpoints (OpenAI format), served by the same pipeline as
// text. What differs lives in these files:
//
//   - media.go: prices, accepted inputs, which fields are screened, and what
//     a retained conversation keeps of the files.
//   - media_form.go: multipart/form-data uploads. handle() sees the text fields
//     as a JSON body; the files wait in request.form for each upstream attempt.
//   - media_relay.go: responses are streamed, never buffered, while the usage,
//     the number of images and any in-stream error are read on the way past.
//   - video.go: a video is a job that the client asks for again later.
//
// Only text is screened for blocked words and personal information. The
// content of images, audio and videos, uploaded or generated, is not.

const (
	mediaImage = "image"
	mediaAudio = "audio"
	mediaVideo = "video"
)

// cost is what the finished request is charged: tokens at the serving model's
// prices, plus its price per generated image, audio call or video.
func (req *request) cost() float64 {
	if req.served == nil {
		return 0
	}
	return (float64(req.tok.prompt)*req.served.InputPrice+float64(req.tok.completion)*req.served.OutputPrice)/1e6 +
		float64(req.units)*req.served.RequestPrice
}

// requestedUnits is how many priced units a media request asks for: its
// images (n), or one audio call or video; 0 for other endpoints.
func requestedUnits(ep endpoint, body map[string]any) int {
	switch ep.media {
	case mediaImage:
		return completions(body, ep.path)
	case mediaAudio, mediaVideo:
		return 1
	}
	return 0
}

// estimateTokens is charged to a client that left before the upstream's usage
// was read, so that hanging up early is not free on a model priced by token:
// the text at ~3 bytes per token, and defaultOutputEstimate output tokens for
// each image or audio call asked for, as held for prepaid projects. Uploaded
// files are not counted, and neither is max_tokens, which the caller sets.
// Models without token prices are charged by RequestPrice alone.
func (req *request) estimateTokens() tokens {
	if req.served.InputPrice <= 0 && req.served.OutputPrice <= 0 {
		return tokens{}
	}
	text := 0
	for k := range mediaText {
		if s, ok := req.body[k].(string); ok {
			text += len(s)
		}
	}
	return tokens{prompt: (text + 2) / 3, completion: defaultOutputEstimate * requestedUnits(req.ep, req.body)}
}

// deniedUpload is deniedInput for the endpoints that take a file: a model that
// refuses images cannot edit them, one that refuses audio cannot transcribe.
// Generating images or speech from text sends no media, so it stays allowed.
// A video may start from a picture or be made from text alone.
func deniedUpload(m *store.Model, req *request) string {
	ep := req.ep
	switch {
	case ep.media == mediaVideo && m.BlockImage && (req.form != nil && len(req.form.files) > 0 || hasReference(req.body)):
		return "image or video"
	case ep.upload && ep.media == mediaImage && m.BlockImage:
		return "image or video"
	case ep.upload && ep.media == mediaAudio && m.BlockAudio:
		return "audio"
	}
	return ""
}

func hasReference(body map[string]any) bool {
	for k := range body {
		if strings.Contains(k, "reference") {
			return true
		}
	}
	return false
}

// mediaText are the fields that carry the caller's words. They are always
// screened, and always text in a form, even when sent as a file part.
var mediaText = map[string]bool{"prompt": true, "input": true, "instructions": true, "negative_prompt": true}

// mediaOptions are fields whose values are identifiers, like skipKeys.
var mediaOptions = map[string]bool{"voice": true, "size": true, "language": true, "output_format": true, "stream_format": true,
	"image_reference": true, "video_reference": true, "audio_reference": true}

// screenedBody is the part of a request body that content safety looks at:
// all of it for text endpoints. Media requests leave out options and embedded
// files (a reference voice in base64), where a match would be a coincidence.
// Screening may rewrite it in place; pass it to applyScreened afterwards.
func (req *request) screenedBody() map[string]any {
	if req.ep.media == "" {
		return req.body
	}
	out := map[string]any{}
	for k, v := range req.body {
		if s, ok := v.(string); mediaOptions[k] || ok && !mediaText[k] && looksBinary(s) {
			continue
		}
		out[k] = v
	}
	return out
}

func (req *request) applyScreened(screened map[string]any) {
	if req.ep.media != "" {
		maps.Copy(req.body, screened)
	}
}

// recordable is the request kept for projects that retain conversations: the
// text fields, with a short placeholder for every file.
func (req *request) recordable() []byte {
	v := any(req.body)
	if req.ep.media != "" {
		body := withoutBinary("", req.body).(map[string]any)
		if req.form != nil {
			for _, f := range req.form.files {
				files, _ := body[f.name].([]any)
				body[f.name] = append(files, fmt.Sprintf("[%s, %d bytes]", truncate(f.contentType, 100), f.size))
			}
		}
		v = body
	}
	b, _ := json.Marshal(v)
	return b
}

const binaryOmitted = "[binary data omitted]"

// withoutBinary copies a decoded JSON value with base64 data replaced by a placeholder.
func withoutBinary(key string, v any) any {
	switch t := v.(type) {
	case string:
		if key == "b64_json" || key == "audio" || !mediaText[key] && looksBinary(t) {
			return binaryOmitted
		}
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = withoutBinary(key, e)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[k] = withoutBinary(k, e)
		}
		return out
	}
	return v
}

// looksBinary reports whether s is a data URL or a long run of base64.
func looksBinary(s string) bool {
	if strings.HasPrefix(s, "data:") {
		return true
	}
	if len(s) < 512 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("+/-_=\r\n", c) >= 0) {
			return false
		}
	}
	return true
}
