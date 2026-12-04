package mcp

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type echoIn struct {
	Text string `json:"text" jsonschema:"what to echo"`
}

func register(s *sdk.Server) {
	Add(s, "echo", "Echoes text.", func(_ context.Context, in echoIn) (any, error) {
		if in.Text == "fail" {
			return nil, Fail("asked to fail")
		}
		if in.Text == "panic" {
			panic("boom")
		}
		return map[string]string{"text": in.Text}, nil
	})
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return p
}

const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func post(t *testing.T, port int, host, origin, auth string) int {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:"+strconv.Itoa(port)+Path, strings.NewReader(body))
	if host != "" {
		req.Host = host
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func TestGuardAndAuth(t *testing.T) {
	port := freePort(t)
	rt := New("ghostman", "test", register)
	if st := rt.Start(port, token); !st.Running {
		t.Fatalf("not running: %+v", st)
	}
	defer rt.Stop()
	p := strconv.Itoa(port)
	ok := "Bearer " + token
	cases := []struct {
		name               string
		host, origin, auth string
		want               int
	}{
		{"valid", "", "", ok, http.StatusOK},
		{"localhost host", "localhost:" + p, "", ok, http.StatusOK},
		{"local origin", "", "http://localhost:5173", ok, http.StatusOK},
		{"missing token", "", "", "", http.StatusUnauthorized},
		{"wrong token", "", "", "Bearer nope", http.StatusUnauthorized},
		{"token without Bearer", "", "", token, http.StatusUnauthorized},
		{"rebinding host", "evil.example:" + p, "", ok, http.StatusForbidden},
		{"other port in host", "127.0.0.1:1", "", ok, http.StatusForbidden},
		{"foreign origin", "", "https://evil.example", ok, http.StatusForbidden},
		{"null origin", "", "null", ok, http.StatusForbidden},
	}
	for _, c := range cases {
		if got := post(t, port, c.host, c.origin, c.auth); got != c.want {
			t.Errorf("%s: status %d, want %d", c.name, got, c.want)
		}
	}
}

func TestBindsLoopbackOnly(t *testing.T) {
	port := freePort(t)
	rt := New("ghostman", "test", register)
	rt.Start(port, token)
	defer rt.Stop()
	rt.mu.Lock()
	addr := rt.ln.Addr().String()
	rt.mu.Unlock()
	if addr != "127.0.0.1:"+strconv.Itoa(port) {
		t.Fatalf("listening on %s", addr)
	}
}

func TestPortInUseAndStop(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	rt := New("ghostman", "test", register)
	st := rt.Start(port, token)
	if st.Running || !strings.Contains(st.Error, "already in use") {
		t.Fatalf("port in use: %+v", st)
	}
	if st := rt.Start(80, token); st.Running || !strings.Contains(st.Error, "between 1024 and 65535") {
		t.Fatalf("low port: %+v", st)
	}

	// Stopped → nothing listens any more.
	free := freePort(t)
	if st := rt.Start(free, token); !st.Running {
		t.Fatal(st)
	}
	rt.Stop()
	if rt.Status().Running {
		t.Fatal("still running")
	}
	if c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(free)); err == nil {
		_ = c.Close()
		t.Fatal("still listening after Stop")
	}
}

func TestToolErrorsAreResults(t *testing.T) {
	port := freePort(t)
	rt := New("ghostman", "test", register)
	rt.Start(port, token)
	defer rt.Stop()
	ctx := context.Background()
	cs, err := Connect(ctx, "http://127.0.0.1:"+strconv.Itoa(port)+Path, token)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "fail"}})
	if err != nil || !res.IsError || res.Content[0].(*sdk.TextContent).Text != "Asked to fail." {
		t.Fatalf("fail: %v %+v", err, res)
	}
	res, err = cs.CallTool(ctx, &sdk.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "panic"}})
	if err != nil || !res.IsError {
		t.Fatalf("panic: %v %+v", err, res)
	}
	res, err = cs.CallTool(ctx, &sdk.CallToolParams{Name: "echo", Arguments: map[string]any{"text": "hi"}})
	if err != nil || res.IsError || !strings.Contains(res.Content[0].(*sdk.TextContent).Text, `"hi"`) {
		t.Fatalf("ok: %v %+v", err, res)
	}
}
