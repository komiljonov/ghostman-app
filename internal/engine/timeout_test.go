package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A send's own timeout (the cascade's resolved value) bounds it, names its
// source, and replaces the engine default in both directions.
func TestSendTimeout(t *testing.T) {
	stall := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(3 * time.Second):
		case <-r.Context().Done():
		}
		_, _ = w.Write([]byte("late"))
	}))
	defer stall.Close()
	e := New(DefaultTimeout)

	start := time.Now()
	_, err := e.Send(context.Background(), RequestSpec{Method: "GET", URL: stall.URL},
		SendOptions{Timeout: time.Second, TimeoutSource: "set on folder 'slow-reports'"})
	took := time.Since(start)
	if err == nil || err.Error() != "request timed out after 1s (set on folder 'slow-reports')" {
		t.Fatalf("err = %v", err)
	}
	if took < 900*time.Millisecond || took > 2*time.Second {
		t.Fatalf("failed after %s, want about 1s", took)
	}
	if hops := HopsOf(err); len(hops) != 1 || hops[0].FailedPhase == "" {
		t.Fatalf("the timing panel's failed hop: %+v", hops)
	}

	// A generous per-send timeout beats a SHORTER engine default (no hidden cap).
	short := New(500 * time.Millisecond)
	resp, err := short.Send(context.Background(), RequestSpec{Method: "GET", URL: stall.URL}, SendOptions{Timeout: 10 * time.Second})
	if err != nil || resp.Body != "late" {
		t.Fatalf("generous timeout: %v", err)
	}
	// No per-send value: the engine's own (tunnel replays keep theirs), unnamed.
	if _, err := short.Send(context.Background(), RequestSpec{Method: "GET", URL: stall.URL}, SendOptions{}); err == nil || err.Error() != "request timed out after 500ms" {
		t.Fatalf("engine default: %v", err)
	}
}

// One deadline covers the whole redirect chain: three hops of 600 ms each run
// out a 1.5 s limit on the third, although no single hop is slow.
func TestTimeoutCoversRedirectChain(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(600 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		n, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/"))
		if n < 3 {
			http.Redirect(w, r, srv.URL+"/"+strconv.Itoa(n+1), http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("done"))
	}))
	defer srv.Close()
	e := New(DefaultTimeout)

	start := time.Now()
	_, err := e.Send(context.Background(), RequestSpec{Method: "GET", URL: srv.URL + "/0"},
		SendOptions{FollowRedirects: true, Timeout: 1500 * time.Millisecond, TimeoutSource: "global default"})
	if err == nil || !strings.Contains(err.Error(), "timed out after 1.5s (global default)") {
		t.Fatalf("err = %v", err)
	}
	if took := time.Since(start); took > 2500*time.Millisecond {
		t.Fatalf("took %s: the limit is per send, not per hop", took)
	}
	if hops := HopsOf(err); len(hops) != 3 {
		t.Fatalf("hops = %d, want 2 redirects + the failed third", len(hops))
	}
	// Enough for the whole chain: succeeds.
	if resp, err := e.Send(context.Background(), RequestSpec{Method: "GET", URL: srv.URL + "/0"},
		SendOptions{FollowRedirects: true, Timeout: 5 * time.Second}); err != nil || resp.Body != "done" {
		t.Fatalf("chain within the limit: %v", err)
	}
}

func TestFormatLimit(t *testing.T) {
	for d, want := range map[time.Duration]string{
		5 * time.Second: "5s", 90 * time.Second: "90s", 600 * time.Second: "600s",
		1500 * time.Millisecond: "1.5s", 500 * time.Millisecond: "500ms",
	} {
		if got := FormatLimit(d); got != want {
			t.Errorf("%s → %q, want %q", d, got, want)
		}
	}
}
