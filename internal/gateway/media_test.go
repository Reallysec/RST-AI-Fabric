// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// mediaServer serves g's media endpoints over real HTTP, so streaming,
// disconnects and cut connections behave as in production.
func mediaServer(t *testing.T, g *Gateway) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	k := &store.APIKey{ID: "key", ProjectID: "p", Status: "active", Priority: "high"}
	for _, ep := range endpoints {
		if ep.media != "" {
			mux.HandleFunc("POST "+ep.path, func(w http.ResponseWriter, r *http.Request) { g.handle(w, r, ep, k) })
		}
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		noUploadsHeld(t)
	})
	return srv
}

func noUploadsHeld(t *testing.T) {
	t.Helper()
	uploads.mu.Lock()
	defer uploads.mu.Unlock()
	if uploads.total != 0 || len(uploads.byProject) != 0 {
		t.Errorf("uploads still held: %d %v", uploads.total, uploads.byProject)
	}
}

func mediaLog(t *testing.T, g *Gateway) store.RequestLog {
	t.Helper()
	select {
	case l := <-g.Recorder.ch:
		return l
	case <-time.After(5 * time.Second):
		t.Fatal("no request log recorded")
	}
	return store.RequestLog{}
}

func wantCost(t *testing.T, l store.RequestLog, want float64) {
	t.Helper()
	if math.Abs(l.Cost-want) > 1e-9 {
		t.Errorf("cost %v, want %v (error %v)", l.Cost, want, l.Error)
	}
}

type formPart struct{ name, filename, value string }

func form(t *testing.T, parts ...formPart) (io.Reader, string) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for _, p := range parts {
		var w io.Writer
		var err error
		if p.filename != "" {
			w, err = mw.CreateFormFile(p.name, p.filename)
		} else {
			w, err = mw.CreateFormField(p.name)
		}
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, p.value)
	}
	_ = mw.Close()
	return &b, mw.FormDataContentType()
}

func send(t *testing.T, url, contentType string, body io.Reader) (int, string) {
	t.Helper()
	resp, err := http.Post(url, contentType, body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// formUpstream records every form it receives and answers with reply.
type formUpstream struct {
	*httptest.Server
	mu    sync.Mutex
	forms []*multipart.Form
	files []string
}

func newFormUpstream(t *testing.T, reply http.HandlerFunc) *formUpstream {
	u := &formUpstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(64 << 20); err != nil {
			t.Errorf("upstream got an unreadable form: %v", err)
			return
		}
		var file []byte
		if fh := r.MultipartForm.File["file"]; len(fh) > 0 {
			f, _ := fh[0].Open()
			file, _ = io.ReadAll(f)
			_ = f.Close()
		}
		u.mu.Lock()
		u.forms = append(u.forms, r.MultipartForm)
		u.files = append(u.files, string(file))
		u.mu.Unlock()
		reply(w, r)
	}))
	t.Cleanup(u.Close)
	return u
}

func mediaReply(code int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}
}

