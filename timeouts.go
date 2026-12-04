package main

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"ghostman/internal/api"
	"ghostman/internal/session"
)

// Request timeout is a cascading setting: requests and folders store
// inherit | global | custom (+ timeout_ms) on the SERVER (shared with the team);
// the global default is local to this machine (Settings, request_timeout_seconds).
// The UI resolves the effective value (settingsResolver.resolveTimeout) and
// passes it, with where it came from, to SendRequest / the code generator.

const (
	settingRequestTimeout = "request_timeout_seconds"
	// The global default's range and default, in seconds (the server's range for
	// node values is the same: 1 s to 10 min).
	TimeoutMinSeconds     = 1
	TimeoutMaxSeconds     = 600
	TimeoutDefaultSeconds = 30
)

func invalidTimeout(msg string) *session.Problem {
	return &session.Problem{Kind: session.KindInvalid, Message: msg}
}

func validTimeoutSeconds(s int) bool { return s >= TimeoutMinSeconds && s <= TimeoutMaxSeconds }

// GetRequestTimeoutDefault is the global default in seconds (30 unless set). Local.
func (a *App) GetRequestTimeoutDefault() int {
	if a.store == nil {
		return TimeoutDefaultSeconds
	}
	v, ok := a.setting(settingRequestTimeout)
	if !ok {
		return TimeoutDefaultSeconds
	}
	s, err := strconv.Atoi(v)
	if err != nil || !validTimeoutSeconds(s) {
		return TimeoutDefaultSeconds
	}
	return s
}

// SetRequestTimeoutDefault saves the global default (1–600 seconds). Local.
func (a *App) SetRequestTimeoutDefault(seconds int) EmptyResult {
	if !validTimeoutSeconds(seconds) {
		return EmptyResult{Error: invalidTimeout(fmt.Sprintf("the timeout must be a whole number of seconds from %d to %d", TimeoutMinSeconds, TimeoutMaxSeconds))}
	}
	return a.putSetting(settingRequestTimeout, strconv.Itoa(seconds))
}

// nodeTimeoutFrom validates a mode + ms pair from the UI (ms only with custom).
func nodeTimeoutFrom(mode string, ms int64) (api.NodeTimeout, *session.Problem) {
	if !api.ValidTimeoutMode(mode) {
		return api.NodeTimeout{}, invalidTimeout("timeout mode must be inherit, global or custom")
	}
	if mode != api.TimeoutModeCustom {
		return api.NodeTimeout{Mode: mode}, nil
	}
	t := api.NodeTimeout{Mode: mode, TimeoutMs: &ms}
	if !api.ValidNodeTimeout(t) {
		return api.NodeTimeout{}, invalidTimeout(fmt.Sprintf("a custom timeout must be %d to %d seconds", TimeoutMinSeconds, TimeoutMaxSeconds))
	}
	return t, nil
}

// SetRequestTimeout sets a request's cascading timeout (Settings tab) on the server.
func (a *App) SetRequestTimeout(id, mode string, ms int64) RequestResult {
	t, p := nodeTimeoutFrom(mode, ms)
	if p != nil {
		return RequestResult{Error: p}
	}
	v, p := call(a, func(ctx context.Context, c *api.APIClient) (api.Request, error) {
		return c.SetRequestTimeout(ctx, id, t)
	})
	return RequestResult{Data: ptr(v, p), Error: p}
}

// sendTimeout is a send's overall deadline from the UI's resolution; a value
// outside the range (an old UI, a bug) falls back to the engine's own.
func sendTimeout(ms int64) time.Duration {
	if ms < api.TimeoutMinMs || ms > api.TimeoutMaxMs {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}

// codegenTimeout: the resolved timeout for a snippet, else the engine's default.
func (a *App) codegenTimeout(opts SendOptions) time.Duration {
	if d := sendTimeout(opts.TimeoutMs); d > 0 {
		return d
	}
	return a.engine.Timeout()
}
