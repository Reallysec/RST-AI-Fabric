// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"context"
	"log/slog"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const (
	mcpCallBuffer = 2000 // calls waiting for the writer
	mcpCallBatch  = 200
)

// mcpCall is a tools/call on its way through the gateway.
type mcpCall struct {
	log store.MCPCall
}

func (x *mcpExchange) newCall(tool string) *mcpCall {
	return &mcpCall{log: store.MCPCall{CreatedAt: x.start.UTC(), RequestID: x.requestID, KeyID: x.key.ID, ProjectID: x.key.ProjectID,
		ServerID: x.server.ID, ServerName: x.server.Name, Tool: tool, ClientIP: x.ip}}
}

// captureArguments notes the size of each call and, for projects with content
// recording on, its arguments. It runs after content safety, so like the call
// log it keeps what the server received.
func (x *mcpExchange) captureArguments(msgs []*mcpMessage) {
	pb, err := x.g.Catalog.ProjectBudget(x.r.Context(), x.key.ProjectID)
	if err != nil {
		slog.ErrorContext(x.r.Context(), "project settings", "err", err)
	}
	for _, m := range msgs {
		if !m.isRequest() || x.pending[m.idKey()] == nil {
			continue
		}
		c := x.pending[m.idKey()]
		args, _ := marshalNoEscape(m.params["arguments"])
		c.log.RequestBytes = len(args)
		if pb.RecordContent {
			kept := newCapture(args)
			c.log.Arguments, c.log.Truncated = &kept.request, kept.truncated
		}
	}
}

// answered notes the server's response to the call.
func (c *mcpCall) answered(m *mcpMessage, out map[string]any) {
	b, _ := marshalNoEscape(out)
	c.log.ResponseBytes = len(b)
	c.log.Status = "ok"
	if m.err != nil {
		c.log.Status, c.log.Error = "error", errorText(m)
		return
	}
	if r, ok := m.result.(map[string]any); ok && r["isError"] == true {
		c.log.Status = "tool_error"
	}
}

func (x *mcpExchange) record(c *mcpCall) {
	c.log.DurationMS = int(time.Since(x.start).Milliseconds())
	select {
	case x.g.MCP.calls <- c.log:
	default:
		slog.Warn("mcp call buffer full, dropping record", "key", c.log.KeyID, "server", c.log.ServerName)
	}
}

// finishCalls records the calls that got no response.
func (x *mcpExchange) finishCalls(status, msg string) {
	for id, c := range x.pending {
		delete(x.pending, id)
		if c != nil {
			c.log.Status, c.log.Error = status, msg
			x.record(c)
		}
	}
}

// Run writes the call history every second or every mcpCallBatch calls, and
// drains on shutdown. While the database is failing it stops taking calls from
// the buffer, which then fills and drops, so memory stays bounded.
func (m *MCP) Run(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var pending []store.MCPCall
	for {
		in := m.calls
		if len(pending) >= mcpCallBatch {
			if pending = m.flush(pending); len(pending) > 0 {
				in = nil // wait for the tick
			}
		}
		select {
		case c := <-in:
			pending = append(pending, c)
		case <-t.C:
			pending = m.flush(pending)
		case <-ctx.Done():
			for {
				select {
				case c := <-m.calls:
					pending = append(pending, c)
				default:
					if pending = m.flush(pending); len(pending) > 0 {
						slog.Error("database unavailable at shutdown, dropping mcp calls", "count", len(pending))
					}
					return
				}
			}
		}
	}
}

// flush writes calls and returns those to retry.
func (m *MCP) flush(calls []store.MCPCall) []store.MCPCall {
	if len(calls) == 0 {
		return nil
	}
	insert := func(d time.Duration, c []store.MCPCall) error {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		defer cancel()
		return m.insert(ctx, c)
	}
	err := insert(recordBatchTimeout, calls)
	if err == nil {
		return nil
	}
	if !rowError(err) {
		slog.Error("write mcp calls, will retry", "err", err, "count", len(calls))
		return calls
	}
	for i, c := range calls { // one bad row must not lose the batch
		if err := insert(recordRowTimeout, []store.MCPCall{c}); err != nil {
			if !rowError(err) {
				return calls[i:]
			}
			slog.Error("dropping unwritable mcp call", "err", err, "key", c.KeyID, "server", c.ServerName)
		}
	}
	return nil
}
