// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// The batch worker runs the lines of /v1/batches through handle(), like any
// request of the key that created the batch: model allowlist, budgets,
// balance, quota, content safety, metering and logging apply when a line
// runs. What differs, all keyed on the priority "batch" that only the worker
// sets:
//
//   - Lines queue below every key priority, at most Concurrency of them run
//     at once, and they leave some of a model's slots free (Scheduler).
//   - The key's RPM, TPM and concurrency limits cap a batch too, but in a
//     count of their own, so a batch never uses up the allowance of the
//     key's interactive requests.
//   - The requested model is waited for, never replaced by a fallback or
//     long-context model (see routing.go).
//   - A line may take as long as batchLineTime to generate.
//   - The response cache is read but not written.
//
// Every finished line is saved at once. After a restart or failover a batch
// goes on with the lines that have no result; only lines in flight at a
// crash can run twice.

// priorityBatch ranks below every key priority.
const priorityBatch = "batch"

const (
	batchTick      = 2 * time.Second
	batchSweepTick = time.Minute
	batchDrainTime = 5 * time.Second  // shutdown: lines in flight may still finish
	batchSaveTime  = 15 * time.Second // shutdown: then results must be written
	maxBatchErrors = 100              // validation errors reported per batch
	maxCustomID    = 512

	// maxLineFailures is how often the model server may fail a line (502, 503,
	// 504) before the line is given up. A server that can't be connected to does
	// not count, so an outage does not fail a batch. With batchFailMin doubling in between,
	// that is after about half an hour: long enough for a restart that loads a
	// large model, and few enough hits by a request that crashes the server.
	maxLineFailures = 8
)

// Variables for tests.
var (
	// The wait after a busy or rate-limited answer, and the pause of the whole
	// batch after any failure, double from batchRetryMin to batchRetryMax.
	batchRetryMin = time.Second
	batchRetryMax = time.Minute
	// batchFailMin is the wait before a failed line's first retry; it doubles.
	batchFailMin = 15 * time.Second
	// batchLineTime bounds one attempt at a line.
	batchLineTime = 30 * time.Minute
	// batchQueueTime is how long a line waits for a slot of its model. Short,
	// because the line holds one of the worker's slots, which a batch for an
	// idle model could use.
	batchQueueTime = time.Second
)

func isBatch(k *store.APIKey) bool { return k.Priority == priorityBatch }

// queueTimeout is how long a request of k may wait for a slot of its model.
func (g *Gateway) queueTimeout(k *store.APIKey) time.Duration {
	if isBatch(k) {
		return min(g.QueueTimeout, batchQueueTime)
	}
	return g.QueueTimeout
}

// newBatchClient is the HTTP client for batch lines. They are not streamed,
// so the response header arrives only when the whole answer is generated.
func newBatchClient(tr *http.Transport) *http.Client {
	tr = tr.Clone()
	tr.ResponseHeaderTimeout = batchLineTime
	return adapter.NewClient(instrumentTransport(tr))
}

// client returns the HTTP client for requests of k.
func (g *Gateway) client(k *store.APIKey) *http.Client {
	if isBatch(k) && g.batch.http != nil {
		return g.batch.http
	}
	return g.HTTP
}

// isHeaderTimeout reports whether err is the upstream taking too long to
// answer, as opposed to not being reachable.
func isHeaderTimeout(err error) bool {
	var ne net.Error
	var op *net.OpError // dialling, reading or writing failed
	return errors.As(err, &ne) && ne.Timeout() && !errors.As(err, &op)
}

