// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// OpenAI Files and Batch API (purposes batch and batch_output only). Files
// and batches belong to the key's project: every key of that project sees
// them, other projects get 404. The lines run later, see batch_worker.go.

const (
	maxBatchFileBytes    = 200 << 20
	maxBatchFileLines    = 50_000
	maxBatchLineBytes    = 8 << 20
	maxBatchProjectBytes = 5 << 30 // inputs and results together
	maxActiveBatches     = 20      // per project
	maxBatchUploads      = 8       // at once, gateway-wide
	maxProjectUploads    = 2       // at once, per project

	batchWindow      = 24 * time.Hour
	batchFileTTL     = 30 * 24 * time.Hour
	batchMinTTL      = time.Hour
	batchUploadTime  = time.Hour
	batchConfigTTL   = 5 * time.Second
	batchPageBytes   = 4 << 20 // content held in memory per upload, download or scan
	batchUploadLines = 1000    // lines per insert
)

// BatchSettingKey is the settings row holding BatchConfig.
const BatchSettingKey = "batch"

const (
	DefaultBatchConcurrency = 8
	MaxBatchConcurrency     = 64
)

// BatchConfig is the admin's batch setting. The API is off until enabled.
type BatchConfig struct {
	Enabled bool `json:"enabled"`
	// WindowStart and WindowEnd ("HH:MM", gateway time zone) limit when lines
	// start, e.g. 22:00 to 08:00; both empty = always.
	WindowStart string `json:"window_start"`
	WindowEnd   string `json:"window_end"`
	// Concurrency is how many lines run at once across all batches.
	Concurrency int `json:"concurrency"`
}

var clockRE = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// ValidWindow reports whether the daily window is unset or two distinct times.
func (c BatchConfig) ValidWindow() bool {
	return c.WindowStart == "" && c.WindowEnd == "" ||
		clockRE.MatchString(c.WindowStart) && clockRE.MatchString(c.WindowEnd) && c.WindowStart != c.WindowEnd
}

// open reports whether lines may start at now.
func (c BatchConfig) open(now time.Time) bool {
	if !c.Enabled {
		return false
	}
	if c.WindowStart == "" {
		return true
	}
	clock := now.In(time.Local).Format("15:04")
	if c.WindowStart < c.WindowEnd {
		return clock >= c.WindowStart && clock < c.WindowEnd
	}
	return clock >= c.WindowStart || clock < c.WindowEnd // past midnight
}

// batchState is the batch part of the Gateway; its zero value is ready to use.
type batchState struct {
	mu       sync.Mutex
	config   BatchConfig
	loadedAt time.Time
	uploads  map[string]int // in progress, by project
	kick     chan struct{}
	http     *http.Client // for batch lines; nil = Gateway.HTTP
	live     batchLives   // what the worker knows about running batches (batch_progress.go)
}

// BatchConfig returns the current setting, at most batchConfigTTL old.
func (g *Gateway) BatchConfig(ctx context.Context) (BatchConfig, error) {
	if g.Catalog == nil || g.Catalog.store == nil { // unit tests without a database
		return BatchConfig{}, nil
	}
	b := &g.batch
	b.mu.Lock()
	cfg, fresh := b.config, time.Since(b.loadedAt) < batchConfigTTL
	b.mu.Unlock()
	if fresh {
		return cfg, nil
	}
	cfg = BatchConfig{Concurrency: DefaultBatchConcurrency}
	if err := g.Catalog.store.GetSetting(ctx, BatchSettingKey, &cfg); err != nil {
		return BatchConfig{}, err
	}
	b.mu.Lock()
	b.config, b.loadedAt = cfg, time.Now()
	b.mu.Unlock()
	return cfg, nil
}

// BatchesChanged makes the worker look at the batches and the setting now
// instead of at its next tick.
func (g *Gateway) BatchesChanged() {
	g.batch.mu.Lock()
	g.batch.loadedAt = time.Time{}
	g.batch.mu.Unlock()
	select {
	case g.batchKick() <- struct{}{}:
	default:
	}
}

