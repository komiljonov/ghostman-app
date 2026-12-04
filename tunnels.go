package main

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"ghostman/internal/api"
	"ghostman/internal/engine"
	"ghostman/internal/session"
	"ghostman/internal/store"
	"ghostman/internal/tunnel"
)

// Tunnels (UI name; the API still says webhooks): live forwarding of an
// endpoint's captures to a local server. The MODE is synced (server); the target,
// append-path, fallback-on-failure and PAUSED are local to this machine
// (SQLite webhook_tunnel) — pause is temporary and per machine by design.
//
// Which tunnels run (syncTunnels): every local row with a target and not paused
// whose endpoint the server says is live — all at once, independent of the UI
// and of the current project. Re-synced at startup / login, every minute (a
// teammate may switch a tunnel to live), and after every change made here.

// Events to the UI.
const (
	TunnelStateEvent  = "tunnel:state"  // one tunnel.State
	TunnelStatesEvent = "tunnel:states" // []tunnel.State, after every sync
)

// newTunnelEngine sends the local requests: the engine's traced path with the
// local timeout (inside the server's 15 s deadline).
func newTunnelEngine() *engine.Engine { return engine.New(tunnel.LocalTimeout) }

// TunnelResyncEvery: how often the running set is re-checked against the server.
const TunnelResyncEvery = time.Minute

// TunnelConfig is one endpoint's local tunnel config.
type TunnelConfig struct {
	EndpointID             string `json:"endpoint_id"`
	TargetURL              string `json:"target_url"`
	AppendPath             bool   `json:"append_path"`
	FallbackOnLocalFailure bool   `json:"fallback_on_local_failure"`
	Paused                 bool   `json:"paused"`
}

type tunnelRuntime struct {
	mgr    *tunnel.Manager
	syncMu sync.Mutex
	slugs  map[string]string // endpoint id → slug (last seen; a failed lookup keeps a running tunnel)
	known  bool              // some tunnel state was published (an empty sync is then published too)
	stop   context.CancelFunc
}

func (a *App) initTunnels() {
	a.tunnels = &tunnelRuntime{slugs: map[string]string{}}
	a.tunnels.mgr = tunnel.NewManager(newTunnelEngine(), tunnel.Dialer(a.tunnelServer), func(s tunnel.State) {
		a.emit(a.ctx, TunnelStateEvent, s)
	})
}

// tunnelServer is the current server URL and token (read per dial).
func (a *App) tunnelServer() (string, string) {
	a.clientMu.Lock()
	c := a.client
	a.clientMu.Unlock()
	if c == nil || a.session == nil || !a.session.IsLoggedIn() {
		return "", ""
	}
	return c.BaseURL(), c.Token()
}

// startTunnels runs the wake detector and the periodic re-sync (startup).
func (a *App) startTunnels(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	a.tunnels.stop = cancel
	a.tunnels.mgr.WatchWake()
	go func() {
		a.syncTunnels(ctx)
		t := time.NewTicker(TunnelResyncEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				a.syncTunnels(ctx)
			}
		}
	}()
}

func (a *App) stopTunnels() {
	if a.tunnels == nil {
		return
	}
	if a.tunnels.stop != nil {
		a.tunnels.stop()
	}
	a.tunnels.mgr.Close()
}