func TestMediaMultipartRetrySendsWholeBody(t *testing.T) {
	busy := newFormUpstream(t, mediaReply(503, `{"error":"busy"}`))
	ok := newFormUpstream(t, mediaReply(200, `{"text":"hello","usage":{"type":"duration","seconds":3}}`))
	m := testModel("whisper", busy.URL)
	m.RequestPrice, m.PriorityScheduling = 0.5, true
	m.Upstreams = []store.Upstream{
		{ID: "u1", URL: busy.URL + "/v1", UpstreamModel: "up-one", Weight: 100, Enabled: true},
		{ID: "u2", URL: ok.URL + "/v1", UpstreamModel: "up-two", Weight: 1, Enabled: true},
	}
	g := newRoutingGateway(m)
	srv := mediaServer(t, g)

	audio := strings.Repeat("\x00\r\n--audio\xff", 300_000) // 3.3 MB, several chunks
	body, ct := form(t, formPart{"file", "会议.wav", audio}, formPart{"model", "", "whisper"}, formPart{"language", "", "zh"},
		formPart{"stream", "", "False"}, formPart{"priority", "", "-9"},
		formPart{"timestamp_granularities[]", "", "word"}, formPart{"timestamp_granularities[]", "", "segment"})
	code, out := send(t, srv.URL+"/v1/audio/transcriptions", ct, body)
	if code != 200 || !strings.Contains(out, `"hello"`) {
		t.Fatalf("got %d %s", code, out)
	}
	for name, u := range map[string]*formUpstream{"up-one": busy, "up-two": ok} {
		if len(u.forms) != 1 || u.files[0] != audio {
			t.Fatalf("%s: %d requests, file intact: %v", name, len(u.forms), len(u.files) > 0 && u.files[0] == audio)
		}
		f := u.forms[0]
		if got := f.Value["model"]; len(got) != 1 || got[0] != name {
			t.Errorf("%s: model %v", name, got)
		}
		if f.Value["language"][0] != "zh" || f.Value["stream"][0] != "false" || f.Value["priority"] != nil ||
			strings.Join(f.Value["timestamp_granularities[]"], ",") != "word,segment" || f.File["file"][0].Filename != "会议.wav" {
			t.Errorf("%s: fields %v", name, f.Value)
		}
	}
	l := mediaLog(t, g)
	wantCost(t, l, 0.5)
	if l.PromptTokens != 0 || l.CompletionTokens != 0 || l.Stream || l.Error != nil {
		t.Errorf("log %+v", l)
	}
}

func TestMediaFallbackChargesServingModel(t *testing.T) {
	bad := newFormUpstream(t, mediaReply(500, `{"error":{"message":"boom"}}`))
	ok := newFormUpstream(t, mediaReply(200, `{"text":"hi","usage":{"type":"tokens","input_tokens":1000,"output_tokens":100}}`))
	a, b := testModel("a", bad.URL), testModel("b", ok.URL)
	a.RequestPrice, b.RequestPrice, b.InputPrice, b.OutputPrice = 9, 0.2, 10, 100
	a.FallbackModels = []string{"b"}
	g := newRoutingGateway(a, b)
	srv := mediaServer(t, g)

	body, ct := form(t, formPart{"model", "", "a"}, formPart{"file", "a.mp3", "xyz"})
	if code, out := send(t, srv.URL+"/v1/audio/translations", ct, body); code != 200 {
		t.Fatalf("got %d %s", code, out)
	}
	if ok.forms[0].Value["model"][0] != "b" || ok.files[0] != "xyz" {
		t.Errorf("fallback received %v %q", ok.forms[0].Value, ok.files[0])
	}
	l := mediaLog(t, g)
	wantCost(t, l, 0.2+(1000*10+100*100)/1e6)
	if l.Model != "b" || note(l) == "" {
		t.Errorf("log %+v", l)
	}
}

func TestMediaFailedCallsAreFree(t *testing.T) {
	for name, reply := range map[string]http.HandlerFunc{
		"400":   mediaReply(400, `{"error":{"message":"bad voice"}}`),
		"500":   mediaReply(500, `{"error":{"message":"boom"}}`),
		"503":   mediaReply(503, `{"error":{"message":"busy"}}`),
		"empty": func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Content-Type", "audio/mpeg") },
		"error event": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"error\":{\"message\":\"oom\"}}\n\n")
		},
	} {
		up := httptest.NewServer(reply)
		m := testModel("tts", up.URL)
		m.RequestPrice = 1
		g := newRoutingGateway(m)
		srv := mediaServer(t, g)
		send(t, srv.URL+"/v1/audio/speech", "application/json", strings.NewReader(`{"model":"tts","input":"hi","voice":"v"}`))
		l := mediaLog(t, g)
		if l.Cost != 0 || name != "empty" && l.Error == nil {
			t.Errorf("%s: cost %v error %v", name, l.Cost, l.Error)
		}
		up.Close()
	}
}

