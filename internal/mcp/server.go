// Package mcp hosts the app's local MCP server (agent access): code agents
// (Claude Code & co.) call tools over the Streamable HTTP transport at
// http://127.0.0.1:<port>/mcp. The tools themselves live in package main
// (agent_tools.go) — they call the same functions as the bound methods; this
// package owns the transport and its security:
//
//   - the listener binds 127.0.0.1 ONLY (never 0.0.0.0, not configurable);
//   - a request whose Host is not 127.0.0.1:<port> / localhost:<port>, or that
//     carries an Origin that is not a localhost one, is refused (403) — the
//     DNS-rebinding guard (a web page in the user's browser must never reach it);
//   - every request needs "Authorization: Bearer <token>" (constant-time
//     compare) — 401 otherwise. The token is never logged.
package mcp

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Port bounds and the default.
const (
	DefaultPort = 7411
	MinPort     = 1024
	MaxPort     = 65535
	Path        = "/mcp"
)

// ValidPort reports whether p may be used.
func ValidPort(p int) bool { return p >= MinPort && p <= MaxPort }

// NewToken is 32 random bytes, hex.
func NewToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Status is what Settings shows.
type Status struct {
	Running bool   `json:"running"`
	Port    int    `json:"port"`
	Error   string `json:"error,omitempty"` // why it is not running (port in use, ...)
}

// Runtime runs at most one server; Start replaces a running one.
type Runtime struct {
	name, version string
	register      func(*sdk.Server) // adds the tools

	mu     sync.Mutex
	srv    *http.Server
	ln     net.Listener
	status Status
}

// New creates a stopped runtime; register adds the tools to every server it starts.
func New(name, version string, register func(*sdk.Server)) *Runtime {
	return &Runtime{name: name, version: version, register: register}
}

// Status returns the current state.
func (r *Runtime) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status
}

// Start (re)starts the server on 127.0.0.1:port with token. A port that is in
// use leaves it stopped with the error in Status (no fallback port).
func (r *Runtime) Start(port int, token string) Status {
	r.Stop()
	r.mu.Lock()
	defer r.mu.Unlock()
	if !ValidPort(port) {
		r.status = Status{Port: port, Error: fmt.Sprintf("the port must be between %d and %d", MinPort, MaxPort)}
		return r.status
	}
	if token == "" {
		r.status = Status{Port: port, Error: "no access token"}
		return r.status
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		r.status = Status{Port: port, Error: listenError(port, err)}
		slog.Warn("agent access: cannot listen", "port", port, "err", err)
		return r.status
	}
	r.ln = ln
	r.srv = &http.Server{Handler: Handler(port, token, r.newServer), ReadHeaderTimeout: 10 * time.Second}
	srv := r.srv
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("agent access: server stopped", "err", err)
		}
	}()
	r.status = Status{Running: true, Port: port}
	slog.Info("agent access: listening", "addr", ln.Addr().String())
	return r.status
}

func listenError(port int, err error) string {
	if strings.Contains(strings.ToLower(err.Error()), "address already in use") ||
		strings.Contains(strings.ToLower(err.Error()), "only one usage of each socket address") {
		return fmt.Sprintf("port %d is already in use — choose another port", port)
	}
	return fmt.Sprintf("could not listen on 127.0.0.1:%d: %v", port, err)
}

// Stop shuts the server down (open sessions end); a stopped runtime stays stopped.
func (r *Runtime) Stop() {
	r.mu.Lock()
	srv, ln := r.srv, r.ln
	port := r.status.Port
	r.srv, r.ln = nil, nil
	r.status = Status{Port: port}
	r.mu.Unlock()
	if srv == nil {
		return
	}
	// Closed here too: Serve may not have started yet, and then it would only
	// close the listener once it does — the port must be free when Stop returns.
	_ = ln.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		_ = srv.Close() // streaming sessions don't end by themselves
	}
}

func (r *Runtime) newServer() *sdk.Server {
	s := sdk.NewServer(&sdk.Implementation{Name: r.name, Version: r.version}, &sdk.ServerOptions{
		Instructions: "Ghostman API client: the tools act on the project currently open in the app (see list_projects / open_project). " +
			"Changes are saved to the team's server at once; deletes are immediate. Ask the user before deleting anything.",
	})
	r.register(s)
	return s
}

// Handler is the guarded MCP endpoint (exported for tests).
func Handler(port int, token string, newServer func() *sdk.Server) http.Handler {
	srv := newServer()
	mcpHandler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv }, nil)
	allowedHosts := map[string]bool{
		"127.0.0.1:" + strconv.Itoa(port): true,
		"localhost:" + strconv.Itoa(port): true,
	}
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !allowedHosts[strings.ToLower(req.Host)] {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if o := req.Header.Get("Origin"); o != "" && !localOrigin(o) {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		got := []byte(req.Header.Get("Authorization"))
		if subtle.ConstantTimeCompare(got, want) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="ghostman"`)
			http.Error(w, "missing or wrong access token", http.StatusUnauthorized)
			return
		}
		if req.URL.Path != Path {
			http.NotFound(w, req)
			return
		}
		mcpHandler.ServeHTTP(w, req)
	})
}

// localOrigin: an Origin whose host is localhost / 127.0.0.1 / ::1 (any port, http or https).
func localOrigin(o string) bool {
	u, err := url.Parse(o)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}
