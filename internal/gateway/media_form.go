// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
)

const (
	// maxUpload bounds one multipart request, files included.
	maxUpload = 64 << 20
	// maxUploadsHeld bounds the uploads held in memory gateway-wide. They are
	// kept until the request ends, so a retry can send the whole body again.
	maxUploadsHeld = 512 << 20
	// maxProjectHeld is how much of that one project may hold, finished or
	// still arriving, so that it cannot lock the others out.
	maxProjectHeld = maxUploadsHeld / 2
	// uploadTimeout bounds receiving one upload: a stalled client must not
	// hold its share of the pool for long.
	uploadTimeout = 5 * time.Minute

	maxFormText  = 1 << 20 // all text fields, file names and types of a form together
	maxFormParts = 256
	formPartCost = 256 // bookkeeping counted for each part, even an empty one
	minFormChunk = 4 << 10
	maxFormChunk = 1 << 20
)

// uploadPool counts the memory held by uploads, in total and by project. It
// grows with the bytes received, not with the announced length.
type uploadPool struct {
	mu        sync.Mutex
	total     int64
	byProject map[string]int64

	perProject, max int64 // limits
}

var uploads = uploadPool{byProject: map[string]int64{}, perProject: maxProjectHeld, max: maxUploadsHeld}

func (p *uploadPool) reserve(project string, n int64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case p.byProject[project]+n > p.perProject:
		return errProjectUploads
	case p.total+n > p.max:
		return errUploadsFull
	}
	p.total += n
	p.byProject[project] += n
	return nil
}

func (p *uploadPool) release(project string, n int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.total -= n
	if p.byProject[project] -= n; p.byProject[project] <= 0 {
		delete(p.byProject, project)
	}
}

var (
	errUploadsFull    = errors.New("too many uploads in progress")
	errProjectUploads = errors.New("this project has too many uploads in progress")
	errFormText       = errors.New("form text too large")
)

// mediaForm is a parsed multipart request.
type mediaForm struct {
	order []string // text field names; their values are in request.body
	files []*formFile

	project string
	held    int64 // bytes reserved in uploads
}

type formFile struct {
	name, filename, contentType string
	chunks                      [][]byte
	size                        int64
}

// readForm parses a multipart body. The files go to req.form and r.Body is
// replaced by the text fields as a JSON object, so the rest of the pipeline
// handles the request like any other. A non-zero status rejects the request.
func (g *Gateway) readForm(w http.ResponseWriter, r *http.Request, req *request) (status int, code, msg string) {
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mt != "multipart/form-data" && req.ep.media != mediaAudio {
		return 0, "", "" // images and videos can also be asked for with a JSON body that references pictures by URL
	}
	if err != nil || mt != "multipart/form-data" || params["boundary"] == "" {
		return http.StatusBadRequest, "invalid_form", "request body must be multipart/form-data"
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(uploadTimeout))
	body := http.MaxBytesReader(w, r.Body, maxUpload)
	f := &mediaForm{project: req.key.ProjectID}
	fields, err := f.parse(multipart.NewReader(body, params["boundary"]))
	if err == nil {
		// Read past the closing boundary: the server only notices a client
		// going away once the body has been consumed.
		_, err = io.Copy(io.Discard, body)
	}
	if err != nil {
		f.free()
		var tooBig *http.MaxBytesError
		switch {
		case errors.As(err, &tooBig), errors.Is(err, errFormText):
			return http.StatusRequestEntityTooLarge, "body_too_large", "upload too large (at most 64 MiB, text fields 1 MiB)"
		case errors.Is(err, errUploadsFull), errors.Is(err, errProjectUploads):
			return http.StatusTooManyRequests, "uploads_busy", err.Error() + ", retry later"
		}
		return http.StatusBadRequest, "invalid_form", "malformed or incomplete multipart/form-data body"
	}
	_ = rc.SetReadDeadline(time.Time{})
	text, err := json.Marshal(fields)
	if err != nil {
		f.free()
		return http.StatusBadRequest, "invalid_form", "malformed multipart/form-data body"
	}
	req.form = f
	r.Body = io.NopCloser(bytes.NewReader(text))
	return 0, "", ""
}

func (f *mediaForm) parse(mr *multipart.Reader) (map[string]any, error) {
	fields := map[string]any{}
	var text int64
	for parts := 0; ; parts++ {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		name := p.FormName()
		if name == "" || parts >= maxFormParts {
			return nil, errors.New("unnamed or too many form parts")
		}
		filename, contentType := p.FileName(), p.Header.Get("Content-Type")
		labels := int64(len(name) + len(filename) + len(contentType))
		if text += labels; text > maxFormText {
			return nil, errFormText
		}
		if err := f.reserve(labels + formPartCost); err != nil {
			return nil, err
		}
		if isFilePart(name, filename) {
			chunks, size, err := f.readPart(p, maxUpload)
			if err != nil {
				return nil, err
			}
			if size == 0 && filename == "" {
				continue // an empty optional field, e.g. mask=
			}
			f.files = append(f.files, &formFile{name: name, filename: cmp.Or(filename, "file"),
				contentType: cmp.Or(contentType, "application/octet-stream"), chunks: chunks, size: size})
			continue
		}
		chunks, size, err := f.readPart(p, maxFormText-text)
		if err != nil {
			return nil, err
		}
		text += size
		b := bytes.Join(chunks, nil)
		switch old := fields[name].(type) {
		case nil:
			f.order = append(f.order, name)
			fields[name] = string(b)
		case []any:
			fields[name] = append(old, string(b))
		default: // a repeated field is a list, e.g. timestamp_granularities[]
			fields[name] = []any{old, string(b)}
		}
	}
	// Form values are strings; the pipeline reads these two as JSON types.
	if s, ok := fields["stream"].(string); ok {
		fields["stream"] = !falseForm[strings.ToLower(strings.TrimSpace(s))]
	}
	if s, ok := fields["n"].(string); ok {
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			fields["n"] = n
		}
	}
	return fields, nil
}