func (g *Gateway) batchKick() chan struct{} {
	g.batch.mu.Lock()
	defer g.batch.mu.Unlock()
	if g.batch.kick == nil {
		g.batch.kick = make(chan struct{}, 1)
	}
	return g.batch.kick
}

func (g *Gateway) registerBatches(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/files", g.batchRoute(g.uploadFile))
	mux.HandleFunc("GET /v1/files", g.batchRoute(g.listFiles))
	mux.HandleFunc("GET /v1/files/{id}", g.batchRoute(g.getFile))
	mux.HandleFunc("DELETE /v1/files/{id}", g.batchRoute(g.deleteFile))
	mux.HandleFunc("GET /v1/files/{id}/content", g.batchRoute(g.fileContent))
	mux.HandleFunc("POST /v1/batches", g.batchRoute(g.createBatch))
	mux.HandleFunc("GET /v1/batches", g.batchRoute(g.listBatches))
	mux.HandleFunc("GET /v1/batches/{id}", g.batchRoute(g.getBatch))
	mux.HandleFunc("POST /v1/batches/{id}/cancel", g.batchRoute(g.cancelBatch))
}

// batchPathRE matches the paths above, for noRoute's 405.
var batchPathRE = regexp.MustCompile(`^/v1/(files(/[^/]+(/content)?)?|batches(/[^/]+(/cancel)?)?)$`)

// batchRoute authenticates a files/batches call. These calls are not
// inference: they are not metered, logged or counted against the key's
// limits, and an exhausted quota or budget must not keep a customer from
// downloading results already paid for. Both are enforced when lines run.
func (g *Gateway) batchRoute(h func(http.ResponseWriter, *http.Request, *store.APIKey)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := g.BatchConfig(r.Context())
		if err != nil {
			batchInternal(w, err)
			return
		}
		if !cfg.Enabled {
			batchError(w, http.StatusNotFound, "endpoint_not_found", "the Batch API is not enabled on this gateway")
			return
		}
		k := g.lookupKey(w, r, false)
		if k == nil {
			return
		}
		w.Header().Set("X-Request-Id", newRequestID())
		noQuota := *k
		noQuota.TokenQuota = 0
		if status, typ, code, msg := g.keyDenial(&noQuota, g.clientIP(r), time.Now()); status != 0 {
			writeError(w, false, status, typ, code, msg)
			return
		}
		h(w, r, k)
	}
}

func batchError(w http.ResponseWriter, status int, code, msg string) {
	writeError(w, false, status, "invalid_request_error", code, msg)
}

func batchInternal(w http.ResponseWriter, err error) {
	slog.Error("batch api", "err", err)
	writeError(w, false, http.StatusInternalServerError, "server_error", "internal", "internal error")
}

func batchJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func batchID(prefix string) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}

var batchIDRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}$`)

// cleanBatchID blanks ids that cannot exist (and that PostgreSQL may reject,
// such as one with a NUL byte), so they are simply not found.
func cleanBatchID(id string) string {
	if batchIDRE.MatchString(id) {
		return id
	}
	return ""
}

// ---------- files ----------

type fileObject struct {
	ID            string  `json:"id"`
	Object        string  `json:"object"`
	Bytes         int64   `json:"bytes"`
	CreatedAt     int64   `json:"created_at"`
	ExpiresAt     int64   `json:"expires_at"`
	Filename      string  `json:"filename"`
	Purpose       string  `json:"purpose"`
	Status        string  `json:"status"`
	StatusDetails *string `json:"status_details"`
}

func newFileObject(f *store.BatchFile) fileObject {
	return fileObject{ID: f.ID, Object: "file", Bytes: f.Bytes, CreatedAt: f.CreatedAt.Unix(), ExpiresAt: f.ExpiresAt.Unix(),
		Filename: f.Filename, Purpose: f.Purpose, Status: f.Status}
}

// uploadError is a rejected upload.
type uploadError struct {
	status    int
	code, msg string
	line      int // the line or row it is about, 0 = none
}

func (e *uploadError) Error() string { return e.code + ": " + e.msg }

const codeStorageFull = "file_storage_full"

var storageFullMessage = fmt.Sprintf("the project's batch files, results included, have reached %d GB; delete files that are no longer needed", maxBatchProjectBytes>>30)

var errFileTooLarge = &uploadError{status: http.StatusRequestEntityTooLarge, code: "file_too_large", msg: fmt.Sprintf("a file can be at most %d MB", maxBatchFileBytes>>20)}

func badUpload(code, msg string) error { return badUploadLine(code, 0, msg) }

func badUploadLine(code string, line int, msg string) error {
	return &uploadError{status: http.StatusBadRequest, code: code, msg: msg, line: line}
}

// uploadReadError classifies a failure to read the request body.
func uploadReadError(err error) error {
	var ue *uploadError
	if errors.As(err, &ue) { // from a file being converted (batch_convert.go)
		return ue
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return errFileTooLarge
	}
	return badUpload("invalid_multipart", "the upload was interrupted or is not valid multipart data")
}

// batchUploadIdle ends an upload that sends nothing for this long. A variable
// for tests.
var batchUploadIdle = 30 * time.Second

// uploadBody ends an upload that stalls or takes longer than batchUploadTime:
// it holds one of the few upload slots.
type uploadBody struct {
	io.ReadCloser
	rc  *http.ResponseController
	end time.Time
}

func (u *uploadBody) Read(p []byte) (int, error) {
	if d := time.Now().Add(batchUploadIdle); d.Before(u.end) {
		_ = u.rc.SetReadDeadline(d)
	} else {
		_ = u.rc.SetReadDeadline(u.end)
	}
	n, err := u.ReadCloser.Read(p)
	if err != nil {
		// Past the body net/http watches the connection for the client going
		// away; the idle limit must not end the request while it is stored.
		_ = u.rc.SetReadDeadline(u.end)
	}
	return n, err
}

// uploadFile serves POST /v1/files (multipart). The file goes to the database
// in small transactions as it arrives, so neither a large file nor a slow
// client holds much memory or a database connection.
func (g *Gateway) uploadFile(w http.ResponseWriter, r *http.Request, k *store.APIKey) {
	done, busy := g.uploadSlot(k.ProjectID)
	if busy != "" {
		w.Header().Set("Retry-After", "5")
		writeError(w, false, http.StatusTooManyRequests, "rate_limit_error", "rate_limit_concurrency", busy)
		return
	}
	defer done()
	LimitBatchUpload(w, r)
	mr, err := r.MultipartReader()
	if err != nil {
		batchError(w, http.StatusBadRequest, "invalid_multipart", "Content-Type must be multipart/form-data")
		return
	}
	f, err := g.receiveFile(r.Context(), mr, k)
	if err == nil {
		batchJSON(w, newFileObject(f))
		return
	}
	if f != nil {
		g.dropUpload(r.Context(), f.ID)
	}
	var ue *uploadError
	switch {
	case errors.As(err, &ue):
		batchError(w, ue.status, ue.code, ue.msg)
	case errors.Is(err, store.ErrBatchStorageFull):
		batchError(w, http.StatusRequestEntityTooLarge, codeStorageFull, storageFullMessage)
	default:
		batchInternal(w, err)
	}
}

// dropUpload deletes a file that did not become complete.
func (g *Gateway) dropUpload(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := g.Catalog.store.DropBatchFile(ctx, id); err != nil { // SweepBatches retries
		slog.Error("drop failed upload", "err", err, "file", id)
	}
}

// LimitBatchUpload bounds the size and the time of an upload's body.
func LimitBatchUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = &uploadBody{ReadCloser: r.Body, rc: http.NewResponseController(w), end: time.Now().Add(batchUploadTime)}
	r.Body = http.MaxBytesReader(w, r.Body, maxBatchFileBytes+1<<20) // room for the multipart framing
}

// uploadSlot takes one of the few upload slots; busy says why there is none.
func (g *Gateway) uploadSlot(projectID string) (done func(), busy string) {
	b := &g.batch
	b.mu.Lock()
	defer b.mu.Unlock()
	total := 0
	for _, n := range b.uploads {
		total += n
	}
	switch {
	case b.uploads[projectID] >= maxProjectUploads:
		busy = fmt.Sprintf("the project already has %d uploads in progress, retry later", maxProjectUploads)
	case total >= maxBatchUploads:
		busy = "too many uploads in progress, retry later"
	default:
		if b.uploads == nil {
			b.uploads = map[string]int{}
		}
		b.uploads[projectID]++
		return func() {
			b.mu.Lock()
			if b.uploads[projectID]--; b.uploads[projectID] <= 0 {
				delete(b.uploads, projectID)
			}
			b.mu.Unlock()
		}, ""
	}
	return nil, busy
}

// receiveFile stores the multipart upload. On error a non-nil file is a
// partial one the caller must drop.
func (g *Gateway) receiveFile(ctx context.Context, mr *multipart.Reader, k *store.APIKey) (*store.BatchFile, error) {
	fields := map[string]string{}
	var f *store.BatchFile
	for parts := 0; ; parts++ {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return f, uploadReadError(err)
		}
		if parts >= 20 {
			return f, badUpload("invalid_multipart", "too many form fields")
		}
		if part.FormName() != "file" {
			v, err := io.ReadAll(io.LimitReader(part, 1024))
			if err != nil {
				return f, uploadReadError(err)
			}
			fields[part.FormName()] = string(v)
			continue
		}
		if f != nil {
			return f, badUpload("invalid_multipart", "send one file per request")
		}
		if p, ok := fields["purpose"]; ok && p != "batch" { // don't read a large file for nothing
			break
		}
		name := part.FileName()
		if name == "" {
			name = "file"
		}
		now := time.Now()
		nf := &store.BatchFile{ID: batchID("file-"), ProjectID: k.ProjectID, KeyID: k.ID, Purpose: "batch", Filename: name,
			CreatedAt: now, ExpiresAt: now.Add(batchFileTTL)}
		if err := g.Catalog.store.CreateBatchFile(ctx, nf); err != nil {
			return nil, err
		}
		f = nf
		if err := g.storeLines(ctx, f, part); err != nil {
			return f, err
		}
	}
	if fields["purpose"] != "batch" {
		return f, badUpload("invalid_purpose", `purpose must be "batch"`)
	}
	if f == nil {
		return nil, badUpload("missing_file", "the file field is missing")
	}
	ttl := batchFileTTL
	if fields["expires_after[seconds]"] != "" || fields["expires_after[anchor]"] != "" {
		n, err := strconv.Atoi(fields["expires_after[seconds]"])
		if err != nil || !validTTL(fields["expires_after[anchor]"], n) {
			return f, badUpload("invalid_expires_after", ttlMessage("expires_after"))
		}
		ttl = time.Duration(n) * time.Second
	}
	done, err := g.Catalog.store.PublishBatchFile(ctx, f.ID, f.CreatedAt.Add(ttl))
	if err != nil {
		return f, err
	}
	return done, nil
}

func validTTL(anchor string, seconds int) bool {
	return anchor == "created_at" && seconds >= int(batchMinTTL.Seconds()) && seconds <= int(batchFileTTL.Seconds())
}

func ttlMessage(field string) string {
	return fmt.Sprintf(`%s needs anchor "created_at" and seconds between %d and %d`, field, int(batchMinTTL.Seconds()), int(batchFileTTL.Seconds()))
}

// storeLines splits the upload into lines. A line keeps its line break, and
// blank lines join the next line (at the end of the file, the last one), so
// every stored line holds one request and the file can still be downloaded
// byte for byte.
func (g *Gateway) storeLines(ctx context.Context, f *store.BatchFile, src io.Reader) error {
	rd := bufio.NewReaderSize(src, 64<<10)
	var lines []store.BatchLine // not stored yet
	var line []byte             // being read, with the blank lines before it
	var total int64
	no, count, size := 0, 0, 0
	flush := func() error {
		err := g.Catalog.store.AppendBatchLines(ctx, f, lines, maxBatchProjectBytes)
		lines, size = nil, 0
		return err
	}
	for eof := false; !eof; {
		chunk, err := rd.ReadSlice('\n')
		line = append(line, chunk...)
		if total += int64(len(chunk)); total > maxBatchFileBytes {
			return errFileTooLarge
		}
		if len(line) > maxBatchLineBytes {
			return badUploadLine("line_too_long", no+1, fmt.Sprintf("line %d is longer than %d MB", no+1, maxBatchLineBytes>>20))
		}
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF):
			eof = true
		case err != nil:
			return uploadReadError(err)
		}
		no++
		if len(bytes.TrimSpace(line)) == 0 {
			if eof && len(lines) > 0 {
				last := &lines[len(lines)-1]
				last.Content = append(last.Content, line...)
			}
			continue
		}
		if count++; count > maxBatchFileLines {
			return badUpload("too_many_lines", fmt.Sprintf("a file can have at most %d lines", maxBatchFileLines))
		}
		// Flushed before adding, so the last line is still at hand at the end.
		if len(lines) >= batchUploadLines || len(lines) > 0 && size+len(line) > batchPageBytes {
			if err := flush(); err != nil {
				return err
			}
		}
		lines = append(lines, store.BatchLine{No: no, Content: line})
		size += len(line)
		line = nil
	}
	if count == 0 {
		return badUpload("empty_file", "the file has no requests")
	}
	return flush()
}

// pageQuery reads the limit and after parameters.
func pageQuery(w http.ResponseWriter, r *http.Request, def, max int) (limit int, after string, ok bool) {
	limit = def
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > max {
			batchError(w, http.StatusBadRequest, "invalid_parameter", fmt.Sprintf("limit must be between 1 and %d", max))
			return 0, "", false
		}
		limit = n
	}
	return limit, r.URL.Query().Get("after"), true
}

type listObject[T any] struct {
	Object  string  `json:"object"`
	Data    []T     `json:"data"`
	FirstID *string `json:"first_id"`
	LastID  *string `json:"last_id"`
	HasMore bool    `json:"has_more"`
}

func newListObject[T any](data []T, more bool, id func(T) string) listObject[T] {
	l := listObject[T]{Object: "list", Data: data, HasMore: more}
	if len(data) > 0 {
		first, last := id(data[0]), id(data[len(data)-1])
		l.FirstID, l.LastID = &first, &last
	}
	return l
}

func (g *Gateway) listFiles(w http.ResponseWriter, r *http.Request, k *store.APIKey) {
	limit, after, ok := pageQuery(w, r, 10_000, 10_000)
	if !ok {
		return
	}
	order, purpose := r.URL.Query().Get("order"), r.URL.Query().Get("purpose")
	if order != "" && order != "asc" && order != "desc" {
		batchError(w, http.StatusBadRequest, "invalid_parameter", "order must be asc or desc")
		return
	}
	if purpose != "" && purpose != "batch" && purpose != "batch_output" { // no such files here
		batchJSON(w, newListObject([]fileObject{}, false, nil))
		return
	}
	if after != "" && g.projectFile(w, r, k, after) == nil {
		return
	}
	files, more, err := g.Catalog.store.ListBatchFiles(r.Context(), k.ProjectID, purpose, after, limit, order == "asc")
	if err != nil {
		batchInternal(w, err)
		return
	}
	data := make([]fileObject, len(files))
	for i, f := range files {
		data[i] = newFileObject(f)
	}
	batchJSON(w, newListObject(data, more, func(f fileObject) string { return f.ID }))
}

// projectFile loads a file of the key's project, or answers the request.
func (g *Gateway) projectFile(w http.ResponseWriter, r *http.Request, k *store.APIKey, id string) *store.BatchFile {
	f, err := g.Catalog.store.GetBatchFile(r.Context(), k.ProjectID, cleanBatchID(id))
	if err != nil {
		fileError(w, id, err)
		return nil
	}
	return f
}

func fileError(w http.ResponseWriter, id string, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		batchError(w, http.StatusNotFound, "file_not_found", fmt.Sprintf("no such file: %q", truncate(id, 100)))
	case errors.Is(err, store.ErrBatchFileInUse):
		batchError(w, http.StatusBadRequest, "file_in_use", "the file is the input of a batch that has not ended; cancel the batch first")
	default:
		batchInternal(w, err)
	}
}

func (g *Gateway) getFile(w http.ResponseWriter, r *http.Request, k *store.APIKey) {
	if f := g.projectFile(w, r, k, r.PathValue("id")); f != nil {
		batchJSON(w, newFileObject(f))
	}
}

func (g *Gateway) deleteFile(w http.ResponseWriter, r *http.Request, k *store.APIKey) {
	id := r.PathValue("id")
	if err := g.Catalog.store.DeleteBatchFile(r.Context(), k.ProjectID, cleanBatchID(id)); err != nil {
		fileError(w, id, err)
		return
	}
	batchJSON(w, map[string]any{"id": id, "object": "file", "deleted": true})
}

// fileContent streams a file page by page; no database connection is held
// while a slow client reads.
func (g *Gateway) fileContent(w http.ResponseWriter, r *http.Request, k *store.APIKey) {
	f := g.projectFile(w, r, k, r.PathValue("id"))
	if f == nil {
		return
	}
	w.Header().Set("Content-Disposition", "attachment")
	g.WriteBatchFile(w, r, f)
}

// WriteBatchFile sends the content of f.
func (g *Gateway) WriteBatchFile(w http.ResponseWriter, r *http.Request, f *store.BatchFile) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// A file deleted during the download ends short of this length, which the
	// client reports as an error instead of taking a partial file for complete.
	w.Header().Set("Content-Length", strconv.FormatInt(f.Bytes, 10))
	if r.Method == http.MethodHead {
		return
	}
	for after := 0; ; {
		page, err := g.Catalog.store.BatchFilePage(r.Context(), f.ID, after, batchPageBytes)
		if err != nil && r.Context().Err() == nil {
			slog.Error("batch file download", "err", err, "file", f.ID)
		}
		if err != nil || len(page) == 0 {
			return
		}
		for _, l := range page {
			if _, err := w.Write(l.Content); err != nil {
				return
			}
		}
		after = page[len(page)-1].No
	}
}

// ---------- batches ----------

// batchEndpoints are the endpoints a batch may call.
var batchEndpoints = []string{"/v1/chat/completions", "/v1/embeddings", "/v1/completions"}

type batchErrors struct {
	Object string             `json:"object"`
	Data   []store.BatchError `json:"data"`
}

type batchCounts struct {
	Total     int `json:"total"`
	Completed int `json:"completed"`
	Failed    int `json:"failed"`
}

type batchObject struct {
	ID               string            `json:"id"`
	Object           string            `json:"object"`
	Endpoint         string            `json:"endpoint"`
	Errors           *batchErrors      `json:"errors"`
	InputFileID      string            `json:"input_file_id"`
	CompletionWindow string            `json:"completion_window"`
	Status           string            `json:"status"`
	OutputFileID     *string           `json:"output_file_id"`
	ErrorFileID      *string           `json:"error_file_id"`
	CreatedAt        int64             `json:"created_at"`
	InProgressAt     *int64            `json:"in_progress_at"`
	ExpiresAt        int64             `json:"expires_at"`
	FinalizingAt     *int64            `json:"finalizing_at"`
	CompletedAt      *int64            `json:"completed_at"`
	FailedAt         *int64            `json:"failed_at"`
	ExpiredAt        *int64            `json:"expired_at"`
	CancellingAt     *int64            `json:"cancelling_at"`
	CancelledAt      *int64            `json:"cancelled_at"`
	RequestCounts    batchCounts       `json:"request_counts"`
	Metadata         map[string]string `json:"metadata"`
}

func newBatchObject(b *store.Batch) batchObject {
	unix := func(t *time.Time) *int64 {
		if t == nil {
			return nil
		}
		v := t.Unix()
		return &v
	}
	o := batchObject{ID: b.ID, Object: "batch", Endpoint: b.Endpoint, InputFileID: b.InputFileID, CompletionWindow: b.CompletionWindow,
		Status: b.Status, CreatedAt: b.CreatedAt.Unix(), InProgressAt: unix(b.InProgressAt), ExpiresAt: b.ExpiresAt.Unix(),
		FinalizingAt: unix(b.FinalizingAt), CompletedAt: unix(b.CompletedAt), FailedAt: unix(b.FailedAt), ExpiredAt: unix(b.ExpiredAt),
		CancellingAt: unix(b.CancellingAt), CancelledAt: unix(b.CancelledAt), Metadata: b.Metadata,
		RequestCounts: batchCounts{Total: b.Total, Completed: b.Completed, Failed: b.Failed}}
	if b.Ended() { // until then the files are still being written
		o.OutputFileID, o.ErrorFileID = b.OutputFileID, b.ErrorFileID
	}
	if len(b.Errors) > 0 {
		o.Errors = &batchErrors{Object: "list", Data: b.Errors}
	}
	return o
}

func validMetadata(m map[string]string) bool {
	for k, v := range m {
		if utf8.RuneCountInString(k) > 64 || utf8.RuneCountInString(v) > 512 || strings.Contains(k+v, "\x00") {
			return false
		}
	}
	return len(m) <= 16
}

func (g *Gateway) createBatch(w http.ResponseWriter, r *http.Request, k *store.APIKey) {
	var in struct {
		InputFileID        string            `json:"input_file_id"`
		Endpoint           string            `json:"endpoint"`
		CompletionWindow   string            `json:"completion_window"`
		Metadata           map[string]string `json:"metadata"`
		OutputExpiresAfter *struct {
			Anchor  string `json:"anchor"`
			Seconds int    `json:"seconds"`
		} `json:"output_expires_after"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&in); err != nil {
		batchError(w, http.StatusBadRequest, "invalid_json", "request body must be a JSON object with input_file_id, endpoint, completion_window and optional metadata (strings only)")
		return
	}
	switch {
	case !slices.Contains(batchEndpoints, in.Endpoint):
		batchError(w, http.StatusBadRequest, "invalid_endpoint", "endpoint must be one of "+strings.Join(batchEndpoints, ", "))
		return
	case in.CompletionWindow != "24h":
		batchError(w, http.StatusBadRequest, "invalid_completion_window", `completion_window must be "24h"`)
		return
	case !validMetadata(in.Metadata):
		batchError(w, http.StatusBadRequest, "invalid_metadata", "metadata can have at most 16 pairs, with keys of up to 64 and values of up to 512 characters")
		return
	case in.OutputExpiresAfter != nil && !validTTL(in.OutputExpiresAfter.Anchor, in.OutputExpiresAfter.Seconds):
		batchError(w, http.StatusBadRequest, "invalid_expires_after", ttlMessage("output_expires_after"))
		return
	}
	f := g.projectFile(w, r, k, in.InputFileID)
	if f == nil {
		return
	}
	if f.Purpose != "batch" {
		batchError(w, http.StatusBadRequest, "invalid_purpose", `the input file must have purpose "batch"`)
		return
	}
	now := time.Now()
	b := &store.Batch{ID: batchID("batch_"), ProjectID: k.ProjectID, KeyID: k.ID, ClientIP: g.clientIP(r), Endpoint: in.Endpoint,
		CompletionWindow: in.CompletionWindow, Status: "validating", InputFileID: f.ID, OutputTTL: int(batchFileTTL.Seconds()),
		Metadata: in.Metadata, CreatedAt: now, ExpiresAt: now.Add(batchWindow)}
	if in.OutputExpiresAfter != nil {
		b.OutputTTL = in.OutputExpiresAfter.Seconds
	}
	switch err := g.Catalog.store.CreateBatch(r.Context(), b, maxActiveBatches, maxBatchProjectBytes); {
	case errors.Is(err, store.ErrBatchStorageFull):
		batchError(w, http.StatusRequestEntityTooLarge, codeStorageFull, storageFullMessage)
		return
	case errors.Is(err, store.ErrTooManyBatches):
		writeError(w, false, http.StatusTooManyRequests, "rate_limit_error", "batch_limit_exceeded",
			fmt.Sprintf("the project already has %d batches that have not ended", maxActiveBatches))
		return
	case err != nil:
		fileError(w, f.ID, err)
		return
	}
	g.BatchesChanged()
	batchJSON(w, newBatchObject(b))
}

