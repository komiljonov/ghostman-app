package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"ghostman/internal/engine"
)

// Connection lifecycle, per endpoint and independent of every other one:
//
//	connecting → connected → (dropped) → error, retry after a backoff (1 s, doubling
//	to 30 s; reset after a connection that came up; a wake-up — the machine
//	resuming, a network change — retries at once) → connecting …
//
// A connection the server ENDS on purpose is not retried: 4000 replaced by a
// newer connection (another app took the tunnel — retrying would fight over it;
// Reconnect takes it back), 4001 / dial 409 no longer live, 4003 / dial 401
// session ended or access lost, 4004 / dial 404 deleted. Ensure restarts a
// stopped tunnel when it is desired again (e.g. switched back to live) — except
// "replaced", which only Reconnect undoes.

// Statuses.
const (
	StatusConnecting = "connecting"
	StatusConnected  = "connected"
	StatusError      = "error"   // dropped / refused: retrying (RetryInMs)
	StatusStopped    = "stopped" // ended on purpose (Reason)
)

// Stop reasons.
const (
	ReasonReplaced = "replaced"
	ReasonStatic   = "static"
	ReasonSession  = "session"
	ReasonDeleted  = "deleted"
)

// State is one tunnel's connection as the UI shows it.
type State struct {
	EndpointID string       `json:"endpoint_id"`
	Status     string       `json:"status"`
	Reason     string       `json:"reason,omitempty"`
	Error      string       `json:"error,omitempty"`       // the last error (kept while reconnecting)
	Since      string       `json:"since"`                 // RFC 3339: when Status was entered
	RetryInMs  int64        `json:"retry_in_ms,omitempty"` // StatusError: the next attempt
	Ping       PingSnapshot `json:"ping"`
}

// Desired is a tunnel that should be connected.
type Desired struct {
	EndpointID string
	Slug       string
	Config     Config
}

// DialFunc opens an endpoint's tunnel WebSocket (resp is the handshake response
// when the server refused, for its status).
type DialFunc func(ctx context.Context, endpointID string) (*websocket.Conn, *http.Response, error)

// Manager runs every tunnel. Safe for concurrent use.
type Manager struct {
	eng      *engine.Engine
	dial     DialFunc
	onChange func(State)

	// Timing knobs (tests shrink them).
	BackoffMin, BackoffMax time.Duration
	PingEvery, PingWait    time.Duration
	now                    func() time.Time

	mu      sync.Mutex
	tunnels map[string]*tunnel
	closed  bool
	// wakeMu guards wakeCh on its own: a tunnel goroutine reads it while Ensure
	// (holding mu) waits for that goroutine to stop.
	wakeMu sync.Mutex
	wakeCh chan struct{} // closed (and replaced) on Wake
	stopBg context.CancelFunc
}

// NewManager returns a manager; eng sends the local requests (its timeout is the
// local one); onChange (may be nil) gets every state change, from any goroutine.
func NewManager(eng *engine.Engine, dial DialFunc, onChange func(State)) *Manager {
	m := &Manager{eng: eng, dial: dial, onChange: onChange, BackoffMin: time.Second, BackoffMax: 30 * time.Second,
		PingEvery: PingInterval, PingWait: PingTimeout, now: time.Now,
		tunnels: map[string]*tunnel{}, wakeCh: make(chan struct{})}
	return m
}

// WatchWake starts the wake detector: the machine resuming (the wall clock jumps
// past the ticker) or a network change (the interface addresses change) wakes
// every backing-off tunnel at once.
func (m *Manager) WatchWake() {
	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.stopBg = cancel
	m.mu.Unlock()
	go func() {
		const every = 2 * time.Second
		t := time.NewTicker(every)
		defer t.Stop()
		last, addrs := time.Now().Round(0), addrHash()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			now, h := time.Now().Round(0), addrHash()
			if now.Sub(last) > 5*every || h != addrs {
				m.Wake()
			}
			last, addrs = now, h
		}
	}()
}

