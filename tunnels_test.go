package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"

	"ghostman/internal/api"
	"ghostman/internal/engine"
)

// A fake server for tunnel glue: endpoints with modes; PATCH records the body.
type tunnelFake struct {
	mu      sync.Mutex
	modes   map[string]string
	patches []string
}

func tunnelApp(t *testing.T, f *tunnelFake) *App {
	t.Helper()
	a := newTestApp(t, true, map[string]http.HandlerFunc{
		"GET /api/v1/webhooks/{id}": func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			mode, ok := f.modes[r.PathValue("id")]
			f.mu.Unlock()
			if !ok {
				writeEnvelope(w, 404, "not_found", "webhook not found")
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": r.PathValue("id"), "slug": "s-" + r.PathValue("id"), "mode": mode})
		},
		"PATCH /api/v1/webhooks/{id}": func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			var in map[string]string
			_ = json.Unmarshal(b, &in)
			f.mu.Lock()
			f.patches = append(f.patches, string(b))
			f.modes[r.PathValue("id")] = in["mode"]
			f.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"id": r.PathValue("id"), "mode": in["mode"]})
		},
		"GET /api/v1/projects/{project_id}/webhooks": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`[{"id":"w1","mode":"live"},{"id":"w2","mode":"live"},{"id":"w3","mode":"static"}]`))
		},
	})
	a.emit = func(context.Context, string, ...any) {}
	t.Cleanup(a.stopTunnels)
	return a
}

func running(a *App) []string {
	var ids []string
	for _, s := range a.TunnelStates() {
		ids = append(ids, s.EndpointID)
	}
	sort.Strings(ids)
	return ids
}

// Which tunnels run: a target, not paused, and live on the server.
func TestTunnelSyncDecision(t *testing.T) {
	f := &tunnelFake{modes: map[string]string{"live": "live", "static": "static", "paused": "live", "notarget": "live"}}
	a := tunnelApp(t, f)
	for id, target := range map[string]string{"live": "http://localhost:8787", "static": "http://localhost:8788", "paused": "http://localhost:8789", "gone": "http://localhost:1"} {
		if r := a.SetTunnelTarget(id, target, true, false); r.Error != nil {
			t.Fatal(r.Error.Message)
		}
	}
	if r := a.SetTunnelPaused("paused", true); r.Error != nil {
		t.Fatal(r.Error.Message)
	}
	a.SetTunnelPaused("notarget", false) // a row without a target
	a.syncTunnels(context.Background())
	if got := strings.Join(running(a), ","); got != "live" {
		t.Fatalf("running = %q, want only the live, non-paused one with a target", got)
	}
	// Switching the static one to live (PATCH mode) brings it up after the re-sync.
	if r := a.SetWebhookMode("static", "live"); r.Error != nil || f.patches[0] != `{"mode":"live"}` {
		t.Fatalf("mode switch: %v %q", r.Error, f.patches)
	}
	a.syncTunnels(context.Background())
	if got := strings.Join(running(a), ","); got != "live,static" {
		t.Fatalf("after switching to live: %q", got)
	}
	if r := a.SetWebhookMode("live", "bogus"); r.Error == nil {
		t.Fatal("an unknown mode is refused")
	}
	// Logged out: nothing runs.
	if st := a.Logout(); st.State != "logged_out" {
		t.Fatalf("logout state %q", st.State)
	}
	a.syncTunnels(context.Background())
	if got := running(a); len(got) != 0 {
		t.Fatalf("logged out: %v", got)
	}
}

