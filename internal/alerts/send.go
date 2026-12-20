// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

// Package alerts evaluates alert rules and delivers notifications to
// webhook, Feishu, WeCom, DingTalk and email channels.
package alerts

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// SMTP is the outgoing mail configuration (stored in system settings).
type SMTP struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
	From     string `json:"from"`
	TLS      bool   `json:"tls"` // true: implicit TLS (465); false: STARTTLS when offered (587/25)
}

// Message is one notification.
type Message struct {
	Kind, Title, Body string
	Time              time.Time
}

func (m Message) text() string {
	return fmt.Sprintf("【%s】\n%s\n时间：%s", m.Title, m.Body, m.Time.Format("2006-01-02 15:04:05"))
}

var httpClient = &http.Client{Timeout: 10 * time.Second}

// Send delivers m to channel c.
func Send(ctx context.Context, c *store.AlertChannel, m Message, mail SMTP) error {
	switch c.Type {
	case "webhook":
		return postJSON(ctx, c.Target, map[string]any{"kind": m.Kind, "title": m.Title, "message": m.Body,
			"time": m.Time.Format(time.RFC3339), "source": "rst-ai-fabric"}, nil)
	case "feishu":
		body := map[string]any{"msg_type": "text", "content": map[string]string{"text": m.text()}}
		if c.Secret != "" {
			ts := strconv.FormatInt(m.Time.Unix(), 10)
			mac := hmac.New(sha256.New, []byte(ts+"\n"+c.Secret))
			body["timestamp"], body["sign"] = ts, base64.StdEncoding.EncodeToString(mac.Sum(nil))
		}
		return postJSON(ctx, c.Target, body, checkCode("code", "StatusCode"))
	case "wecom":
		return postJSON(ctx, c.Target, map[string]any{"msgtype": "text", "text": map[string]string{"content": m.text()}}, checkCode("errcode"))
	case "dingtalk":
		target := c.Target
		if c.Secret != "" {
			ts := strconv.FormatInt(m.Time.UnixMilli(), 10)
			mac := hmac.New(sha256.New, []byte(c.Secret))
			mac.Write([]byte(ts + "\n" + c.Secret))
			sep := "&"
			if !strings.Contains(target, "?") {
				sep = "?"
			}
			target += sep + "timestamp=" + ts + "&sign=" + url.QueryEscape(base64.StdEncoding.EncodeToString(mac.Sum(nil)))
		}
		return postJSON(ctx, target, map[string]any{"msgtype": "text", "text": map[string]string{"content": m.text()}}, checkCode("errcode"))
	case "email":
		return sendMail(ctx, mail, splitList(c.Target), m)
	}
	return fmt.Errorf("unknown channel type %q", c.Type)
}

// checkCode returns a validator that fails unless the first present field is 0.
func checkCode(fields ...string) func([]byte) error {
	return func(b []byte) error {
		var resp map[string]any
		if json.Unmarshal(b, &resp) != nil {
			return nil
		}
		for _, f := range fields {
			if v, ok := resp[f]; ok {
				if n, ok := v.(float64); ok && n != 0 {
					return fmt.Errorf("robot returned %s=%v: %s", f, v, truncate(string(b), 200))
				}
				return nil
			}
		}
		return nil
	}
}

func postJSON(ctx context.Context, target string, body any, check func([]byte) error) error {
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return errors.New("invalid URL")
	}
	raw, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncate(string(b), 200))
	}
	if check != nil {
		return check(b)
	}
	return nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' }) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// mailTimeout bounds a whole SMTP conversation: a server that accepts the
// connection and then stalls must not block alert evaluation. A variable so
// tests can shorten it.
var mailTimeout = 30 * time.Second

func sendMail(ctx context.Context, cfg SMTP, to []string, m Message) error {
	if cfg.Host == "" {
		return errors.New("SMTP is not configured (系统设置 → 邮件)")
	}
	if len(to) == 0 {
		return errors.New("no recipients")
	}
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	tlsCfg := &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}
	deadline := time.Now().Add(mailTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	raw, err := (&net.Dialer{Timeout: 10 * time.Second, Deadline: deadline}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	// The deadline covers every read and write after the dial, including the
	// TLS handshakes; cancelling ctx expires it at once.
	if err := raw.SetDeadline(deadline); err != nil {
		raw.Close()
		return err
	}
	defer context.AfterFunc(ctx, func() { _ = raw.SetDeadline(time.Now()) })()
	conn := raw
	if cfg.TLS {
		conn = tls.Client(raw, tlsCfg)
	}
	c, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		conn.Close()
		return err
	}
	if !cfg.TLS {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(tlsCfg); err != nil {
				c.Close()
				return err
			}
		}
	}
	defer c.Close()
	if cfg.Username != "" {
		if err := c.Auth(smtp.PlainAuth("", cfg.Username, cfg.Password, cfg.Host)); err != nil {
			return err
		}
	}
	if err := c.Mail(cfg.From); err != nil {
		return err
	}
	for _, r := range to {
		if err := c.Rcpt(r); err != nil {
			return fmt.Errorf("recipient %s: %w", r, err)
		}
	}
	wc, err := c.Data()
	if err != nil {
		return err
	}
	msg := "From: " + cfg.From + "\r\nTo: " + strings.Join(to, ", ") + "\r\nSubject: " + mime.BEncoding.Encode("UTF-8", "[RST AI Fabric] "+m.Title) +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\nDate: " +
		m.Time.Format(time.RFC1123Z) + "\r\n\r\n" + wrap76(base64.StdEncoding.EncodeToString([]byte(m.text())))
	if _, err := wc.Write([]byte(msg)); err != nil {
		return err
	}
	if err := wc.Close(); err != nil {
		return err
	}
	return c.Quit()
}

func wrap76(s string) string {
	var b strings.Builder
	for len(s) > 76 {
		b.WriteString(s[:76] + "\r\n")
		s = s[76:]
	}
	b.WriteString(s + "\r\n")
	return b.String()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
