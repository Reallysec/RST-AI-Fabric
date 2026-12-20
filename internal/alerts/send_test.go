// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package alerts

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

func TestSendRobots(t *testing.T) {
	var got map[string]any
	var query string
	reply := `{"code":0,"errcode":0}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = nil
		query = r.URL.RawQuery
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(reply))
	}))
	defer srv.Close()
	now := time.Unix(1_800_000_000, 0)
	msg := Message{Kind: "test", Title: "标题", Body: "内容", Time: now}
	ctx := context.Background()

	// Feishu: timestamp + sign = base64(HMAC-SHA256(key=ts+"\n"+secret, "")).
	if err := Send(ctx, &store.AlertChannel{Type: "feishu", Target: srv.URL, Secret: "s3"}, msg, SMTP{}); err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte("1800000000\ns3"))
	if got["sign"] != base64.StdEncoding.EncodeToString(mac.Sum(nil)) || got["msg_type"] != "text" {
		t.Fatalf("feishu body = %v", got)
	}
	if !strings.Contains(got["content"].(map[string]any)["text"].(string), "【标题】") {
		t.Fatal("feishu text missing title")
	}

	// DingTalk: sign in the query string.
	if err := Send(ctx, &store.AlertChannel{Type: "dingtalk", Target: srv.URL + "/robot/send?access_token=x", Secret: "d"}, msg, SMTP{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(query, "access_token=x&timestamp=1800000000000&sign=") {
		t.Fatalf("dingtalk query = %s", query)
	}

	// WeCom: non-zero errcode is an error.
	reply = `{"errcode":93000,"errmsg":"invalid webhook url"}`
	if err := Send(ctx, &store.AlertChannel{Type: "wecom", Target: srv.URL}, msg, SMTP{}); err == nil || !strings.Contains(err.Error(), "93000") {
		t.Fatalf("wecom error not detected: %v", err)
	}

	// Generic webhook carries structured fields.
	reply = `ok`
	if err := Send(ctx, &store.AlertChannel{Type: "webhook", Target: srv.URL}, msg, SMTP{}); err != nil {
		t.Fatal(err)
	}
	if got["kind"] != "test" || got["source"] != "rst-ai-fabric" {
		t.Fatalf("webhook body = %v", got)
	}

	// Email without SMTP configured fails clearly.
	if err := Send(ctx, &store.AlertChannel{Type: "email", Target: "a@b.c"}, msg, SMTP{}); err == nil || !strings.Contains(err.Error(), "SMTP") {
		t.Fatalf("email err = %v", err)
	}
}

// An SMTP server that accepts and then never answers must not block alert
// evaluation: the whole conversation has a deadline, and ctx cancels it.
func TestSendMailTarpit(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close() // hold the connection open, never write
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	cfg := SMTP{Host: "127.0.0.1", Port: addr.Port, From: "a@b.c"}
	msg := Message{Title: "t", Body: "b", Time: time.Now()}

	defer func(d time.Duration) { mailTimeout = d }(mailTimeout)
	mailTimeout = 200 * time.Millisecond
	for _, tlsOn := range []bool{false, true} {
		cfg.TLS = tlsOn
		start := time.Now()
		if err := sendMail(context.Background(), cfg, []string{"x@y.z"}, msg); err == nil {
			t.Fatalf("tls=%v: sendMail succeeded against a silent server", tlsOn)
		}
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("tls=%v: sendMail took %v", tlsOn, d)
		}
	}

	mailTimeout = time.Minute
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := sendMail(ctx, cfg, []string{"x@y.z"}, msg); err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("ctx deadline not honored: err=%v after %v", err, time.Since(start))
	}
}
