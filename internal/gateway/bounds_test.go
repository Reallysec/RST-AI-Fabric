// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Anhui Reallysec Information Technology Ltd.

package gateway

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/reallysec/rst-ai-fabric/internal/gateway/adapter"
	"github.com/reallysec/rst-ai-fabric/internal/store"
)

// endless is a stream that never ends its line.
type endless struct{ read int }

func (e *endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	e.read += len(p)
	return len(p), nil
}
func (e *endless) Close() error { return nil }

func TestStreamLineIsBounded(t *testing.T) {
	src := &endless{}
	_, err := io.Copy(io.Discard, newTextStream(src))
	if !errors.Is(err, adapter.ErrEventTooLarge) || src.read > 2*adapter.MaxEvent {
		t.Fatalf("read %d bytes, err %v", src.read, err)
	}
	// Ordinary lines, longer than the reader's buffer included, are unchanged.
	in := "data: " + strings.Repeat("a", 200<<10) + "\n\ndata: [DONE]\n\ntail"
	r := bufio.NewReaderSize(strings.NewReader(in), 16)
	var got strings.Builder
	for {
		line, err := adapter.ReadLine(r)
		got.Write(line)
		if err != nil {
			if err != io.EOF {
				t.Fatal(err)
			}
			break
		}
	}
	if got.String() != in {
		t.Fatal("lines changed")
	}
}

// The upstream's key and the prompt go to the server an administrator entered,
// not to where it points.
func TestUpstreamRedirects(t *testing.T) {
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked = true }))
	defer other.Close()
	up := newFakeUpstream(t)
	up.behavior["a"] = func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1/chat/completions", http.StatusTemporaryRedirect)
	}
	up.behavior["b"] = func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/") {
			http.Redirect(w, r, r.URL.Path+"/", http.StatusTemporaryRedirect)
			return
		}
		okAnswer("b")(w, r)
	}
	g := newRoutingGateway(testModel("a", up.URL), testModel("b", up.URL))
	if w, _ := call(t, g, nil, chatBody); w.Code != http.StatusBadGateway || leaked {
		t.Fatalf("redirect to another server: %d, followed %v", w.Code, leaked)
	}
	if w, _ := call(t, g, nil, strings.Replace(chatBody, `"a"`, `"b"`, 1)); w.Code != http.StatusOK {
		t.Fatalf("redirect on the same server: %d %s", w.Code, w.Body)
	}
}

func TestManyJSONValuesAreRefused(t *testing.T) {
	g := newRoutingGateway()
	body := `{"model":"nope","x":[` + strings.Repeat("{},", 5<<20) + `{}]}`
	if w, _ := call(t, g, nil, body); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("got %d %s", w.Code, w.Body)
	}
	// So are they inside the arguments of a tool call, which are decoded later.
	for _, key := range []string{"arguments", `argument\u0073`} {
		nested := `{"model":"nope","messages":[{"role":"assistant","tool_calls":[{"function":{"` + key + `":"{\"a\":[` +
			strings.Repeat(`\u007b},`, 4<<20) + `{}]}"}}]}]}`
		if n := adapter.JSONSize([]byte(nested)); n < maxJSON {
			t.Fatalf("%s: estimated at %d bytes", key, n)
		}
	}
	// A large batch of token ids and a long text are ordinary requests.
	for _, body := range []string{
		`{"model":"nope","input":[` + strings.Repeat("12345,", 1<<20) + `1]}`,
		`{"model":"nope","input":"` + strings.Repeat(`{[,\"`, 4<<20) + `"}`,
	} {
		if w, _ := call(t, g, nil, body); w.Code != http.StatusNotFound {
			t.Fatalf("got %d %s", w.Code, w.Body)
		}
	}
	if decoded.total != 0 || len(decoded.byProject) != 0 {
		t.Fatalf("not released: %+v", &decoded)
	}
	// One project cannot hold all of the pool.
	ids := []byte(strings.Repeat("1,", 3<<20))
	free, err := holdJSON("p", ids)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := holdJSON("p", ids); !errors.Is(err, errJSONBusy) {
		t.Fatalf("second request of the project: %v", err)
	}
	free2, err := holdJSON("q", ids)
	if err != nil {
		t.Fatalf("another project: %v", err)
	}
	free()
	free2()
}

