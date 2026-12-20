// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package store

import (
	"context"
	"testing"
	"time"
)

func TestLogSafetyNoteDB(t *testing.T) {
	st := openTestDB(t)
	ctx := context.Background()
	if _, err := st.DB.Exec(ctx, `DELETE FROM request_logs WHERE key_id = 'key_note'`); err != nil {
		t.Fatal(err)
	}
	note := "injection:ignore_instructions"
	now := time.Now()
	if err := st.InsertLogs(ctx, []RequestLog{
		{CreatedAt: now, KeyID: "key_note", Model: "m", StatusCode: 200, SafetyNote: &note},
		{CreatedAt: now.Add(-time.Second), KeyID: "key_note", Model: "m", StatusCode: 200},
	}); err != nil {
		t.Fatal(err)
	}
	logs, _, err := st.ListLogs(ctx, LogFilter{KeyID: "key_note", Page: 1, PageSize: 10})
	if err != nil || len(logs) != 2 {
		t.Fatalf("%d logs, %v", len(logs), err)
	}
	if n := logs[0].SafetyNote; n == nil || *n != note || logs[1].SafetyNote != nil || logs[0].RouteNote != nil {
		t.Errorf("notes = %v, %v", n, logs[1].SafetyNote)
	}
}
