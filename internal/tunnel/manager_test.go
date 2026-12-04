package tunnel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"ghostman/internal/engine"
)

// fakeServer is the server side of tunnels: per endpoint it accepts (live) or
// refuses with 409 (static), counts dials, echoes pings, and lets the test send
// frames / close the current connection with a code.
type fakeServer struct {
	t     *testing.T
	srv   *httptest.Server
	mu    sync.Mutex
	mode  map[string]string // id → live | static
	dials map[string]int
	conns map[string]*websocket.Conn
	resps map[string][]RespFrame
	auth  string
}

func newFakeServer(t *testing.T) *fakeServer {
	f := &fakeServer{t: t, mode: map[string]string{}, dials: map[string]int{}, conns: map[string]*websocket.Conn{}, resps: map[string][]RespFrame{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeServer) handle(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/") // api v1 webhooks {id} tunnel
	if len(parts) != 5 || parts[4] != "tunnel" {
		http.NotFound(w, r)
		return
	}
	id := parts[3]
	f.mu.Lock()
	f.dials[id]++
	f.auth = r.Header.Get("Authorization")
	mode := f.mode[id]
	f.mu.Unlock()
	if mode != "live" {
		http.Error(w, "endpoint is not in live mode", http.StatusConflict)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	c.SetReadLimit(16 << 20)
	f.mu.Lock()
	if old := f.conns[id]; old != nil {
		_ = old.Close(4000, "replaced") // one tunnel per endpoint
	}
	f.conns[id] = c
	f.mu.Unlock()
	ctx := context.Background()
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		var head struct {
			Type string          `json:"type"`
			T    json.RawMessage `json:"t"`
		}
		_ = json.Unmarshal(data, &head)
		switch head.Type {
		case "ping":
			_ = c.Write(ctx, websocket.MessageText, []byte(`{"type":"pong","t":`+string(head.T)+`}`))
		case "resp":
			var rf RespFrame
			_ = json.Unmarshal(data, &rf)
			f.mu.Lock()
			f.resps[id] = append(f.resps[id], rf)
			f.mu.Unlock()
		}
	}
}

func (f *fakeServer) conn(id string) *websocket.Conn {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.conns[id]
}

func (f *fakeServer) dialCount(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dials[id]
}

func (f *fakeServer) send(id string, frame ReqFrame) {
	b, _ := json.Marshal(frame)
	if err := f.conn(id).Write(context.Background(), websocket.MessageText, b); err != nil {
		f.t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for: %s", what)
}

func stateOf(m *Manager, id string) State {
	for _, s := range m.States() {
		if s.EndpointID == id {
			return s
		}
	}
	return State{}
}

func newTestManager(f *fakeServer) *Manager {
	m := NewManager(engine.New(LocalTimeout), Dialer(func() (string, string) { return f.srv.URL, "tok" }), nil)
	m.BackoffMin, m.BackoffMax = 20*time.Millisecond, 100*time.Millisecond
	m.PingEvery, m.PingWait = 50*time.Millisecond, 50*time.Millisecond
	return m
}

// Three tunnels at once, each with its own fate: one is dropped (reconnects on
// its own), one is replaced by another app (stops, no retries), one is switched
// to static (stops); a paused one (left out of Ensure) closes with no retries.
func TestMultiTunnelLifecycle(t *testing.T) {
	f := newFakeServer(t)
	for _, id := range []string{"a", "b", "c"} {
		f.mode[id] = "live"
	}
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer local.Close()
	m := newTestManager(f)
	defer m.Close()
	cfg := Config{Target: local.URL, AppendPath: true}
	m.Ensure([]Desired{{"a", "sa", cfg}, {"b", "sb", cfg}, {"c", "sc", cfg}})
	for _, id := range []string{"a", "b", "c"} {
		eventually(t, id+" connected", func() bool { return stateOf(m, id).Status == StatusConnected })
	}
	if f.auth != "Bearer tok" {
		t.Fatalf("handshake auth = %q", f.auth)
	}

	// a: dropped abnormally → reconnects independently; b and c keep their one dial.
	_ = f.conn("a").CloseNow()
	eventually(t, "a redialed", func() bool { return f.dialCount("a") == 2 && stateOf(m, "a").Status == StatusConnected })

	// b: replaced (4000) → stopped "replaced", never redialed.
	_ = f.conn("b").Close(4000, "replaced")
	eventually(t, "b stopped", func() bool { return stateOf(m, "b").Status == StatusStopped })
	if s := stateOf(m, "b"); s.Reason != ReasonReplaced || !strings.Contains(s.Error, "another Ghostman app") {
		t.Fatalf("b = %+v", s)
	}

	// c: switched to static on the server (4001) → stopped "static".
	f.mu.Lock()
	f.mode["c"] = "static"
	f.mu.Unlock()
	_ = f.conn("c").Close(4001, "not live")
	eventually(t, "c stopped", func() bool { return stateOf(m, "c").Reason == ReasonStatic })

	// Ensure again with everything still desired: a stays, b stays stopped
	// ("replaced" is only undone by Reconnect), c is retried — and the server
	// refuses with 409 → stopped static again.
	m.Ensure([]Desired{{"a", "sa", cfg}, {"b", "sb", cfg}, {"c", "sc", cfg}})
	eventually(t, "c refused", func() bool { return f.dialCount("c") == 2 && stateOf(m, "c").Reason == ReasonStatic })
	time.Sleep(300 * time.Millisecond)
	if f.dialCount("b") != 1 || f.dialCount("c") != 2 || f.dialCount("a") != 2 {
		t.Fatalf("dials a=%d b=%d c=%d", f.dialCount("a"), f.dialCount("b"), f.dialCount("c"))
	}

	// Pause a (it leaves the desired set): closes, forgotten, no retries.
	m.Ensure([]Desired{{"b", "sb", cfg}})
	time.Sleep(300 * time.Millisecond)
	if f.dialCount("a") != 2 || stateOf(m, "a").EndpointID != "" {
		t.Fatalf("paused a: dials %d state %+v", f.dialCount("a"), stateOf(m, "a"))
	}

	// Reconnect takes b back.
	m.Reconnect("b")
	eventually(t, "b reconnected", func() bool { return stateOf(m, "b").Status == StatusConnected && f.dialCount("b") == 2 })
}

// Frames are served concurrently: a slow request does not hold back a fast one;
// replies carry their ids. Pings get measured.
func TestParallelFramesAndPing(t *testing.T) {
	f := newFakeServer(t)
	f.mode["p"] = "live"
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			time.Sleep(400 * time.Millisecond)
		}
		_, _ = w.Write([]byte(r.URL.Path))
	}))
	defer local.Close()
	m := newTestManager(f)
	defer m.Close()
	m.Ensure([]Desired{{"p", "sp", Config{Target: local.URL, AppendPath: true}}})
	eventually(t, "connected", func() bool { return stateOf(m, "p").Status == StatusConnected })
	f.send("p", ReqFrame{Type: "req", ID: 1, Method: "GET", Path: "/slow"})
	f.send("p", ReqFrame{Type: "req", ID: 2, Method: "GET", Path: "/fast"})
	eventually(t, "two replies", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.resps["p"]) == 2
	})
	f.mu.Lock()
	first, second := f.resps["p"][0], f.resps["p"][1]
	f.mu.Unlock()
	body, _ := base64.StdEncoding.DecodeString(second.BodyB64)
	if first.ID != 2 || second.ID != 1 || string(body) != "/slow" || second.Timings.AppMs < 400 {
		t.Fatalf("order %d,%d body %q app_ms %v", first.ID, second.ID, body, second.Timings.AppMs)
	}
	eventually(t, "ping measured", func() bool { return stateOf(m, "p").Ping.CurrentMs != nil })
	if s := stateOf(m, "p"); s.Ping.Band != BandGood {
		t.Fatalf("local ping band = %q (%v)", s.Ping.Band, s.Ping.BandAvgMs)
	}
}

func TestWebSocketURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://api.ghostman.uz":    "wss://api.ghostman.uz/api/v1/webhooks/e1/tunnel",
		"http://127.0.0.1:8081/":     "ws://127.0.0.1:8081/api/v1/webhooks/e1/tunnel",
		"https://example.com/ghost/": "wss://example.com/ghost/api/v1/webhooks/e1/tunnel",
	} {
		if got, err := URL(in, "e1"); err != nil || got != want {
			t.Errorf("URL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}