func tunnelConfigOf(r store.WebhookTunnel) TunnelConfig {
	return TunnelConfig{EndpointID: r.EndpointID, TargetURL: r.TargetUrl, AppendPath: r.AppendPath != 0,
		FallbackOnLocalFailure: r.FallbackOnLocalFailure != 0, Paused: r.Paused != 0}
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// syncTunnels makes the running tunnels match the local configs + the server's
// modes. Not logged in → none.
func (a *App) syncTunnels(ctx context.Context) {
	if a.tunnels == nil || a.store == nil {
		return
	}
	rt := a.tunnels
	rt.syncMu.Lock()
	defer rt.syncMu.Unlock()
	a.clientMu.Lock()
	c := a.client
	a.clientMu.Unlock()
	if c == nil || a.session == nil || !a.session.IsLoggedIn() {
		rt.mgr.StopAll()
		a.publishTunnelStates()
		return
	}
	rows, err := a.store.ListWebhookTunnels(ctx)
	if err != nil {
		slog.Error("tunnels: read local configs", "err", err)
		return
	}
	running := map[string]bool{}
	for _, s := range rt.mgr.States() {
		running[s.EndpointID] = true
	}
	var desired []tunnel.Desired
	for _, r := range rows {
		cfg := tunnelConfigOf(r)
		if cfg.TargetURL == "" || cfg.Paused {
			continue
		}
		w, err := c.GetWebhook(ctx, r.EndpointID)
		switch {
		case err == nil:
			rt.slugs[r.EndpointID] = w.Slug
			if w.Mode != api.ModeLive {
				continue
			}
		case api.IsNotFound(err) || api.IsUnauthorized(err):
			continue // gone, or no access: nothing to connect
		default:
			// Transient: keep a running tunnel as it is.
			if slug, ok := rt.slugs[r.EndpointID]; !ok || !running[r.EndpointID] {
				continue
			} else {
				w.Slug = slug
			}
		}
		desired = append(desired, tunnel.Desired{EndpointID: r.EndpointID, Slug: w.Slug, Config: tunnel.Config{
			Target: cfg.TargetURL, AppendPath: cfg.AppendPath, FallbackOnLocalFailure: cfg.FallbackOnLocalFailure}})
	}
	rt.mgr.Ensure(desired)
	a.publishTunnelStates()
}

func (a *App) publishTunnelStates() {
	states := a.tunnels.mgr.States()
	if len(states) == 0 && !a.tunnels.known {
		return
	}
	a.tunnels.known = len(states) > 0
	a.emit(a.ctx, TunnelStatesEvent, states)
}

// resyncSoon re-syncs in the background (after a change made here).
func (a *App) resyncSoon() { go a.syncTunnels(context.WithoutCancel(a.ctx)) }

// ---- bound methods ----

// TunnelConfigsResult: every local tunnel config, by endpoint id.
type TunnelConfigsResult struct {
	Data  map[string]TunnelConfig `json:"data"`
	Error *session.Problem        `json:"error,omitempty"`
}

// ListTunnelConfigs returns this machine's tunnel configs (endpoints without a
// row have none: no target, not paused).
func (a *App) ListTunnelConfigs() TunnelConfigsResult {
	out := map[string]TunnelConfig{}
	if a.store == nil {
		return TunnelConfigsResult{Data: out, Error: problemNotLoggedIn}
	}
	rows, err := a.store.ListWebhookTunnels(a.ctx)
	if err != nil {
		return TunnelConfigsResult{Data: out, Error: &session.Problem{Kind: session.KindInternal, Message: "could not read the tunnel settings"}}
	}
	for _, r := range rows {
		out[r.EndpointID] = tunnelConfigOf(r)
	}
	return TunnelConfigsResult{Data: out}
}

func (a *App) tunnelRow(ctx context.Context, id string) (store.WebhookTunnel, error) {
	r, err := a.store.GetWebhookTunnel(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return store.WebhookTunnel{EndpointID: id, AppendPath: 1}, nil // defaults
	}
	return r, err
}

func (a *App) putTunnelRow(ctx context.Context, r store.WebhookTunnel) *session.Problem {
	if err := a.store.UpsertWebhookTunnel(ctx, store.UpsertWebhookTunnelParams(r)); err != nil {
		slog.Error("tunnels: save local config", "endpoint", r.EndpointID, "err", err)
		return &session.Problem{Kind: session.KindInternal, Message: "could not save the tunnel settings"}
	}
	a.resyncSoon()
	return nil
}

// SetTunnelTarget saves the local target ("" clears it), append-path and
// fallback-on-local-failure; the pause state is kept.
func (a *App) SetTunnelTarget(endpointID, targetURL string, appendPath, fallbackOnLocalFailure bool) EmptyResult {
	if a.store == nil {
		return EmptyResult{Error: problemNotLoggedIn}
	}
	target := strings.TrimSpace(targetURL)
	if target != "" {
		var err error
		if target, err = tunnel.ValidateTarget(target); err != nil {
			return EmptyResult{Error: &session.Problem{Kind: session.KindInvalid, Message: err.Error()}}
		}
	}
	r, err := a.tunnelRow(a.ctx, endpointID)
	if err != nil {
		return EmptyResult{Error: &session.Problem{Kind: session.KindInternal, Message: "could not read the tunnel settings"}}
	}
	r.TargetUrl, r.AppendPath, r.FallbackOnLocalFailure = target, b2i(appendPath), b2i(fallbackOnLocalFailure)
	return EmptyResult{Error: a.putTunnelRow(a.ctx, r)}
}

// SetTunnelPaused pauses (closes the tunnel, no reconnects; the server answers
// with the fallback response) or resumes one endpoint on THIS machine. The mode
// stays live; teammates see nothing.
func (a *App) SetTunnelPaused(endpointID string, paused bool) EmptyResult {
	if a.store == nil {
		return EmptyResult{Error: problemNotLoggedIn}
	}
	r, err := a.tunnelRow(a.ctx, endpointID)
	if err != nil {
		return EmptyResult{Error: &session.Problem{Kind: session.KindInternal, Message: "could not read the tunnel settings"}}
	}
	r.Paused = b2i(paused)
	return EmptyResult{Error: a.putTunnelRow(a.ctx, r)}
}

// SetProjectTunnelsPaused pauses / resumes every tunnel of a project that has a
// local config ("Pause all tunnels" / "Resume all").
func (a *App) SetProjectTunnelsPaused(projectID string, paused bool) EmptyResult {
	hooks, p := call(a, func(ctx context.Context, c *api.APIClient) ([]api.Webhook, error) {
		return c.ListWebhooks(ctx, projectID)
	})
	if p != nil {
		return EmptyResult{Error: p}
	}
	for _, w := range hooks {
		r, err := a.store.GetWebhookTunnel(a.ctx, w.ID)
		if err != nil {
			continue // no local config: no tunnel to pause
		}
		r.Paused = b2i(paused)
		if err := a.store.UpsertWebhookTunnel(a.ctx, store.UpsertWebhookTunnelParams(r)); err != nil {
			return EmptyResult{Error: &session.Problem{Kind: session.KindInternal, Message: "could not save the tunnel settings"}}
		}
	}
	a.resyncSoon()
	return EmptyResult{}
}

// SetWebhookMode switches an endpoint between "static" and "live" (synced: the
// server closes a live tunnel when it becomes static), then re-syncs.
func (a *App) SetWebhookMode(endpointID, mode string) WebhookResult {
	if mode != api.ModeStatic && mode != api.ModeLive {
		return WebhookResult{Error: &session.Problem{Kind: session.KindInvalid, Message: `mode must be "static" or "live"`}}
	}
	v, p := call(a, func(ctx context.Context, c *api.APIClient) (api.WebhookDetail, error) {
		return c.UpdateWebhook(ctx, endpointID, api.WebhookPatch{Mode: &mode})
	})
	if p == nil {
		a.resyncSoon()
	}
	return WebhookResult{Data: ptr(v, p), Error: p}
}

// TunnelStates returns the running tunnels' states (others: not connected).
func (a *App) TunnelStates() []tunnel.State {
	if a.tunnels == nil {
		return []tunnel.State{}
	}
	return a.tunnels.mgr.States()
}

// ReconnectTunnel reconnects one tunnel now (e.g. after another app took it).
func (a *App) ReconnectTunnel(endpointID string) {
	if a.tunnels != nil {
		a.tunnels.mgr.Reconnect(endpointID)
	}
}

// ResyncTunnels re-checks which tunnels should run (the UI calls it after the
// tunnel list was re-fetched: a teammate may have switched a mode).
func (a *App) ResyncTunnels() { a.resyncSoon() }