func addrHash() uint64 {
	as, err := net.InterfaceAddrs()
	if err != nil {
		return 0
	}
	ss := make([]string, 0, len(as))
	for _, a := range as {
		ss = append(ss, a.String())
	}
	sort.Strings(ss)
	h := fnv.New64a()
	_, _ = h.Write([]byte(strings.Join(ss, ",")))
	return h.Sum64()
}

// Wake retries every backing-off tunnel now.
func (m *Manager) Wake() {
	m.wakeMu.Lock()
	close(m.wakeCh)
	m.wakeCh = make(chan struct{})
	m.wakeMu.Unlock()
}

func (m *Manager) wakeChan() <-chan struct{} {
	m.wakeMu.Lock()
	defer m.wakeMu.Unlock()
	return m.wakeCh
}

// Ensure makes exactly the desired tunnels run: starts new ones, updates the
// config of running ones (no reconnect), restarts stopped ones (not "replaced"),
// and stops (and forgets) every other one.
func (m *Manager) Ensure(desired []Desired) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	want := map[string]Desired{}
	for _, d := range desired {
		want[d.EndpointID] = d
	}
	for id, t := range m.tunnels {
		if _, ok := want[id]; !ok {
			t.stop()
			delete(m.tunnels, id)
		}
	}
	for id, d := range want {
		t, ok := m.tunnels[id]
		if !ok {
			t = &tunnel{m: m, id: id}
			m.tunnels[id] = t
		}
		t.setConfig(d.Slug, d.Config)
		if !t.running() && t.reason() != ReasonReplaced {
			t.start()
		}
	}
}

// Reconnect (re)starts a known tunnel now, whatever stopped it.
func (m *Manager) Reconnect(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.tunnels[id]; ok && !m.closed {
		t.stop()
		t.start()
	}
}

// StopAll stops and forgets every tunnel (logout).
func (m *Manager) StopAll() { m.Ensure(nil) }

// Close stops everything for good.
func (m *Manager) Close() {
	m.StopAll()
	m.mu.Lock()
	m.closed = true
	if m.stopBg != nil {
		m.stopBg()
	}
	m.mu.Unlock()
}

// States returns every known tunnel's state, by endpoint id.
func (m *Manager) States() []State {
	m.mu.Lock()
	ts := make([]*tunnel, 0, len(m.tunnels))
	for _, t := range m.tunnels {
		ts = append(ts, t)
	}
	m.mu.Unlock()
	out := make([]State, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.snapshot())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].EndpointID < out[j].EndpointID })
	return out
}

// ---- one tunnel ----

type tunnel struct {
	m  *Manager
	id string

	mu      sync.Mutex
	slug    string
	cfg     Config
	state   State
	stats   Stats
	cancel  context.CancelFunc
	done    chan struct{}
	pending map[int64]time.Time // ping seq → sent
}

func (t *tunnel) setConfig(slug string, cfg Config) {
	t.mu.Lock()
	t.slug, t.cfg = slug, cfg
	t.mu.Unlock()
}

func (t *tunnel) config() (string, Config) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.slug, t.cfg
}

func (t *tunnel) running() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cancel != nil
}

func (t *tunnel) reason() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state.Status == StatusStopped {
		return t.state.Reason
	}
	return ""
}

// start / stop are called with m.mu held.
func (t *tunnel) start() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.mu.Lock()
	t.cancel, t.done = cancel, done
	t.mu.Unlock()
	go func() {
		defer close(done)
		t.run(ctx)
	}()
}