// falseForm are the spellings of false that FastAPI servers (vLLM) accept.
var falseForm = map[string]bool{"": true, "false": true, "0": true, "no": true, "off": true, "f": true, "n": true}

// isFilePart tells files from text fields. Fields the gateway reads or screens
// are text whatever the client calls them, so a prompt cannot be slipped past
// content safety as a file.
func isFilePart(name, filename string) bool {
	if mediaText[name] || name == "model" || name == "stream" || name == "n" {
		return false
	}
	switch name {
	case "file", "image", "image[]", "mask":
		return true
	}
	return filename != ""
}

// readPart reads one part into memory. Its buffers are reserved before they
// are allocated and grow with the data, so a stalled part holds little more
// than it has sent; the last one is cut to its real size.
func (f *mediaForm) readPart(p io.Reader, limit int64) (chunks [][]byte, size int64, err error) {
	for n := minFormChunk; ; n = min(n*2, maxFormChunk) {
		if err := f.reserve(int64(n)); err != nil {
			return nil, 0, err
		}
		chunk := make([]byte, n)
		got, err := io.ReadFull(p, chunk)
		if got < n {
			chunk = bytes.Clone(chunk[:got])
			f.release(int64(n - got))
		}
		if got > 0 {
			chunks = append(chunks, chunk)
		}
		if size += int64(got); size > limit {
			return nil, 0, errFormText
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			// The end of the part, or an upload cut off: NextPart fails on the latter.
			return chunks, size, nil
		}
		if err != nil {
			return nil, 0, err
		}
	}
}

func (f *mediaForm) reserve(n int64) error {
	err := uploads.reserve(f.project, n)
	if err == nil {
		f.held += n
	}
	return err
}

func (f *mediaForm) release(n int64) {
	uploads.release(f.project, n)
	f.held -= n
}

// free returns the form's memory to the pool. It is safe on a nil form.
func (f *mediaForm) free() {
	if f == nil {
		return
	}
	f.release(f.held)
	f.files = nil
}

// encode renders the form for one upstream: text fields from body (after
// screening), the upstream's model name, then the files. The result refers to
// the stored chunks, so attempts do not copy the upload.
func (f *mediaForm) encode(body map[string]any, model string) (segments [][]byte, size int64, contentType string) {
	var buf bytes.Buffer // writes to it cannot fail
	mw := multipart.NewWriter(&buf)
	field := func(name string, v any) {
		switch t := v.(type) {
		case string:
			_ = mw.WriteField(name, t)
		case bool:
			_ = mw.WriteField(name, strconv.FormatBool(t))
		case json.Number:
			_ = mw.WriteField(name, t.String())
		}
	}
	for _, name := range f.order {
		v := body[name]
		if name == "model" {
			v = model
		}
		if list, ok := v.([]any); ok {
			for _, e := range list {
				field(name, e)
			}
			continue
		}
		field(name, v)
	}
	add := func(b []byte) {
		segments = append(segments, b)
		size += int64(len(b))
	}
	flush := func() {
		add(bytes.Clone(buf.Bytes()))
		buf.Reset()
	}
	for _, ff := range f.files {
		_, _ = mw.CreatePart(textproto.MIMEHeader{
			"Content-Disposition": {multipart.FileContentDisposition(ff.name, ff.filename)},
			"Content-Type":        {ff.contentType},
		})
		flush()
		for _, c := range ff.chunks {
			add(c)
		}
	}
	_ = mw.Close()
	flush()
	return segments, size, mw.FormDataContentType()
}

// upstreamRequest builds the HTTP request of one attempt. Every attempt gets a
// body of its own, so a retry sends all of it.
func (req *request) upstreamRequest(ctx context.Context, call *adapter.Call) (*http.Request, error) {
	if req.form == nil {
		return http.NewRequestWithContext(ctx, http.MethodPost, call.URL, bytes.NewReader(call.Body))
	}
	segments, size, contentType := req.form.encode(req.body, req.upModel)
	open := func() (io.ReadCloser, error) {
		rs := make([]io.Reader, len(segments))
		for i, s := range segments {
			rs[i] = bytes.NewReader(s)
		}
		return io.NopCloser(io.MultiReader(rs...)), nil
	}
	body, _ := open()
	up, err := http.NewRequestWithContext(ctx, http.MethodPost, call.URL, body)
	if err != nil {
		return nil, err
	}
	up.ContentLength, up.GetBody = size, open
	call.Header.Set("Content-Type", contentType)
	return up, nil
}