func TestMediaSpeechStreams(t *testing.T) {
	proceed := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("first\x00"))
		w.(http.Flusher).Flush()
		<-proceed
		_, _ = w.Write([]byte("last\xff"))
	}))
	defer up.Close()
	m := testModel("tts", up.URL)
	m.RequestPrice = 0.3
	g := newRoutingGateway(m)
	g.Catalog.budgets["p"] = store.ProjectBudget{RecordContent: true}
	srv := mediaServer(t, g)

	resp, err := http.Post(srv.URL+"/v1/audio/speech", "application/json", strings.NewReader(`{"model":"tts","input":"你好","voice":"v"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	first := make([]byte, 6)
	if _, err := io.ReadFull(resp.Body, first); err != nil || string(first) != "first\x00" {
		t.Fatalf("first chunk %q %v", first, err)
	}
	close(proceed) // reached only because the first chunk was not buffered
	rest, err := io.ReadAll(resp.Body)
	if err != nil || string(rest) != "last\xff" || resp.Header.Get("Content-Type") != "audio/mpeg" {
		t.Fatalf("rest %q %v %s", rest, err, resp.Header.Get("Content-Type"))
	}
	l := mediaLog(t, g)
	wantCost(t, l, 0.3)
	if l.TTFTMS == nil || l.Content.Response != "[audio/mpeg, 11 bytes]" || !strings.Contains(l.Content.Request, "你好") {
		t.Errorf("log %+v content %+v", l, l.Content)
	}
}

// An upstream that dies mid-file must not look like a complete, shorter file.
func TestMediaUpstreamBreaksOff(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("half"))
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	defer up.Close()
	m := testModel("tts", up.URL)
	m.RequestPrice = 0.3
	g := newRoutingGateway(m)
	srv := mediaServer(t, g)
	resp, err := http.Post(srv.URL+"/v1/audio/speech", "application/json", strings.NewReader(`{"model":"tts","input":"hi"}`))
	if err == nil {
		defer resp.Body.Close()
		if _, err = io.ReadAll(resp.Body); err == nil {
			t.Error("the client saw a complete response")
		}
	}
	l := mediaLog(t, g)
	wantCost(t, l, 0)
	if errorCode(&l) != "stream_interrupted" {
		t.Errorf("error %v", l.Error)
	}
	if _, inflight := g.Balancer.Status(m.Upstreams[0].ID, time.Now()); inflight != 0 {
		t.Errorf("%d requests still in flight", inflight)
	}
}

func TestMediaClientDisconnect(t *testing.T) {
	cancelled := make(chan struct{})
	up := newFormUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"transcript.text.delta\",\"delta\":\"he\"}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(cancelled)
	})
	m := testModel("whisper", up.URL)
	m.RequestPrice = 0.5
	g := newRoutingGateway(m)
	srv := mediaServer(t, g)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	body, ct := form(t, formPart{"model", "", "whisper"}, formPart{"stream", "", "true"}, formPart{"file", "a.wav", strings.Repeat("a", 2<<20)})
	r, _ := http.NewRequestWithContext(ctx, "POST", srv.URL+"/v1/audio/transcriptions", body)
	r.Header.Set("Content-Type", ct)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = resp.Body.Read(make([]byte, 10))
	cancel()
	resp.Body.Close()
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("the upstream request was not cancelled")
	}
	l := mediaLog(t, g)
	wantCost(t, l, 0.5) // the upstream did the work; tokens are not guessed from the upload size
	if errorCode(&l) != "client_disconnected" || l.PromptTokens != 0 || l.CompletionTokens != 0 || !l.Stream {
		t.Errorf("log %+v", l)
	}
}

func TestMediaUploadLimits(t *testing.T) {
	up := newFormUpstream(t, mediaReply(200, `{"text":""}`))
	m := testModel("whisper", up.URL)
	m.RequestPrice = 1
	g := newRoutingGateway(m)
	k := &store.APIKey{ID: "key", ProjectID: "p", Status: "active"}
	try := func(body io.Reader, ct string) (*httptest.ResponseRecorder, store.RequestLog) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/v1/audio/transcriptions", body)
		r.Header.Set("Content-Type", ct)
		g.handle(w, r, endpointFor("/v1/audio/transcriptions"), k)
		return w, mediaLog(t, g)
	}

	const boundary = "xx"
	head := "--xx\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a\"\r\n\r\n"
	huge := io.MultiReader(strings.NewReader(head), io.LimitReader(zeros{}, maxUpload), strings.NewReader("\r\n--xx--\r\n"))
	w, l := try(huge, "multipart/form-data; boundary="+boundary)
	if w.Code != 413 || !strings.Contains(w.Body.String(), "body_too_large") || l.Cost != 0 {
		t.Errorf("oversize: %d %s", w.Code, w.Body)
	}

	text, ct := form(t, formPart{"model", "", "whisper"}, formPart{"prompt", "", strings.Repeat("a", maxFormText+1)})
	if w, _ = try(text, ct); w.Code != 413 {
		t.Errorf("oversize text: %d %s", w.Code, w.Body)
	}

	for name, holders := range map[string][]string{"pool full": {"p1", "p2"}, "project share used up": {"p"}} {
		for _, p := range holders {
			if err := uploads.reserve(p, maxProjectHeld); err != nil {
				t.Fatal(err)
			}
		}
		body, ct := form(t, formPart{"model", "", "whisper"}, formPart{"file", "a", "x"})
		w, _ = try(body, ct)
		for _, p := range holders {
			uploads.release(p, maxProjectHeld)
		}
		if w.Code != 429 || !strings.Contains(w.Body.String(), "uploads_busy") || w.Header().Get("Retry-After") == "" {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}

	for name, b := range map[string]string{"cut off": head + "abc", "not a form": `{"model":"whisper"}`} {
		ct := "multipart/form-data; boundary=" + boundary
		if name == "not a form" {
			ct = "application/json"
		}
		if w, _ = try(strings.NewReader(b), ct); w.Code != 400 || !strings.Contains(w.Body.String(), "invalid_form") {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if len(up.forms) != 0 {
		t.Error("a rejected upload reached the upstream")
	}
	noUploadsHeld(t)
}

// Many tiny parts on stalled connections hold about what they sent, and
// however much one project holds, another can still upload.
func TestMediaStalledUploadsStaySmall(t *testing.T) {
	up := newFormUpstream(t, mediaReply(200, `{"text":""}`))
	g := newRoutingGateway(testModel("whisper", up.URL))
	upload := func(project string, body io.Reader, ct string) int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/v1/audio/transcriptions", body)
		r.Header.Set("Content-Type", ct)
		g.handle(w, r, endpointFor("/v1/audio/transcriptions"), &store.APIKey{ID: "key-" + project, ProjectID: project, Status: "active"})
		return w.Code
	}

	var parts strings.Builder
	for range 200 {
		parts.WriteString("--xx\r\nContent-Disposition: form-data; name=\"f\"; filename=\"a\"\r\n\r\nx\r\n")
	}
	parts.WriteString("--xx\r\nContent-Disposition: form-data; name=\"f\"; filename=\"a\"\r\n\r\nstalled here")
	const conns = 10
	var wg sync.WaitGroup
	var stalled []*io.PipeWriter
	for range conns {
		pr, pw := io.Pipe()
		stalled = append(stalled, pw)
		wg.Go(func() { upload("greedy", pr, "multipart/form-data; boundary=xx") })
		if _, err := io.WriteString(pw, parts.String()); err != nil {
			t.Fatal(err)
		}
	}
	// The pipe hands over everything written, so only the last part is open.
	uploads.mu.Lock()
	held := uploads.byProject["greedy"]
	uploads.mu.Unlock()
	if sent := int64(conns * parts.Len()); held == 0 || held > 5*sent {
		t.Errorf("%d bytes sent hold %d", sent, held)
	}

	if err := uploads.reserve("greedy", maxProjectHeld-1<<20); err != nil {
		t.Fatal(err)
	}
	for project, want := range map[string]int{"greedy": 429, "other": 200} {
		body, ct := form(t, formPart{"model", "", "whisper"}, formPart{"file", "a", strings.Repeat("x", 3<<20)})
		if code := upload(project, body, ct); code != want {
			t.Errorf("%s: got %d, want %d", project, code, want)
		}
	}
	uploads.release("greedy", maxProjectHeld-1<<20)
	for _, pw := range stalled {
		_ = pw.CloseWithError(io.ErrUnexpectedEOF)
	}
	wg.Wait()
	noUploadsHeld(t)
}

// Usage follows the image data: a client that hangs up once it has the image
// is charged an estimate, unless the upstream had already failed.
func TestMediaDisconnectBeforeUsage(t *testing.T) {
	for name, c := range map[string]struct {
		ctype, reply string
		breaks       bool // the upstream breaks off instead of the client
		cost         float64
		in, out      int
	}{
		"json":          {"application/json", `{"data":[{"b64_json":"iVBORw0KGgo`, false, 2*0.1 + (4*1+2048*10)/1e6, 4, 2048},
		"stream":        {"text/event-stream", "data: {\"type\":\"image_edit.partial_image\",\"b64_json\":\"iVBO\"}\n\n", false, 2*0.1 + (4*1+2048*10)/1e6, 4, 2048},
		"usage read":    {"text/event-stream", "data: {\"type\":\"image_edit.completed\",\"usage\":{\"input_tokens\":9,\"output_tokens\":100}}\n\n", false, 2*0.1 + (9*1+100*10)/1e6, 9, 100},
		"error event":   {"text/event-stream", "data: {\"type\":\"error\",\"error\":{\"message\":\"oom\"}}\n\n", false, 0, 0, 0},
		"upstream dies": {"application/json", `{"data":[{"b64_json":"iVBORw0KGgo`, true, 0, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", c.ctype)
				_, _ = io.WriteString(w, c.reply)
				w.(http.Flusher).Flush()
				if c.breaks {
					panic(http.ErrAbortHandler)
				}
				<-r.Context().Done()
			}))
			defer up.Close()
			m := testModel("img", up.URL)
			m.InputPrice, m.OutputPrice, m.RequestPrice = 1, 10, 0.1
			g := newRoutingGateway(m)
			srv := mediaServer(t, g)

			// Neither the embedded image nor max_tokens may steer the estimate.
			body := `{"model":"img","prompt":"a small cat","n":2,"max_tokens":1,"image":"data:image/png;base64,` + strings.Repeat("A", 90_000) + `"}`
			resp, err := http.Post(srv.URL+"/v1/images/edits", "application/json", strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			if c.breaks {
				_, _ = io.Copy(io.Discard, resp.Body)
			} else if _, err := io.ReadFull(resp.Body, make([]byte, len(c.reply))); err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			l := mediaLog(t, g)
			wantCost(t, l, c.cost)
			if l.PromptTokens != c.in || l.CompletionTokens != c.out || l.Error == nil {
				t.Errorf("tokens %d/%d, want %d/%d (error %v)", l.PromptTokens, l.CompletionTokens, c.in, c.out, l.Error)
			}
		})
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestMediaImagesChargedByCount(t *testing.T) {
	b64 := strings.Repeat("iVBORw0KGgo", 100_000) // 1.1 MB each
	var reply string
	ctype := "application/json"
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", ctype)
		_, _ = io.WriteString(w, reply)
	}))
	defer up.Close()
	m := testModel("img", up.URL)
	m.RequestPrice, m.OutputPrice = 0.1, 10
	g := newRoutingGateway(m)
	g.Catalog.budgets["p"] = store.ProjectBudget{RecordContent: true}
	srv := mediaServer(t, g)
	generate := func() store.RequestLog {
		t.Helper()
		code, out := send(t, srv.URL+"/v1/images/generations", "application/json", strings.NewReader(`{"model":"img","prompt":"a cat","n":3}`))
		if code != 200 || out != reply {
			t.Fatalf("got %d, %d bytes of %d", code, len(out), len(reply))
		}
		return mediaLog(t, g)
	}

	// Two of the three images came back; usage follows the base64.
	reply = fmt.Sprintf(`{"created":1,"data":[{"b64_json":%q,"revised_prompt":"a \"fat\" cat"},{"b64_json":%q}],"usage":{"input_tokens":5,"output_tokens":2000,"total_tokens":2005}}`, b64, b64)
	l := generate()
	wantCost(t, l, 2*0.1+2000*10/1e6)
	if c := l.Content.Response; strings.Contains(c, "iVBOR") || !strings.Contains(c, binaryOmitted) || !strings.Contains(c, `a \"fat\" cat`) || l.Content.Truncated {
		t.Errorf("retained %s", truncate(c, 300))
	}

	// A server with a response shape of its own: the requested count applies.
	reply = `{"images":["http://x/1.png"]}`
	wantCost(t, generate(), 3*0.1)

	ctype = "text/event-stream"
	reply = fmt.Sprintf("event: image_generation.partial_image\ndata: {\"type\":\"image_generation.partial_image\",\"b64_json\":%q}\n\n"+
		"data: {\"type\":\"image_generation.completed\",\"b64_json\":%q,\"usage\":{\"input_tokens\":5,\"output_tokens\":1000}}\n\n", b64, b64)
	l = generate()
	wantCost(t, l, 0.1+1000*10/1e6)
	if strings.Contains(l.Content.Response, "iVBOR") {
		t.Error("image data retained")
	}
}

