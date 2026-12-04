package tunnel

import (
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ghostman/internal/engine"
)

func TestLocalURL(t *testing.T) {
	cases := []struct {
		target      string
		appendPath  bool
		path, query string
		want        string
	}{
		{"http://localhost:8787", true, "/orders/42", "a=1&b=2", "http://localhost:8787/orders/42?a=1&b=2"},
		{"http://localhost:8787/", true, "/orders", "", "http://localhost:8787/orders"},
		{"http://localhost:8787/api/", true, "/v1/hook", "", "http://localhost:8787/api/v1/hook"},
		{"http://localhost:8787/api?k=v", true, "/x", "a=1", "http://localhost:8787/api/x?k=v&a=1"},
		{"http://localhost:8787", true, "/", "", "http://localhost:8787/"},
		{"http://localhost:8787/dir", true, "/sub/", "", "http://localhost:8787/dir/sub/"},
		{"http://localhost:8787/fixed?k=v", false, "/orders", "a=1", "http://localhost:8787/fixed?k=v"}, // OFF: the target as is
	}
	for _, c := range cases {
		got, err := LocalURL(c.target, c.appendPath, c.path, c.query)
		if err != nil || got != c.want {
			t.Errorf("LocalURL(%q, %v, %q, %q) = %q, %v; want %q", c.target, c.appendPath, c.path, c.query, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "localhost:8787", "ftp://x", "http://"} {
		if _, err := ValidateTarget(bad); err == nil {
			t.Errorf("ValidateTarget(%q) should fail", bad)
		}
	}
}

// Header rules: received headers verbatim (order, repeats, signature headers)
// minus transport ones; Host from the target; the tunnel's own two added.
func TestBuildSpecHeaders(t *testing.T) {
	f := ReqFrame{ID: 7, Method: "POST", Path: "/hook", Query: "x=1", BodyB64: base64.StdEncoding.EncodeToString([]byte("{\"a\":1}")),
		Headers: []Header{
			{"Host", "hooks.ghostman.uz"}, {"Content-Type", "application/json"}, {"X-Signature", "sha256=abc"},
			{"Content-Length", "7"}, {"Connection", "keep-alive"}, {"Accept-Encoding", "gzip"}, {"X-Multi", "1"}, {"X-Multi", "2"},
			{"Transfer-Encoding", "chunked"},
		}}
	spec, err := BuildSpec(Config{Target: "http://127.0.0.1:8787", AppendPath: true}, "abc123", f)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, h := range spec.Headers {
		got = append(got, h.Key+": "+h.Value)
	}
	want := "Content-Type: application/json|X-Signature: sha256=abc|X-Multi: 1|X-Multi: 2|X-Ghostman-Tunnel: abc123|X-Forwarded-Host: hooks.ghostman.uz"
	if strings.Join(got, "|") != want {
		t.Fatalf("headers:\n %s\nwant\n %s", strings.Join(got, "|"), want)
	}
	if spec.URL != "http://127.0.0.1:8787/hook?x=1" || spec.Method != http.MethodPost || spec.Body.Content != `{"a":1}` || spec.Body.ContentType != "" {
		t.Fatalf("spec = %+v", spec)
	}
	if _, err := BuildSpec(Config{Target: "http://x"}, "s", ReqFrame{BodyB64: "%%%"}); err == nil {
		t.Fatal("bad base64 must fail")
	}
}

func TestForwardRoundTrip(t *testing.T) {
	var gotHost, gotFwd, gotTunnel, gotSig, gotBody, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost, gotFwd, gotTunnel, gotSig = r.Host, r.Header.Get("X-Forwarded-Host"), r.Header.Get("X-Ghostman-Tunnel"), r.Header.Get("X-Signature")
		b, _ := io.ReadAll(r.Body)
		gotBody, gotPath = string(b), r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Reply", "yes")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	eng := engine.New(LocalTimeout)
	f := ReqFrame{Type: "req", ID: 9, Method: "POST", Path: "/orders", Query: "a=1",
		Headers: []Header{{"Host", "hooks.test"}, {"X-Signature", "sig"}}, BodyB64: base64.StdEncoding.EncodeToString([]byte("hello"))}
	out, ok := Forward(context.Background(), eng, Config{Target: srv.URL, AppendPath: true}, "slug1", f, time.Now())
	if !ok || out.Type != "resp" || out.ID != 9 || out.Status != 201 {
		t.Fatalf("out = %+v %v", out, ok)
	}
	body, _ := base64.StdEncoding.DecodeString(out.BodyB64)
	if string(body) != `{"ok":true}` {
		t.Fatalf("body = %q", body)
	}
	if gotHost != strings.TrimPrefix(srv.URL, "http://") || gotFwd != "hooks.test" || gotTunnel != "slug1" || gotSig != "sig" || gotBody != "hello" || gotPath != "/orders?a=1" {
		t.Fatalf("local saw host=%q fwd=%q tunnel=%q sig=%q body=%q path=%q", gotHost, gotFwd, gotTunnel, gotSig, gotBody, gotPath)
	}
	for _, h := range out.Headers {
		if strings.EqualFold(h.Key, "Content-Length") {
			t.Fatal("transport headers are not sent back")
		}
	}
	if out.Timings.WaitMs == nil || out.Timings.DownloadMs == nil || out.Timings.AppMs < 0 { // 0 is possible: Windows' coarse monotonic clock
		t.Fatalf("timings = %+v", out.Timings)
	}
	// Second request on the same keep-alive connection: connect is not measured, reused is.
	out2, _ := Forward(context.Background(), eng, Config{Target: srv.URL, AppendPath: true}, "slug1", f, time.Now())
	if !out2.Timings.Reused || out2.Timings.ConnectMs != nil {
		t.Fatalf("second timings = %+v", out2.Timings)
	}
}

// Local failure: by default a 502 frame naming the reason; with "fallback on
// local failure" no frame at all (the server answers with the fallback).
func TestForwardLocalFailure(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := "http://" + l.Addr().String()
	_ = l.Close() // nothing listens there now: connection refused
	eng := engine.New(LocalTimeout)
	f := ReqFrame{ID: 3, Method: "GET", Path: "/"}
	out, ok := Forward(context.Background(), eng, Config{Target: dead}, "s", f, time.Now())
	body, _ := base64.StdEncoding.DecodeString(out.BodyB64)
	if !ok || out.Status != 502 || !strings.HasPrefix(string(body), "ghostman tunnel: ") || !strings.Contains(string(body), "refused") {
		t.Fatalf("refused → %d %q %v", out.Status, body, ok)
	}
	if _, ok := Forward(context.Background(), eng, Config{Target: dead, FallbackOnLocalFailure: true}, "s", f, time.Now()); ok {
		t.Fatal("fallback on local failure must send no frame")
	}
	// A slow handler past the local timeout is a failure too.
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()
	out, ok = Forward(context.Background(), engine.New(200*time.Millisecond), Config{Target: slow.URL}, "s", f, time.Now())
	body, _ = base64.StdEncoding.DecodeString(out.BodyB64)
	if !ok || out.Status != 502 || !strings.Contains(string(body), "timed out") {
		t.Fatalf("timeout → %d %q", out.Status, body)
	}
}

func TestForwardTruncatesTo1MB(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", MaxBody+500)))
	}))
	defer srv.Close()
	out, _ := Forward(context.Background(), engine.New(LocalTimeout), Config{Target: srv.URL}, "s", ReqFrame{Method: "GET"}, time.Now())
	body, _ := base64.StdEncoding.DecodeString(out.BodyB64)
	var mark string
	for _, h := range out.Headers {
		if h.Key == "X-Ghostman-Truncated" {
			mark = h.Value
		}
	}
	if len(body) != MaxBody || mark != "body cut to 1048576 of 1049076 bytes" {
		t.Fatalf("len %d mark %q", len(body), mark)
	}
	small := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer small.Close()
	out, _ = Forward(context.Background(), engine.New(LocalTimeout), Config{Target: small.URL}, "s", ReqFrame{Method: "GET"}, time.Now())
	for _, h := range out.Headers {
		if h.Key == "X-Ghostman-Truncated" {
			t.Fatal("no truncation header for a small body")
		}
	}
}