// isDialError reports whether err is a connection that could not be opened.
func isDialError(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// Why a running batch is stopped (context causes).
var (
	errBatchCancel = errors.New("batch cancelled")
	errBatchGone   = errors.New("batch deleted")
)

// limiterID is the rate limit counter a request uses.
func limiterID(k *store.APIKey) string {
	if isBatch(k) {
		return k.ID + ":batch"
	}
	return k.ID
}

type batchWorker struct {
	g  *Gateway
	st *store.Store
	// soft ends when no new line may start, hard when lines in flight are
	// aborted as well; hard implies soft.
	soft, hard context.Context
	config     atomic.Pointer[BatchConfig]
	wg         sync.WaitGroup

	mu      sync.Mutex
	running map[string]context.CancelCauseFunc // batch id -> stop
	slots   chan struct{}                      // holds one element per line in flight
}

// StartBatches runs the batch worker until ctx is done or stop is called.
// stop lets lines in flight finish for a moment, aborts the rest (they run
// again later) and returns once every result is saved. Call it before the
// usage recorder stops.
func (g *Gateway) StartBatches(ctx context.Context) (stop func()) {
	hard, abort := context.WithCancel(ctx)
	soft, drain := context.WithCancel(hard)
	w := &batchWorker{g: g, st: g.Catalog.store, soft: soft, hard: hard, running: map[string]context.CancelCauseFunc{}}
	w.config.Store(&BatchConfig{})
	done := make(chan struct{})
	w.wg.Add(1)
	go w.sweep()
	go func() {
		defer close(done)
		w.supervise()
		w.wg.Wait()
	}()
	return func() {
		drain()
		select {
		case <-done:
		case <-time.After(batchDrainTime):
			abort()
			select {
			case <-done:
			case <-time.After(batchSaveTime):
				slog.Error("batch worker did not stop in time")
			}
		}
		abort()
	}
}

// supervise keeps one goroutine per batch that has not ended and tells it
// about cancellations.
func (w *batchWorker) supervise() {
	t := time.NewTicker(batchTick)
	defer t.Stop()
	for {
		if err := w.refresh(); err != nil && w.soft.Err() == nil {
			slog.Error("batch worker", "err", err)
		}
		select {
		case <-w.soft.Done():
			return
		case <-w.g.batchKick():
		case <-t.C:
		}
	}
}

func (w *batchWorker) refresh() error {
	cfg, err := w.g.BatchConfig(w.soft)
	if err != nil {
		return err
	}
	active, err := w.st.ActiveBatches(w.soft)
	if err != nil {
		return err
	}
	w.config.Store(&cfg)
	w.mu.Lock()
	defer w.mu.Unlock()
	if n := min(max(cfg.Concurrency, 1), MaxBatchConcurrency); cap(w.slots) != n {
		w.slots = make(chan struct{}, n) // lines in flight release the channel they took
	}
	seen := map[string]bool{}
	for _, b := range active {
		seen[b.ID] = true
		stop := w.running[b.ID]
		if stop == nil {
			ctx, cancel := context.WithCancelCause(w.hard)
			w.running[b.ID] = cancel
			w.wg.Add(1)
			go w.runBatch(ctx, cancel, b.ID)
		} else if b.Status == "cancelling" {
			stop(errBatchCancel)
		}
	}
	for id, stop := range w.running {
		if !seen[id] { // just ended, or its project was deleted
			stop(errBatchGone)
		}
	}
	return nil
}

func (w *batchWorker) slotChan() chan struct{} {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.slots
}

// mayRun reports whether lines may start now: the feature is on and the
// daily window is open. Otherwise batches wait.
func (w *batchWorker) mayRun() bool {
	return w.config.Load().open(time.Now())
}

// sweep deletes expired files and what deleted projects left behind.
func (w *batchWorker) sweep() {
	defer w.wg.Done()
	t := time.NewTicker(batchSweepTick)
	defer t.Stop()
	for {
		now := time.Now()
		n, err := w.st.SweepBatches(w.soft, now, now.Add(-2*batchUploadTime))
		if err != nil && w.soft.Err() == nil {
			slog.Error("batch file cleanup", "err", err, "deleted", n)
		} else if n > 0 {
			slog.Info("batch file cleanup", "deleted", n)
		}
		select {
		case <-w.soft.Done():
			return
		case <-t.C:
		}
	}
}

// runBatch takes a batch from wherever it stands to its end. Returning early
// (an error, or a state changed by someone else) is fine: the batch is still
// active, so the next refresh starts it again.
func (w *batchWorker) runBatch(ctx context.Context, cancel context.CancelCauseFunc, id string) {
	defer w.wg.Done()
	defer func() {
		cancel(nil)
		w.mu.Lock()
		delete(w.running, id)
		w.mu.Unlock()
	}()
	// Read again: the list it came from may be older than the batch's end.
	b, err := w.st.GetBatch(ctx, id)
	if err == nil && !b.Ended() {
		dctx, done := context.WithDeadline(ctx, b.ExpiresAt)
		defer done()
		err = w.advance(dctx, b)
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) && w.soft.Err() == nil {
		slog.Error("batch", "err", err, "batch", id)
	}
}

// advance runs the batch's remaining steps. ctx ends at its completion
// window or when it is cancelled.
func (w *batchWorker) advance(ctx context.Context, b *store.Batch) error {
	if b.Status == "validating" && ctx.Err() == nil {
		errs, total, err := w.g.checkBatchFile(ctx, w.soft, b.InputFileID, b.Endpoint, nil)
		switch {
		case w.soft.Err() != nil:
			return nil
		case ctx.Err() != nil: // cancelled or expired: settle below
		case err != nil:
			return err
		case len(errs) > 0:
			return w.st.EndBatch(w.hard, b, "failed", errs, time.Now())
		default:
			out, errID := batchID("file-"), batchID("file-")
			if err := w.st.StartBatch(w.hard, b, out, errID, total, time.Now()); err != nil {
				return err
			}
			b.Status, b.OutputFileID, b.ErrorFileID = "in_progress", &out, &errID
		}
	}
	if b.Status == "in_progress" {
		err := w.process(ctx, b)
		if errors.Is(err, store.ErrBatchStorageFull) {
			return w.endFull(b)
		}
		if err != nil {
			return err
		}
	}
	if w.soft.Err() != nil || errors.Is(context.Cause(ctx), errBatchGone) {
		return nil
	}
	return w.settle(b.ID)
}

// settle ends a batch that has nothing left to run. Lines without a result
// get a batch_cancelled or batch_expired line in the error file.
func (w *batchWorker) settle(id string) error {
	b, err := w.st.GetBatch(w.hard, id)
	if err != nil {
		return err
	}
	var pending []int
	if b.OutputFileID != nil {
		if pending, err = w.st.PendingBatchLines(w.hard, b); err != nil {
			return err
		}
	}
	status := ""
	switch {
	case b.Ended():
		return nil
	case b.Status == "cancelling":
		status = "cancelled"
		err = w.fillErrors(b, pending, "batch_cancelled", "This request was not executed because the batch was cancelled.")
	case b.Status == "validating" || len(pending) > 0:
		if time.Now().Before(b.ExpiresAt) {
			return nil
		}
		status = "expired"
		err = w.fillErrors(b, pending, "batch_expired", "This request could not be executed before the completion window expired.")
	default:
		status = "completed"
		if b.Status == "in_progress" {
			if ok, err := w.st.FinalizeBatch(w.hard, id, time.Now()); err != nil || !ok {
				return err
			}
		}
	}
	if err != nil {
		return err
	}
	return w.st.EndBatch(w.hard, b, status, nil, time.Now())
}

// endFull fails a batch whose results no longer fit into the project's
// storage. Finished results stay available; every other line gets a short
// error line, which is written past the limit.
func (w *batchWorker) endFull(b *store.Batch) error {
	pending, err := w.st.PendingBatchLines(w.hard, b)
	if err != nil {
		return err
	}
	if err := w.fillErrors(b, pending, codeStorageFull, "This request was not executed: "+storageFullMessage+"."); err != nil {
		return err
	}
	return w.st.EndBatch(w.hard, b, "failed", []store.BatchError{{Code: codeStorageFull, Message: storageFullMessage}}, time.Now())
}

func (w *batchWorker) fillErrors(b *store.Batch, pending []int, code, msg string) error {
	for after := 0; len(pending) > 0; {
		page, err := w.st.BatchFilePage(w.soft, b.InputFileID, after, batchPageBytes)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			return nil
		}
		after = page[len(page)-1].No
		var out []store.BatchLine
		for _, l := range page {
			if len(pending) > 0 && pending[0] == l.No { // both in line order
				pending = pending[1:]
				in, _ := parseBatchLine(l.Content)
				out = append(out, store.BatchLine{No: l.No, Content: encodeBatchResult(batchResult{
					CustomID: in.CustomID, Error: &batchResultError{Code: code, Message: msg}})})
			}
		}
		if err := w.st.SaveBatchResults(w.soft, b, false, out, 0); err != nil {
			return err
		}
	}
	return nil
}