func TestMediaContentSafety(t *testing.T) {
	up := newFormUpstream(t, mediaReply(200, `{"data":[{"url":"http://x/1.png"}]}`))
	m := testModel("img", up.URL)
	g := newRoutingGateway(m)
	g.Catalog.budgets["p"] = store.ProjectBudget{RecordContent: true}
	g.SetSafety(SafetyConfig{Enabled: true, Action: "block", Words: []string{"forbidden"},
		PII: &PIIConfig{Enabled: true, Types: []string{"phone"}, Action: "mask"}})
	srv := mediaServer(t, g)

	body, ct := form(t, formPart{"model", "", "img"}, formPart{"prompt", "", "call 13812345678"}, formPart{"image", "a.png", "\x89PNG"})
	if code, out := send(t, srv.URL+"/v1/images/edits", ct, body); code != 200 {
		t.Fatalf("got %d %s", code, out)
	}
	if got := up.forms[0].Value["prompt"][0]; got != "call [手机号]" {
		t.Errorf("upstream prompt %q", got)
	}
	var kept map[string]any
	if err := json.Unmarshal([]byte(mediaLog(t, g).Content.Request), &kept); err != nil || kept["prompt"] != "call [手机号]" ||
		fmt.Sprint(kept["image"]) != "[[application/octet-stream, 4 bytes]]" {
		t.Errorf("retained %v (%v)", kept, err)
	}

	// A prompt sent as a file part is still a prompt.
	body, ct = form(t, formPart{"model", "", "img"}, formPart{"prompt", "p.txt", "something forbidden"}, formPart{"image", "a.png", "x"})
	if code, out := send(t, srv.URL+"/v1/images/edits", ct, body); code != 400 || !strings.Contains(out, "content_blocked") {
		t.Errorf("got %d %s", code, out)
	}
	mediaLog(t, g)
}