// Hanging up early is charged once the model server has the whole request, and
// never for a batch line, which runs again after a restart.
func TestCancelledRequestIsCharged(t *testing.T) {
	var cancel context.CancelFunc
	up := newFakeUpstream(t)
	up.behavior["a"] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		time.Sleep(50 * time.Millisecond)
		cancel()
		<-r.Context().Done()
	}
	send := func(url, priority string, rt http.RoundTripper) int {
		g := newRoutingGateway(testModel("a", url))
		if rt != nil {
			g.HTTP = &http.Client{Transport: rt}
		}
		var ctx context.Context
		ctx, cancel = context.WithCancel(context.Background())
		defer cancel()
		r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(chatBody)).WithContext(ctx)
		g.handle(httptest.NewRecorder(), r, endpoints[0], &store.APIKey{ID: "key", ProjectID: "p", Status: "active", Priority: priority})
		return (<-g.Recorder.ch).PromptTokens
	}
	if n := send(up.URL, "normal", nil); n != len(chatBody)/3 {
		t.Errorf("cut off while the model worked: charged %d tokens", n)
	}
	if n := send(up.URL, priorityBatch, nil); n != 0 {
		t.Errorf("batch line: charged %d tokens", n)
	}
	dialing := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	if n := send("http://10.255.255.1/v1", "normal", dialing); n != 0 {
		t.Errorf("never connected: charged %d tokens", n)
	}
}

// A client that stops reading loses its connection instead of keeping the
// handler, and the model slot it holds, busy.
func TestStalledReaderIsCutOff(t *testing.T) {
	ended := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dw := newDeadlineWriter(w)
		defer dw.done()
		dw.timeout = 200 * time.Millisecond
		for {
			if _, err := dw.Write(make([]byte, 1<<20)); err != nil {
				ended <- err
				return
			}
			dw.Flush()
		}
	}))
	defer srv.Close()
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("still writing")
	}
}

// A quiet model does not cost the client its connection, and the connection
// can be used again.
func TestWriteDeadlineSparesSlowModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dw := newDeadlineWriter(w)
		defer dw.done()
		dw.timeout = 50 * time.Millisecond
		for range 3 {
			_, _ = io.WriteString(dw, "x")
			dw.Flush()
			time.Sleep(120 * time.Millisecond)
		}
	}))
	defer srv.Close()
	for range 2 {
		resp, err := srv.Client().Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || string(b) != "xxx" {
			t.Fatalf("%q %v", b, err)
		}
	}
}

func TestOutputCapHolds(t *testing.T) {
	srv, received := bodyUpstream(t)
	m := testModel("a", srv.URL)
	g := newRoutingGateway(m)
	k := &store.APIKey{ID: "key", ProjectID: "p", Status: "active", Priority: "normal", MaxTokensCap: 100}
	send := func(path, fields string) int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"a","messages":[{"role":"user","content":"hi"}],`+fields+`}`))
		g.handle(w, r, endpointFor(path), k)
		<-g.Recorder.ch
		return w.Code
	}
	for _, c := range []struct{ path, fields string }{
		{"/v1/messages", `"max_completion_tokens":1`},
		{"/v1/chat/completions", `"max_completion_tokens":0`},
		{"/v1/chat/completions", `"max_tokens":-1`},
		{"/v1/chat/completions", `"max_tokens":0,"echo":true`},
	} {
		if code := send(c.path, c.fields); code != 200 {
			t.Fatalf("%s: %d", c.fields, code)
		}
		if got := outputLimit(received("a")); got != 100 {
			t.Errorf("%s %s: sent upstream with limit %d", c.path, c.fields, got)
		}
	}
	// A count sent as a string counts too: 4 answers of 25 tokens, or too many.
	if code := send("/v1/chat/completions", `"n":"4"`); code != 200 || outputLimit(received("a")) != 25 {
		t.Errorf(`"n":"4": %d`, code)
	}
	for _, f := range []string{`"n":"1000"`, `"n":"007"`, `"n":true`, `"best_of":"x"`} {
		if code := send("/v1/chat/completions", f); code != http.StatusBadRequest {
			t.Errorf("%s: %d", f, code)
		}
	}
}

func TestClientIPSeveralHeaders(t *testing.T) {
	trusted, _ := ParseCIDRs("10.0.0.0/8")
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.2:1234"
	r.Header.Add("X-Forwarded-For", "192.168.1.5")
	r.Header.Add("X-Forwarded-For", "203.0.113.9")
	if got := ClientIP(r, trusted); got != "203.0.113.9" {
		t.Fatalf("client IP %s", got)
	}
}

func TestUnknownKeysAreSwept(t *testing.T) {
	c := NewCatalog(nil)
	now := time.Now()
	c.keys["old"] = cachedKey{at: now.Add(-keyCacheTTL)}
	c.keys["new"] = cachedKey{at: now}
	if c.sweep(now); len(c.keys) != 1 {
		t.Fatalf("%d keys left", len(c.keys))
	}
}