func (t *tunnel) stop() {
	t.mu.Lock()
	cancel, done := t.cancel, t.done
	t.cancel, t.done = nil, nil
	t.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

func (t *tunnel) set(update func(s *State)) {
	t.mu.Lock()
	prev := t.state.Status
	update(&t.state)
	t.state.EndpointID = t.id
	if t.state.Status != prev || t.state.Since == "" {
		t.state.Since = t.m.now().UTC().Format(time.RFC3339)
	}
	t.mu.Unlock()
	if t.m.onChange != nil {
		t.m.onChange(t.snapshot())
	}
}

func (t *tunnel) snapshot() State {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.state
	s.EndpointID = t.id
	if s.Status == StatusConnected {
		s.Ping = t.stats.Snapshot(t.m.now())
	} else {
		s.Ping = PingSnapshot{Spark: []*float64{}} // disconnected: "—"
	}
	return s
}

// run is the connection loop of one tunnel (until stopped or ended on purpose).
func (t *tunnel) run(ctx context.Context) {
	backoff := t.m.BackoffMin
	for ctx.Err() == nil {
		t.set(func(s *State) { s.Status, s.Reason, s.RetryInMs = StatusConnecting, "", 0 })
		connected, reason, err := t.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if reason != "" {
			// Stopped state and "not running" change together, so an Ensure that
			// sees the one also sees the other (and may restart it).
			t.set(func(s *State) {
				s.Status, s.Reason, s.Error = StatusStopped, reason, describe(reason, err)
				t.cancel, t.done = nil, nil
			})
			slog.Info("tunnel: ended", "endpoint", t.id, "reason", reason)
			return
		}
		if connected {
			backoff = t.m.BackoffMin
		}
		msg := "connection lost"
		if err != nil {
			msg = err.Error()
		}
		wait := backoff
		t.set(func(s *State) { s.Status, s.Error, s.RetryInMs = StatusError, msg, wait.Milliseconds() })
		slog.Info("tunnel: retrying", "endpoint", t.id, "in", wait, "err", msg)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-t.m.wakeChan():
			timer.Stop()
		}
		backoff = min(backoff*2, t.m.BackoffMax)
	}
}

func describe(reason string, err error) string {
	switch reason {
	case ReasonReplaced:
		return "another Ghostman app connected this tunnel"
	case ReasonStatic:
		return "the tunnel is in Static response mode"
	case ReasonSession:
		return "your session ended or project access was lost"
	case ReasonDeleted:
		return "the tunnel no longer exists"
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

// session is one connection: dial, serve frames, ping. Returns whether it came
// up, and a stop reason when the server ended it on purpose.
func (t *tunnel) session(ctx context.Context) (bool, string, error) {
	conn, resp, err := t.m.dial(ctx, t.id) //nolint:bodyclose // coder/websocket: the handshake response body never needs closing
	if err != nil {
		if resp != nil {
			switch resp.StatusCode {
			case http.StatusUnauthorized:
				return false, ReasonSession, err
			case http.StatusNotFound:
				return false, ReasonDeleted, err
			case http.StatusConflict:
				return false, ReasonStatic, err
			}
		}
		return false, "", dialError(err)
	}
	conn.SetReadLimit(16 << 20) // a 1 MiB body is ~1.4 MiB as base64
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer conn.Close(websocket.StatusNormalClosure, "")

	t.mu.Lock()
	t.stats.Reset()
	t.pending = map[int64]time.Time{}
	t.mu.Unlock()
	t.set(func(s *State) { s.Status, s.Error, s.Reason, s.RetryInMs = StatusConnected, "", "", 0 })
	slog.Info("tunnel: connected", "endpoint", t.id)

	var wmu sync.Mutex
	write := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		wmu.Lock()
		defer wmu.Unlock()
		wctx, c := context.WithTimeout(sctx, 10*time.Second)
		defer c()
		return conn.Write(wctx, websocket.MessageText, b)
	}
	go t.pinger(sctx, write)

	for {
		_, data, err := conn.Read(sctx)
		if err != nil {
			switch websocket.CloseStatus(err) {
			case 4000:
				return true, ReasonReplaced, err
			case 4001:
				return true, ReasonStatic, err
			case 4003:
				return true, ReasonSession, err
			case 4004:
				return true, ReasonDeleted, err
			}
			return true, "", readError(err)
		}
		var head struct {
			Type string          `json:"type"`
			T    json.RawMessage `json:"t"`
		}
		if json.Unmarshal(data, &head) != nil {
			continue
		}
		switch head.Type {
		case "req":
			var f ReqFrame
			if json.Unmarshal(data, &f) != nil {
				continue
			}
			received := t.m.now()
			go func() { // one goroutine per frame: replies go out in any order
				slug, cfg := t.config()
				lctx, c := context.WithTimeout(sctx, LocalTimeout)
				defer c()
				out, ok := Forward(lctx, t.m.eng, cfg, slug, f, received)
				if !ok {
					return // fallback on local failure: the server answers
				}
				out.Timings.AppMs = Millis(t.m.now().Sub(received))
				if err := write(out); err != nil {
					slog.Warn("tunnel: reply not sent", "endpoint", t.id, "capture", f.ID, "err", err)
				}
			}()
		case "pong":
			var seq int64
			if json.Unmarshal(head.T, &seq) == nil {
				t.pong(seq)
			}
		}
	}
}

func (t *tunnel) pinger(ctx context.Context, write func(any) error) {
	var seq int64
	tick := time.NewTicker(t.m.PingEvery)
	defer tick.Stop()
	send := func() {
		t.expire()
		seq++
		t.mu.Lock()
		t.pending[seq] = t.m.now()
		t.mu.Unlock()
		_ = write(map[string]any{"type": "ping", "t": seq})
	}
	send()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			send()
		}
	}
}