func TestTunnelTargetValidation(t *testing.T) {
	a := tunnelApp(t, &tunnelFake{modes: map[string]string{}})
	for _, bad := range []string{"localhost:8787", "ftp://x", "http://"} {
		if r := a.SetTunnelTarget("e", bad, true, false); r.Error == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if r := a.SetTunnelTarget("e", " http://127.0.0.1:8787/api ", false, true); r.Error != nil {
		t.Fatal(r.Error.Message)
	}
	cfg := a.ListTunnelConfigs().Data["e"]
	if cfg.TargetURL != "http://127.0.0.1:8787/api" || cfg.AppendPath || !cfg.FallbackOnLocalFailure || cfg.Paused {
		t.Fatalf("cfg = %+v", cfg)
	}
	// Clearing the target keeps the row (and its pause state).
	a.SetTunnelPaused("e", true)
	a.SetTunnelTarget("e", "", true, false)
	if cfg = a.ListTunnelConfigs().Data["e"]; cfg.TargetURL != "" || !cfg.Paused {
		t.Fatalf("cleared: %+v", cfg)
	}
}

// Pause is local and survives a restart (a new App on the same database).
func TestTunnelPausePersistsAndPauseAll(t *testing.T) {
	a := tunnelApp(t, &tunnelFake{modes: map[string]string{}})
	for _, id := range []string{"w1", "w2", "w3", "other"} {
		a.SetTunnelTarget(id, "http://localhost:8787", true, false)
	}
	if r := a.SetProjectTunnelsPaused("p1", true); r.Error != nil {
		t.Fatal(r.Error.Message)
	}
	cfgs := a.ListTunnelConfigs().Data
	if !cfgs["w1"].Paused || !cfgs["w2"].Paused || !cfgs["w3"].Paused || cfgs["other"].Paused {
		t.Fatalf("pause all (project p1 only): %+v", cfgs)
	}
	a.SetProjectTunnelsPaused("p1", false)
	a.SetTunnelPaused("w2", true)

	// "Restart": a second App opens the same database file.
	db := os.Getenv("GHOSTMAN_DB")
	_ = a.store.Close()
	b := NewApp(engine.New(engine.DefaultTimeout), "http://127.0.0.1:1")
	if err := b.init(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer b.store.Close()
	defer b.stopTunnels()
	if os.Getenv("GHOSTMAN_DB") != db {
		t.Fatal("same database expected")
	}
	cfgs = b.ListTunnelConfigs().Data
	if cfgs["w1"].Paused || !cfgs["w2"].Paused {
		t.Fatalf("after restart: %+v", cfgs)
	}
}

func TestCaptureDetailResponseAndTimings(t *testing.T) {
	ms := func(v float64) *float64 { return &v }
	status := int32(201)
	tunneled := api.Capture{
		CaptureSummary: api.CaptureSummary{ID: 1, RespondedVia: api.RespondedTunnel, RespStatus: &status},
		RespHeaders:    []api.CapturedHeader{{Key: "Content-Type", Value: "application/json"}},
		RespBody:       []byte(`{"ok":true}`), RespBodySize: 11,
		CaptureTimings: &api.CaptureTimings{TotalMs: ms(62), BodyReadMs: ms(0.4), TunnelMs: ms(55), RespondMs: ms(1),
			App: &api.AppTimings{AppMs: ms(45), WaitMs: ms(41), Reused: true}},
	}
	d := captureDetail(tunneled)
	if d.Response == nil || d.Response.Status != 201 || !d.Response.Formatted || !strings.Contains(d.Response.Body, `"ok": true`) {
		t.Fatalf("response: %+v", d.Response)
	}
	if d.Timings == nil || *d.Timings.App.WaitMs != 41 || d.Timings.App.ConnectMs != nil || !d.Timings.App.Reused {
		t.Fatalf("timings: %+v", d.Timings)
	}
	old := api.Capture{CaptureSummary: api.CaptureSummary{ID: 2}}
	if d := captureDetail(old); d.Response != nil || d.Timings != nil {
		t.Fatalf("old capture: %+v %+v", d.Response, d.Timings)
	}
	// The wire shape (capture_timings with the app's object) decodes into it.
	var c api.Capture
	raw := `{"id":3,"responded_via":"tunnel","resp_status":200,"resp_headers":[],"capture_timings":{"total_ms":62.5,"body_read_ms":0.1,"tunnel_ms":50,"respond_ms":0.3,"app":{"app_ms":44,"connect_ms":null,"wait_ms":41,"download_ms":0.2,"reused":true}}}`
	if err := json.Unmarshal([]byte(raw), &c); err != nil || *c.CaptureTimings.TotalMs != 62.5 || *c.CaptureTimings.App.WaitMs != 41 || !c.ResponseRecorded() {
		t.Fatalf("decode: %v %+v", err, c.CaptureTimings)
	}
}
