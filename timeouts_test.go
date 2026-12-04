package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"ghostman/internal/api"
)

// The global default: 30 unless set, 1–600 whole seconds, kept in settings.
func TestRequestTimeoutDefault(t *testing.T) {
	a := newTestApp(t, false, nil)
	if got := a.GetRequestTimeoutDefault(); got != 30 {
		t.Fatalf("default = %d", got)
	}
	for _, bad := range []int{0, -5, 601, 100000} {
		if r := a.SetRequestTimeoutDefault(bad); r.Error == nil {
			t.Errorf("%d accepted", bad)
		}
	}
	for _, ok := range []int{1, 3, 600} {
		if r := a.SetRequestTimeoutDefault(ok); r.Error != nil || a.GetRequestTimeoutDefault() != ok {
			t.Errorf("%d: %v / %d", ok, r.Error, a.GetRequestTimeoutDefault())
		}
	}
	// A corrupt stored value reads as the default, never as 0 (= no timeout).
	_ = a.putSetting(settingRequestTimeout, "abc")
	if got := a.GetRequestTimeoutDefault(); got != 30 {
		t.Fatalf("corrupt value = %d", got)
	}
}

// Request: one PATCH with the timeout object; ms only with custom; range checked first.
func TestSetRequestTimeout(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	a := newTestApp(t, true, map[string]http.HandlerFunc{
		"PATCH /api/v1/requests/{id}": func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			bodies = append(bodies, string(b))
			mu.Unlock()
			_, _ = w.Write([]byte(`{"id":"r1","project_id":"p1","name":"R","method":"GET","url":"u","timeout":{"mode":"custom","timeout_ms":5000}}`))
		},
	})
	r := a.SetRequestTimeout("r1", "custom", 5000)
	if r.Error != nil || r.Data.Timeout.Mode != "custom" || *r.Data.Timeout.TimeoutMs != 5000 {
		t.Fatalf("custom: %+v", r)
	}
	if r := a.SetRequestTimeout("r1", "global", 7000); r.Error != nil {
		t.Fatal(r.Error.Message)
	}
	if strings.Join(bodies, " | ") != `{"timeout":{"mode":"custom","timeout_ms":5000}} | {"timeout":{"mode":"global"}}` {
		t.Fatalf("bodies = %v", bodies)
	}
	for _, c := range []struct {
		mode string
		ms   int64
	}{{"custom", 999}, {"custom", 600001}, {"custom", 0}, {"sometimes", 5000}} {
		if r := a.SetRequestTimeout("r1", c.mode, c.ms); r.Error == nil {
			t.Errorf("%s %d accepted", c.mode, c.ms)
		}
	}
	if len(bodies) != 2 {
		t.Fatalf("an invalid value must not reach the server: %v", bodies)
	}
}

// Folder: the timeout rides the modal's ONE patch, only when changed.
func TestSaveFolderSettingsTimeout(t *testing.T) {
	var bodies []string
	a := newTestApp(t, true, map[string]http.HandlerFunc{
		"PATCH /api/v1/folders/{id}": func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			bodies = append(bodies, string(b))
			_, _ = w.Write([]byte(`{"id":"f1","project_id":"p1","parent_id":null,"name":"slow","sort_order":0,"created_at":"x"}`))
		},
	})
	ms := int64(60000)
	saved := FolderSettingsInput{FollowRedirects: "inherit", Auth: api.Auth{Type: api.AuthInherit}, Timeout: api.NodeTimeout{Mode: "inherit"}}
	if r := a.SaveFolderSettings("f1", saved, saved); r.Error != nil || len(bodies) != 0 {
		t.Fatalf("unchanged: %+v %v", r.Error, bodies)
	}
	next := saved
	next.Timeout = api.NodeTimeout{Mode: "custom", TimeoutMs: &ms}
	if r := a.SaveFolderSettings("f1", saved, next); r.Error != nil {
		t.Fatal(r.Error.Message)
	}
	var got map[string]any
	_ = json.Unmarshal([]byte(bodies[0]), &got)
	if toJSON(t, got) != `{"timeout":{"mode":"custom","timeout_ms":60000}}` {
		t.Fatalf("patch = %s", bodies[0])
	}
	// Same value again (a fresh pointer): nothing to send.
	ms2 := int64(60000)
	again := next
	again.Timeout.TimeoutMs = &ms2
	if r := a.SaveFolderSettings("f1", next, again); r.Error != nil || len(bodies) != 1 {
		t.Fatalf("same value: %v", bodies)
	}
	tooLong := int64(700000)
	bad := saved
	bad.Timeout = api.NodeTimeout{Mode: "custom", TimeoutMs: &tooLong}
	if r := a.SaveFolderSettings("f1", saved, bad); r.Error == nil || len(bodies) != 1 {
		t.Fatalf("out of range must be refused before the server: %v", r.Error)
	}
}

// The code generator uses the resolved timeout, not the engine constant.
func TestGenerateCodeUsesResolvedTimeout(t *testing.T) {
	a := codegenApp(t)
	draft, opts := fullDraft()
	opts.TimeoutMs, opts.TimeoutSource = 5000, "set on folder 'slow'"
	r := a.GenerateCode("p1", "r1", draft, opts, CodegenOptions{Target: "curl", Resolved: true})
	if r.Error != nil || !strings.Contains(r.Data.Snippet, "--max-time 5") || strings.Contains(r.Data.Snippet, "--max-time 30") {
		t.Fatalf("snippet:\n%s", r.Data.Snippet)
	}
	opts.TimeoutMs = 0 // no resolution passed (older UI): the engine default
	if r := a.GenerateCode("p1", "r1", draft, opts, CodegenOptions{Target: "curl", Resolved: true}); !strings.Contains(r.Data.Snippet, "--max-time 30") {
		t.Fatalf("fallback snippet:\n%s", r.Data.Snippet)
	}
}

// SendRequest hands the resolved timeout and its source to the engine: a stalling
// target fails at about the limit, the message names where it came from, and
// history records it.
func TestSendRequestHonoursResolvedTimeout(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(5 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer target.Close()
	a := authEnvApp(t, target.URL, nil)
	draft := api.RequestDraft{Method: "GET", URL: "{{BASE_URL}}/slow", Body: api.RequestBody{Type: api.BodyNone}}

	start := time.Now()
	res := a.SendRequest("p1", "r1", draft, SendOptions{TimeoutMs: 1000, TimeoutSource: "set on this request"})
	took := time.Since(start)
	if res.Error == nil || res.Error.Message != "request timed out after 1s (set on this request)" {
		t.Fatalf("error = %+v", res.Error)
	}
	if took < 900*time.Millisecond || took > 3*time.Second {
		t.Fatalf("took %s, want about 1s", took)
	}
	if e := a.GetHistoryEntry(historyRows(t, a)[0].ID).Data; !strings.Contains(e.Summary.Error, "after 1s (set on this request)") {
		t.Fatalf("history error = %q", e.Summary.Error)
	}
}