func TestMediaInputOptionsAndProviders(t *testing.T) {
	hits := 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		mediaReply(200, `{"data":[{}]}`)(w, r)
	}))
	defer up.Close()
	m := testModel("m", up.URL)
	m.BlockImage, m.BlockAudio = true, true
	g := newRoutingGateway(m)
	srv := mediaServer(t, g)

	for path, want := range map[string]int{"/v1/images/edits": 400, "/v1/audio/transcriptions": 400, "/v1/images/generations": 200, "/v1/audio/speech": 200} {
		body, ct := io.Reader(strings.NewReader(`{"model":"m","prompt":"x","input":"x"}`)), "application/json"
		if want == 400 {
			body, ct = form(t, formPart{"model", "", "m"}, formPart{"file", "a", "x"})
		}
		code, out := send(t, srv.URL+path, ct, body)
		if code != want || want == 400 && !strings.Contains(out, "unsupported_input") {
			t.Errorf("%s: %d %s", path, code, out)
		}
		mediaLog(t, g)
	}

	hits = 0
	for _, p := range []string{"anthropic", "gemini"} {
		m.Upstreams[0].Provider = p
		code, out := send(t, srv.URL+"/v1/images/generations", "application/json", strings.NewReader(`{"model":"m","prompt":"x"}`))
		if code != 400 || !strings.Contains(out, "unsupported_endpoint") || hits != 0 {
			t.Errorf("%s: %d %s", p, code, out)
		}
		mediaLog(t, g)
	}
}