// ---------- validation ----------

// batchInput is one line of an input file.
type batchInput struct {
	CustomID string          `json:"custom_id"`
	Method   string          `json:"method"`
	URL      string          `json:"url"`
	Body     json.RawMessage `json:"body"`
}

// model is the model a valid line asks for.
func (in batchInput) model() string {
	var body struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(in.Body, &body)
	return body.Model
}

func parseBatchLine(content []byte) (batchInput, error) {
	var in batchInput
	// Windows editors put a byte order mark at the start of the file.
	err := json.Unmarshal(bytes.TrimPrefix(content, []byte("\xef\xbb\xbf")), &in)
	return in, err
}

// checkBatchLine returns what is wrong with a line ("" = nothing).
func checkBatchLine(content []byte, endpoint string) (in batchInput, code, param, msg string) {
	in, err := parseBatchLine(content)
	if err != nil {
		return in, "invalid_json_line", "", "This line is not parseable as valid JSON."
	}
	var body struct {
		Model  any `json:"model"`
		Stream any `json:"stream"`
	}
	bodyErr := json.Unmarshal(in.Body, &body)
	model, _ := body.Model.(string)
	switch {
	case in.CustomID == "":
		return in, "missing_required_parameter", "custom_id", "Missing required parameter: 'custom_id'."
	case len(in.CustomID) > maxCustomID:
		return in, "invalid_custom_id", "custom_id", fmt.Sprintf("custom_id is longer than %d bytes.", maxCustomID)
	case in.Method != http.MethodPost:
		return in, "invalid_method", "method", "method must be POST."
	case in.URL != endpoint:
		return in, "mismatched_endpoint", "url", fmt.Sprintf("url must be the batch's endpoint, %s.", endpoint)
	case len(in.Body) == 0 || bodyErr != nil || string(in.Body) == "null":
		return in, "missing_required_parameter", "body", "body must be a JSON object."
	case model == "":
		return in, "missing_required_parameter", "body.model", "Missing required parameter: 'body.model'."
	case body.Stream != nil && body.Stream != false:
		return in, "unsupported_parameter", "body.stream", "Streaming is not supported in a batch."
	}
	return in, "", "", ""
}