// projectBatch loads a batch of the key's project, or answers the request.
func (g *Gateway) projectBatch(w http.ResponseWriter, r *http.Request, k *store.APIKey, id string) *store.Batch {
	b, err := g.Catalog.store.GetBatch(r.Context(), cleanBatchID(id))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		batchInternal(w, err)
		return nil
	}
	if err != nil || b.ProjectID != k.ProjectID {
		batchError(w, http.StatusNotFound, "batch_not_found", fmt.Sprintf("no such batch: %q", truncate(id, 100)))
		return nil
	}
	return b
}

func (g *Gateway) listBatches(w http.ResponseWriter, r *http.Request, k *store.APIKey) {
	limit, after, ok := pageQuery(w, r, 20, 100)
	if !ok || after != "" && g.projectBatch(w, r, k, after) == nil {
		return
	}
	list, more, err := g.Catalog.store.ListBatches(r.Context(), k.ProjectID, after, limit)
	if err != nil {
		batchInternal(w, err)
		return
	}
	data := make([]batchObject, len(list))
	for i, b := range list {
		data[i] = newBatchObject(b)
	}
	batchJSON(w, newListObject(data, more, func(b batchObject) string { return b.ID }))
}

func (g *Gateway) getBatch(w http.ResponseWriter, r *http.Request, k *store.APIKey) {
	if b := g.projectBatch(w, r, k, r.PathValue("id")); b != nil {
		batchJSON(w, newBatchObject(b))
	}
}

func (g *Gateway) cancelBatch(w http.ResponseWriter, r *http.Request, k *store.APIKey) {
	b := g.projectBatch(w, r, k, r.PathValue("id"))
	if b == nil {
		return
	}
	b, err := g.CancelBatch(r.Context(), b.ID)
	switch {
	case errors.Is(err, ErrBatchEnded):
		batchError(w, http.StatusBadRequest, "batch_not_cancellable", fmt.Sprintf("a batch with status %q cannot be cancelled", b.Status))
	case err != nil:
		batchInternal(w, err)
	default:
		batchJSON(w, newBatchObject(b))
	}
}

// ErrBatchEnded means a batch can no longer be cancelled.
var ErrBatchEnded = errors.New("batch has ended")

// CancelBatch stops a batch; cancelling it again is not an error.
func (g *Gateway) CancelBatch(ctx context.Context, id string) (*store.Batch, error) {
	b, err := g.Catalog.store.CancelBatch(ctx, id, time.Now())
	if err != nil {
		return nil, err
	}
	if b.Status != "cancelling" && b.Status != "cancelled" {
		return b, ErrBatchEnded
	}
	g.BatchesChanged()
	return b, nil
}