// The per-image price is held while the request runs and spent afterwards.
func TestMediaPrepaidReservation(t *testing.T) {
	wallet := &fakeWallet{balance: 10}
	var held float64
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wallet.mu.Lock()
		held = wallet.held
		wallet.mu.Unlock()
		mediaReply(200, `{"data":[{},{}]}`)(w, r)
	}))
	defer up.Close()
	m := testModel("img", up.URL)
	m.RequestPrice = 2
	g := newRoutingGateway(m)
	g.Catalog.budgets["p"] = store.ProjectBudget{Prepaid: true}
	g.Wallet = wallet
	srv := mediaServer(t, g)

	send(t, srv.URL+"/v1/images/generations", "application/json", strings.NewReader(`{"model":"img","prompt":"x","n":3}`))
	wantCost(t, mediaLog(t, g), 4)
	wallet.mu.Lock()
	defer wallet.mu.Unlock()
	if held != 6 || wallet.balance != 6 || wallet.held != 0 {
		t.Errorf("held %v, balance %v, still reserved %v", held, wallet.balance, wallet.held)
	}
}

// request_price is for media endpoints only.
func TestRequestPriceNotChargedForChat(t *testing.T) {
	srv, _ := bodyUpstream(t)
	m := testModel("a", srv.URL)
	m.RequestPrice = 5
	if _, l := call(t, newRoutingGateway(m), nil, chatBody); l.Cost != 0 {
		t.Errorf("cost %v", l.Cost)
	}
}

func TestJSONScan(t *testing.T) {
	long := strings.Repeat(`中中\"\\`, maxScanString/10)
	doc := `{"a":"` + long + `","b":{"c":"x\"}"},"usage":{"input_tokens":7}}`
	for _, step := range []int{1, 7, 4096, len(doc)} {
		var s jsonScan
		for i := 0; i < len(doc); i += step {
			s.write([]byte(doc[i:min(i+step, len(doc))]))
		}
		var out struct {
			A     string
			B     struct{ C string }
			Usage usage
		}
		if err := json.Unmarshal(s.buf, &out); err != nil {
			t.Fatalf("step %d: %v", step, err)
		}
		if out.B.C != `x"}` || out.Usage.InputTokens != 7 || len(s.buf) > maxScanString+200 || !strings.HasPrefix(out.A, `中中"\`) {
			t.Errorf("step %d: %d bytes, %+v", step, len(s.buf), out.B)
		}
	}
}
