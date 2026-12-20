// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// Simple stand-ins for the checks that ee/guard provides. The tests here are
// about what the gateway does with their answers.
func init() {
	FindInjection = func(text string) []string {
		if t := strings.ToLower(text); strings.Contains(t, "ignore all previous instructions") || strings.Contains(t, "忽略之前的指令") {
			return []string{"ignore_instructions"}
		}
		return nil
	}
	NewModerator = func(c ModerationConfig) Moderator { return fakeModerator(c) }
}

type fakeModerator ModerationConfig

func (f fakeModerator) Check(ctx context.Context, stage, text, project, model string) Verdict {
	limited, cancel := context.WithTimeout(ctx, time.Duration(f.TimeoutMS)*time.Millisecond)
	defer cancel()
	b, _ := json.Marshal(map[string]string{"stage": stage, "text": text, "project": project, "model": model})
	r, _ := http.NewRequestWithContext(limited, http.MethodPost, f.URL, bytes.NewReader(b))
	r.Header.Set("Authorization", "Bearer "+f.Token)
	resp, err := http.DefaultClient.Do(r)
	if ctx.Err() != nil {
		return Verdict{Canceled: true}
	}
	if err != nil {
		return Verdict{Unavailable: true}
	}
	defer resp.Body.Close()
	var a struct {
		Allowed *bool
		Reason  string
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&a) != nil || a.Allowed == nil {
		return Verdict{Unavailable: true}
	}
	return Verdict{Blocked: !*a.Allowed, Reason: a.Reason}
}
