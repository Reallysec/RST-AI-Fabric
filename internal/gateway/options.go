// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"slices"
	"strings"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// Model request options: the thinking mode is applied per upstream
// (adapter.Upstream.Thinking), the output cap and the accepted inputs in serve.

// Content part types that carry media, in OpenAI chat (plus vLLM's video_url
// and audio_url), Responses and Anthropic Messages requests.
var (
	imageParts = map[string]bool{"image_url": true, "input_image": true, "image": true, "image_pil": true, "image_embeds": true, "video_url": true, "video": true}
	audioParts = map[string]bool{"input_audio": true, "audio_url": true, "audio_embeds": true}
	// vLLM also takes parts without a type and tells them by these keys.
	imageKeys = []string{"image_url", "image_pil", "image_embeds", "video_url"}
	audioKeys = []string{"input_audio", "audio_url", "audio_embeds"}
)

// deniedInput names the first media kind in the request's content that m
// refuses ("image or video", "audio"), or "" when it refuses none of them.
func deniedInput(m *store.Model, body map[string]any) string {
	if !m.BlockImage && !m.BlockAudio {
		return ""
	}
	image, audio := mediaIn(body["messages"])
	for _, f := range promptFields { // score and rerank take content parts as well
		i, a := mediaIn(body[f])
		image, audio = image || i, audio || a
	}
	switch {
	case image && m.BlockImage:
		return "image or video"
	case audio && m.BlockAudio:
		return "audio"
	}
	return ""
}

// mediaIn reports whether v (messages, at any depth: tool results can hold
// images too) contains image/video or audio content parts.
func mediaIn(v any) (image, audio bool) {
	switch t := v.(type) {
	case []any:
		for _, e := range t {
			i, a := mediaIn(e)
			image, audio = image || i, audio || a
		}
	case map[string]any:
		typ, _ := t["type"].(string)
		if strings.HasSuffix(typ, "tool_use") {
			return false, false // a tool call's own arguments, whatever they are named
		}
		given := func(k string) bool { return t[k] != nil && t[k] != "" }
		image = imageParts[typ] || slices.ContainsFunc(imageKeys, given)
		audio = audioParts[typ] || slices.ContainsFunc(audioKeys, given)
		for _, e := range t {
			i, a := mediaIn(e)
			image, audio = image || i, audio || a
		}
	}
	return image, audio
}