// checkBatchFile checks a whole input file, or as much of it as it gets done
// before stop ends. The model itself is checked when a line runs, like
// everything else that can change until then; checkModel, if set, looks at it
// now as well.
func (g *Gateway) checkBatchFile(ctx, stop context.Context, fileID, endpoint string, checkModel func(name string) (code, msg string, err error)) (errs []store.BatchError, total int, err error) {
	ids := map[string]bool{}
	for after := 0; stop.Err() == nil; {
		page, err := g.Catalog.store.BatchFilePage(ctx, fileID, after, batchPageBytes)
		if err != nil {
			return nil, 0, err
		}
		if len(page) == 0 {
			break
		}
		for _, l := range page {
			total++
			in, code, param, msg := checkBatchLine(l.Content, endpoint)
			if code == "" && ids[in.CustomID] {
				code, param, msg = "duplicate_custom_id", "custom_id", "The custom_id of this line is a duplicate of another request."
			}
			ids[in.CustomID] = true
			if code == "" && checkModel != nil {
				param = "body.model"
				if code, msg, err = checkModel(in.model()); err != nil {
					return nil, 0, err
				}
			}
			if code == "" {
				continue
			}
			e := store.BatchError{Code: code, Message: msg, Line: &l.No}
			if param != "" {
				e.Param = &param
			}
			if errs = append(errs, e); len(errs) >= maxBatchErrors {
				return errs, total, nil
			}
		}
		after = page[len(page)-1].No
	}
	return errs, total, nil
}

// ---------- running lines ----------

type lineState int

const (
	lineDone    lineState = iota // its result is saved
	lineWait                     // the model is busy, a limit is reached: run it again later
	lineFailed                   // the model server failed it: again, up to maxLineFailures times
	lineAborted                  // the batch was stopped while it ran
	lineFull                     // no room for its result
)

type lineOutcome struct {
	no      int
	state   lineState
	started time.Time
	// keyMax is the key's concurrency limit (0 = none).
	keyMax int
	// reason is why the line has to run again (Wait* in batch_progress.go).
	reason string
}

