// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package alerts

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

const (
	// batchAlertAge is how old a batch's end may be when it is announced: long
	// enough for a restart or an outage of the channels, short enough that
	// turning the rule on does not announce last week's batches.
	batchAlertAge = time.Hour
	// batchAlertMax bounds the messages of one evaluation; the rest follow a
	// minute later.
	batchAlertMax = 20
)

// batchAlertTime is how long one evaluation goes on starting messages, so that
// a mail server that hangs costs the other alerts one timeout per channel, not
// twenty. A variable so tests can shorten it.
var batchAlertTime = 20 * time.Second

// checkBatches sends one message per batch that ended, with counts only:
// prompts, replies and error texts stay in the console.
func (e *Engine) checkBatches(ctx context.Context, rules Rules, now time.Time) {
	if !rules.BatchEnded {
		return
	}
	list, err := e.Store.UnannouncedBatches(ctx, now.Add(-batchAlertAge), batchAlertMax)
	if err != nil {
		slog.Error("alert batches", "err", err)
		return
	}
	start := time.Now()
	for _, b := range list {
		// Between messages only: one that is cut off may have arrived, and would
		// be sent again. Those left out are not claimed yet and follow next time.
		if time.Since(start) > batchAlertTime {
			return
		}
		title := map[string]string{"completed": "批量任务已完成", "failed": "批量任务失败", "expired": "批量任务超时未完成"}[b.Status]
		body := fmt.Sprintf("项目「%s」的批量任务 %s：共 %d 条，成功 %d 条，失败或未运行 %d 条。", b.ProjectName, b.ID, b.Total, b.Completed, b.Failed)
		if b.Total == 0 {
			body = fmt.Sprintf("项目「%s」的批量任务 %s 没有运行，原因见控制台“批量任务”。", b.ProjectName, b.ID)
		}
		e.Fire(ctx, "batch_ended", store.BatchAlertKey(b.ID), title+"："+b.ProjectName, body, now)
	}
}