// expire turns pings without a pong after PingWait into missed samples.
func (t *tunnel) expire() {
	now := t.m.now()
	changed := false
	t.mu.Lock()
	for seq, sent := range t.pending {
		if now.Sub(sent) >= t.m.PingWait {
			delete(t.pending, seq)
			t.stats.Add(Sample{At: sent, Missed: true})
			changed = true
		}
	}
	t.mu.Unlock()
	if changed && t.m.onChange != nil {
		t.m.onChange(t.snapshot())
	}
}

func (t *tunnel) pong(seq int64) {
	now := t.m.now()
	t.mu.Lock()
	sent, ok := t.pending[seq]
	if ok {
		delete(t.pending, seq)
		t.stats.Add(Sample{At: sent, RTTMs: Millis(now.Sub(sent))})
	}
	t.mu.Unlock()
	if ok && t.m.onChange != nil {
		t.m.onChange(t.snapshot())
	}
}

func dialError(err error) error {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return errors.New("could not reach the server (timed out)")
	}
	return fmt.Errorf("could not connect: %w", err)
}

func readError(err error) error {
	if s := websocket.CloseStatus(err); s != -1 {
		return fmt.Errorf("the server closed the tunnel (%d)", s)
	}
	return errors.New("connection lost")
}

// ---- production dialing ----

// URL is the tunnel WebSocket URL for a server base URL: https → wss, http → ws.
func URL(serverBase, endpointID string) (string, error) {
	u, err := url.Parse(strings.TrimRight(serverBase, "/"))
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	default:
		return "", fmt.Errorf("unsupported server URL scheme %q", u.Scheme)
	}
	u.Path += "/api/v1/webhooks/" + url.PathEscape(endpointID) + "/tunnel"
	return u.String(), nil
}

// Dialer dials with the CURRENT server URL and bearer token (read per attempt,
// so a re-login is picked up). The token is never logged.
func Dialer(server func() (base, token string)) DialFunc {
	return func(ctx context.Context, id string) (*websocket.Conn, *http.Response, error) {
		base, token := server()
		if token == "" {
			return nil, &http.Response{StatusCode: http.StatusUnauthorized}, errors.New("not logged in")
		}
		u, err := URL(base, id)
		if err != nil {
			return nil, nil, err
		}
		dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		h := http.Header{}
		h.Set("Authorization", "Bearer "+token)
		slog.Info("tunnel: dialing", "endpoint", id, "url", u) // the URL carries no secret
		return websocket.Dial(dctx, u, &websocket.DialOptions{HTTPHeader: h})
	}
}