type retryLine struct {
	no int
	at time.Time
}

// batchBackoff is the wait after the nth busy answer in a row.
func batchBackoff(n int) time.Duration {
	d := batchRetryMin
	for ; n > 1 && d < batchRetryMax; n-- {
		d *= 2
	}
	return min(d, batchRetryMax)
}

// process runs the lines that have no result, returning when all have one,
// when ctx ends or when the worker stops; no line is in flight by then. It
// fails with ErrBatchStorageFull when a result finds no room.
//
// It feels its way: one line at a time at first and one more for every
// answer. After a busy answer it goes on with as many as are still running,
// after a failure with half as many, and starts nothing for a growing pause.
// A line to be retried goes behind all that have not run yet, so one request
// that always breaks its model server cannot hold up the others.
func (w *batchWorker) process(ctx context.Context, b *store.Batch) error {
	ctx, abort := context.WithCancel(ctx)
	defer abort()
	queue, err := w.st.PendingBatchLines(ctx, b)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	var (
		retries  []retryLine
		waits    = map[int]int{} // per line, in a row
		fails    = map[int]int{} // per line, in all
		outcomes = make(chan lineOutcome)
		inflight = 0
		limit    = 1
		failures = 0 // in a row
		failedAt time.Time
		pause    time.Time // no line starts before
	)
	defer func() {
		for ; inflight > 0; inflight-- {
			<-outcomes
		}
	}()
	live := w.g.batch.live.start(b.ID)
	defer w.g.batch.live.end(b.ID)
	// pauseAfter holds back new lines after a busy or failed one. Lines that
	// ran side by side fail together: that counts once.
	pauseAfter := func(o lineOutcome, now time.Time) bool {
		if !o.started.After(failedAt) {
			return false
		}
		failures++
		failedAt = now
		pause = now.Add(batchBackoff(failures))
		return true
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for len(queue)+len(retries)+inflight > 0 {
		if ctx.Err() != nil || w.soft.Err() != nil {
			return nil
		}
		now := time.Now()
		wake := time.Second // the window, setting or license may change
		if d := pause.Sub(now); d > 0 {
			wake = min(wake, d)
		}
		due := -1 // the retry to run; lines that have not run yet come first
		if len(queue) == 0 {
			for i, r := range retries {
				if d := r.at.Sub(now); d <= 0 {
					due = i
					break
				} else {
					wake = min(wake, d)
				}
			}
		}
		var slots chan struct{} // nil blocks
		if !w.mayRun() {
			live.paused()
		} else if (due >= 0 || len(queue) > 0) && inflight < limit && !now.Before(pause) {
			slots = w.slotChan()
		}
		if len(queue)+inflight == 0 && due < 0 { // only lines that failed are left, and none is due
			live.waiting(WaitRetry)
		}
		timer.Reset(wake)
		select {
		case <-ctx.Done():
		case <-w.soft.Done():
		case <-timer.C:
		case slots <- struct{}{}:
			if ctx.Err() != nil || w.soft.Err() != nil { // select picks at random when both are ready
				<-slots
				return nil
			}
			var no int
			if due >= 0 {
				no = retries[due].no
				retries = slices.Delete(retries, due, due+1)
			} else {
				no, queue = queue[0], queue[1:]
			}
			inflight++
			last := fails[no]+1 >= maxLineFailures
			go func() {
				o := w.runLine(ctx, b, no, last)
				<-slots
				outcomes <- o
			}()
		case o := <-outcomes:
			inflight--
			if o.reason != "" && inflight == 0 { // while others are at work the batch is not waiting
				live.waiting(o.reason)
			}
			switch o.state {
			case lineDone:
				live.done(time.Now())
				failures = 0
				delete(waits, o.no)
				delete(fails, o.no)
				limit = min(limit+1, MaxBatchConcurrency)
				if o.keyMax > 0 {
					limit = min(limit, o.keyMax)
				}
			case lineWait:
				now := time.Now()
				waits[o.no]++
				retries = append(retries, retryLine{o.no, now.Add(batchBackoff(waits[o.no]))})
				limit = min(limit, max(inflight, 1))
				pauseAfter(o, now)
			case lineFailed:
				now := time.Now()
				fails[o.no]++
				retries = append(retries, retryLine{o.no, now.Add(batchFailMin << (fails[o.no] - 1))})
				if pauseAfter(o, now) {
					limit = max(limit/2, 1)
				}
			case lineFull:
				abort()
				return store.ErrBatchStorageFull
			}
		}
	}
	return nil
}

// batchRecorder collects the response of a line. The gateway bounds what it
// writes (maxResponseBody).
type batchRecorder struct {
	header http.Header
	status int
	body   bytes.Buffer
	req    *request // set by handle
}

func (r *batchRecorder) Header() http.Header { return r.header }

func (r *batchRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
}

func (r *batchRecorder) Write(b []byte) (int, error) {
	r.WriteHeader(http.StatusOK)
	return r.body.Write(b)
}

// state classifies the answer. lineWait: the model is busy or its server is
// down, a rate limit was hit, the input could not be screened, or the gateway's
// own database failed. lineFailed: the model server took the line and broke on
// it. Anything else is final, an exhausted quota or budget included.
func (r *batchRecorder) state() lineState {
	code := r.errorCode()
	switch r.status {
	case 0, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout, 499:
		if code != codeModerationUnavailable {
			if r.status == http.StatusBadGateway && r.req != nil && !r.req.reached {
				return lineWait // nobody has seen the line yet
			}
			return lineFailed
		}
		if r.req != nil && r.req.served != nil { // the reply exists and is paid for: don't generate it again
			return lineDone
		}
		return lineWait
	case http.StatusTooManyRequests:
		if code != "insufficient_quota" && code != "budget_exceeded" {
			return lineWait
		}
	case http.StatusInternalServerError:
		if code == "internal" {
			return lineWait
		}
	}
	return lineDone
}

func (r *batchRecorder) errorCode() string {
	var e struct {
		Error struct {
			Code any `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(r.body.Bytes(), &e)
	code, _ := e.Error.Code.(string)
	return code
}

// runLine runs one line and saves its result. last marks the final attempt: a
// failure is then the line's result.
func (w *batchWorker) runLine(ctx context.Context, b *store.Batch, no int, last bool) lineOutcome {
	o := lineOutcome{no: no, state: lineWait, started: time.Now()}
	content, err := w.st.GetBatchLine(ctx, b.InputFileID, no)
	var k *store.APIKey
	if err == nil {
		k, err = w.st.GetKey(ctx, b.KeyID, store.PeriodAt(o.started))
	}
	keyGone := errors.Is(err, store.ErrNotFound) && content != nil
	if err != nil && !keyGone {
		if ctx.Err() != nil {
			o.state = lineAborted
		} else {
			o.reason = WaitRetry
			slog.Error("batch line", "err", err, "batch", b.ID, "line", no)
		}
		return o
	}
	in, err := parseBatchLine(content)
	rec := &batchRecorder{header: http.Header{}}
	timedOut := false
	switch {
	case err != nil: // validated before, so only a changed file gets here
		writeError(rec, false, http.StatusBadRequest, "invalid_request_error", "invalid_json", "request line is not valid JSON")
	case keyGone:
		writeError(rec, false, http.StatusUnauthorized, "invalid_request_error", "invalid_api_key", "the API key that created this batch was deleted")
	case w.soft.Err() != nil: // stopped while the line was loaded
		o.state = lineAborted
		return o
	default:
		o.keyMax = k.MaxConcurrency
		timedOut = w.g.serveBatchLine(ctx, rec, b, k, in.Body)
	}
	ok := rec.status/100 == 2
	if !ok && !timedOut {
		state := rec.state()
		// Not when the model's own provider wants money.
		if rec.status == http.StatusPaymentRequired && (rec.req == nil || rec.req.served == nil) && w.balanceHeld(b.ProjectID) {
			state = lineWait
		}
		if state != lineDone && ctx.Err() != nil {
			state = lineAborted
		}
		if state != lineDone && !(state == lineFailed && last) {
			o.state, o.reason = state, rec.waitReason(state)
			return o
		}
	}

	res := batchResult{CustomID: in.CustomID}
	if body := rec.body.Bytes(); !ok && timedOut {
		// Trying again would take as long again.
		res.Error = &batchResultError{Code: "request_timeout", Message: fmt.Sprintf("the model did not finish this request within %s", batchLineTime)}
	} else if json.Valid(body) {
		res.Response = &batchResponse{StatusCode: rec.status, RequestID: rec.header.Get("X-Request-Id"), Body: body}
	} else {
		ok = false
		res.Error = &batchResultError{Code: "upstream_error", Message: "the model server did not answer with JSON"}
	}
	line := store.BatchLine{No: no, Content: encodeBatchResult(res)}
	if rec.req != nil { // as metered for the log
		l := &rec.req.log
		line.PromptTokens, line.CompletionTokens, line.Cost = l.PromptTokens, l.CompletionTokens, l.Cost
	}
	err = w.save(b, ok, line)
	if errors.Is(err, store.ErrBatchStorageFull) {
		o.state = lineFull
		return o
	}
	if err != nil {
		slog.Error("batch result not saved, the line will run again", "err", err, "batch", b.ID, "line", no)
		return o
	}
	o.state = lineDone
	return o
}

// balanceHeld tells whether a refused prepaid project still has money: then
// requests in flight hold it, and what they don't use comes back. The API
// answers insufficient_balance either way.
func (w *batchWorker) balanceHeld(projectID string) bool {
	if !w.g.Prepaid() {
		return true // the limit ended meanwhile: try again
	}
	left, err := w.g.Wallet.Left(w.hard, projectID, time.Now())
	return err != nil || left > 0
}

// save writes a result, riding out a short database outage: the answer has
// been paid for. It also works while the worker is being stopped.
func (w *batchWorker) save(b *store.Batch, ok bool, line store.BatchLine) error {
	for attempt := 0; ; attempt++ {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(w.hard), 10*time.Second)
		err := w.st.SaveBatchResults(ctx, b, ok, []store.BatchLine{line}, maxBatchProjectBytes)
		cancel()
		if err == nil || attempt >= 30 || errors.Is(err, store.ErrBatchStorageFull) {
			return err
		}
		select {
		case <-w.hard.Done():
			return err
		case <-time.After(time.Second):
		}
	}
}

// serveBatchLine sends a line through the request pipeline as key k. The
// usage belongs to the batch's project even if the key has moved since. It
// reports whether the line was cut off at batchLineTime.
func (g *Gateway) serveBatchLine(parent context.Context, w *batchRecorder, b *store.Batch, k *store.APIKey, body []byte) (timedOut bool) {
	defer func() { // no net/http server here to contain a panic
		if p := recover(); p != nil {
			slog.Error("batch line panic", "panic", p, "batch", b.ID, "stack", string(debug.Stack()))
			w.status = 0
			w.body.Reset()
			writeError(w, false, http.StatusInternalServerError, "server_error", "batch_line_failed", "internal error")
		}
	}()
	ctx, cancel := context.WithTimeout(parent, batchLineTime)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, b.Endpoint, io.NopCloser(bytes.NewReader(body)))
	if err != nil {
		writeError(w, false, http.StatusInternalServerError, "server_error", "batch_line_failed", "internal error")
		return false
	}
	r.Header.Set("Content-Type", "application/json")
	r.RemoteAddr = b.ClientIP // of the caller who created the batch: IP allowlist and log
	k.ProjectID, k.Priority = b.ProjectID, priorityBatch
	ep := endpoints[slices.IndexFunc(endpoints, func(e endpoint) bool { return e.path == b.Endpoint })]
	g.handle(w, r, ep, k)
	return ctx.Err() != nil && parent.Err() == nil
}

// ---------- result lines ----------

type batchResult struct {
	ID       string            `json:"id"`
	CustomID string            `json:"custom_id"`
	Response *batchResponse    `json:"response"`
	Error    *batchResultError `json:"error"`
}

type batchResponse struct {
	StatusCode int             `json:"status_code"`
	RequestID  string          `json:"request_id"`
	Body       json.RawMessage `json:"body"`
}

type batchResultError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// encodeBatchResult renders one output line, line break included; a body
// spread over several lines is compacted to one.
func encodeBatchResult(r batchResult) []byte {
	r.ID = batchID("batch_req_")
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(r); err != nil { // the body was checked to be valid JSON
		slog.Error("encode batch result", "err", err)
	}
	return b.Bytes()
}
