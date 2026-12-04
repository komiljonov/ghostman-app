package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"ghostman/internal/engine"
	"ghostman/internal/mcp"
	"ghostman/internal/store"
)

// agentWorld: a stateful fake Ghostman server (one team t1, project p1) behind a
// real App, the app's MCP server running, and an SDK client connected to it.
// Every server-bound request is recorded, so tests can prove a secret value or
// proxy password never left this machine.
type agentWorld struct {
	a       *App
	cs      *sdk.ClientSession
	target  *httptest.Server // the API the agent's requests are sent to
	mu      sync.Mutex
	seq     int
	objs    map[string]map[string]map[string]any // kind → id → object
	traffic []string
	events  []AgentChange
	hits    []string // target requests: "METHOD path Authorization"
}

func (w *agentWorld) id(prefix string) string {
	w.seq++
	return prefix + strconv.Itoa(w.seq)
}

func (w *agentWorld) put(kind string, o map[string]any) map[string]any {
	if w.objs[kind] == nil {
		w.objs[kind] = map[string]map[string]any{}
	}
	w.objs[kind][o["id"].(string)] = o
	return o
}

// list returns kind's objects matching (field == value), by sort_order then id.
func (w *agentWorld) list(kind, field, value string) []map[string]any {
	out := []map[string]any{}
	for _, o := range w.objs[kind] {
		if field == "" || fmt.Sprint(o[field]) == value {
			out = append(out, o)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		si, sj := toInt(out[i]["sort_order"]), toInt(out[j]["sort_order"])
		if si != sj {
			return si < sj
		}
		return out[i]["id"].(string) < out[j]["id"].(string)
	})
	return out
}

func toInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case float64:
		return int(n)
	}
	return 0
}

func strOrNil(v any) any {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return nil
}

func inheritSettings(o map[string]any) map[string]any {
	o["follow_redirects"] = "inherit"
	o["auth"] = map[string]any{"type": "inherit"}
	o["proxy"] = map[string]any{"mode": "inherit"}
	o["timeout"] = map[string]any{"mode": "inherit"}
	o["created_at"] = "2026-01-01T00:00:00Z"
	return o
}

func newAgentWorld(t *testing.T) *agentWorld {
	t.Helper()
	w := &agentWorld{objs: map[string]map[string]map[string]any{}}
	w.target = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		w.hits = append(w.hits, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		w.mu.Unlock()
		switch r.URL.Path {
		case "/big":
			rw.Header().Set("Content-Type", "text/plain")
			_, _ = rw.Write([]byte(strings.Repeat("é", 200<<10))) // 400 KB of 2-byte runes
		case "/png":
			rw.Header().Set("Content-Type", "image/png")
			_, _ = rw.Write([]byte("\x89PNG\r\n\x1a\nxxxxxxxx"))
		case "/redirect":
			http.Redirect(rw, r, "/json", http.StatusFound)
		default:
			rw.Header().Set("Content-Type", "application/json")
			_, _ = rw.Write([]byte(`{"ok":true,"auth":"` + r.Header.Get("Authorization") + `"}`))
		}
	}))
	t.Cleanup(w.target.Close)

	w.put("teams", map[string]any{"id": "t1", "name": "Team", "is_owner": true, "members": []any{}, "created_at": "x"})
	w.put("projects", map[string]any{"id": "p1", "team_id": "t1", "name": "Shop", "owner_id": "u1", "sort_order": 0, "created_at": "x"})

	read := func(r *http.Request) map[string]any {
		b, _ := io.ReadAll(r.Body)
		w.traffic = append(w.traffic, r.Method+" "+r.URL.Path+" "+string(b))
		in := map[string]any{}
		_ = json.Unmarshal(b, &in)
		return in
	}
	h := func(f func(rw http.ResponseWriter, r *http.Request, in map[string]any) any) http.HandlerFunc {
		return func(rw http.ResponseWriter, r *http.Request) {
			w.mu.Lock()
			defer w.mu.Unlock()
			out := f(rw, r, read(r))
			if out == nil {
				return
			}
			if out == http.NoBody {
				rw.WriteHeader(http.StatusNoContent)
				return
			}
			_ = json.NewEncoder(rw).Encode(out)
		}
	}
	notFound := func(rw http.ResponseWriter) any {
		writeEnvelope(rw, 404, "not_found", "not found")
		return nil
	}
	patch := func(kind string) http.HandlerFunc {
		return h(func(rw http.ResponseWriter, r *http.Request, in map[string]any) any {
			o, ok := w.objs[kind][r.PathValue("id")]
			if !ok {
				return notFound(rw)
			}
			for k, v := range in {
				if kind == "requests" && k == "body" {
					// the server's wire form: multipart rows arrive as "fields"
					o[k] = v
					continue
				}
				o[k] = v
			}
			return o
		})
	}
	del := func(kind string) http.HandlerFunc {
		return h(func(rw http.ResponseWriter, r *http.Request, _ map[string]any) any {
			if _, ok := w.objs[kind][r.PathValue("id")]; !ok {
				return notFound(rw)
			}
			delete(w.objs[kind], r.PathValue("id"))
			return http.NoBody
		})
	}
	order := func(kind string) http.HandlerFunc {
		return h(func(_ http.ResponseWriter, _ *http.Request, in map[string]any) any {
			for _, v := range in {
				if ids, ok := v.([]any); ok {
					for i, id := range ids {
						if o, ok := w.objs[kind][fmt.Sprint(id)]; ok {
							o["sort_order"] = i
						}
					}
				}
			}
			return http.NoBody
		})
	}
	summary := func(o map[string]any) map[string]any {
		s := map[string]any{}
		for k, v := range o {
			if k != "headers" && k != "query_params" && k != "body" && k != "pre_script" && k != "post_script" {
				s[k] = v
			}
		}
		return s
	}

	routes := map[string]http.HandlerFunc{
		"GET /api/v1/teams": h(func(http.ResponseWriter, *http.Request, map[string]any) any { return w.list("teams", "", "") }),
		"GET /api/v1/teams/{id}/projects": h(func(_ http.ResponseWriter, r *http.Request, _ map[string]any) any {
			return w.list("projects", "team_id", r.PathValue("id"))
		}),
		// folders
		"GET /api/v1/projects/{id}/folders": h(func(_ http.ResponseWriter, r *http.Request, _ map[string]any) any {
			return w.list("folders", "project_id", r.PathValue("id"))
		}),
		"POST /api/v1/projects/{id}/folders": h(func(_ http.ResponseWriter, r *http.Request, in map[string]any) any {
			return w.put("folders", inheritSettings(map[string]any{"id": w.id("f"), "project_id": r.PathValue("id"), "name": in["name"],
				"parent_id": strOrNil(in["parent_id"]), "pre_script": "", "post_script": "", "sort_order": len(w.objs["folders"])}))
		}),
		"PATCH /api/v1/folders/{id}":  patch("folders"),
		"DELETE /api/v1/folders/{id}": del("folders"),
		"POST /api/v1/folders/{id}/move": h(func(rw http.ResponseWriter, r *http.Request, in map[string]any) any {
			o, ok := w.objs["folders"][r.PathValue("id")]
			if !ok {
				return notFound(rw)
			}
			o["parent_id"] = strOrNil(in["parent_id"])
			return o
		}),
		"PUT /api/v1/folders/order": order("folders"),
		// requests
		"GET /api/v1/projects/{id}/requests": h(func(_ http.ResponseWriter, r *http.Request, _ map[string]any) any {
			out := []map[string]any{}
			for _, o := range w.list("requests", "project_id", r.PathValue("id")) {
				out = append(out, summary(o))
			}
			return out
		}),
		"POST /api/v1/projects/{id}/requests": h(func(_ http.ResponseWriter, r *http.Request, in map[string]any) any {
			m, _ := in["method"].(string)
			if m == "" {
				m = "GET"
			}
			return w.put("requests", inheritSettings(map[string]any{"id": w.id("r"), "project_id": r.PathValue("id"), "name": in["name"],
				"folder_id": strOrNil(in["folder_id"]), "method": m, "url": in["url"], "headers": []any{}, "query_params": []any{},
				"body": map[string]any{"type": "none"}, "pre_script": "", "post_script": "", "response_filter": "", "example_count": 0,
				"sort_order": len(w.objs["requests"])}))
		}),
		"GET /api/v1/requests/{id}": h(func(rw http.ResponseWriter, r *http.Request, _ map[string]any) any {
			if o, ok := w.objs["requests"][r.PathValue("id")]; ok {
				return o
			}
			return notFound(rw)
		}),
		"PATCH /api/v1/requests/{id}":  patch("requests"),
		"DELETE /api/v1/requests/{id}": del("requests"),
		"POST /api/v1/requests/{id}/move": h(func(rw http.ResponseWriter, r *http.Request, in map[string]any) any {
			o, ok := w.objs["requests"][r.PathValue("id")]
			if !ok {
				return notFound(rw)
			}
			o["folder_id"] = strOrNil(in["folder_id"])
			return o
		}),
		"PUT /api/v1/requests/order": order("requests"),
		// environments + variables
		"GET /api/v1/projects/{project_id}/environments": h(func(_ http.ResponseWriter, r *http.Request, _ map[string]any) any {
			return w.list("envs", "project_id", r.PathValue("project_id"))
		}),
		"POST /api/v1/projects/{id}/environments": h(func(_ http.ResponseWriter, r *http.Request, in map[string]any) any {
			return w.put("envs", map[string]any{"id": w.id("e"), "project_id": r.PathValue("id"), "name": in["name"],
				"sort_order": len(w.objs["envs"]), "created_at": "x"})
		}),
		"PATCH /api/v1/environments/{id}":  patch("envs"),
		"DELETE /api/v1/environments/{id}": del("envs"),
		"GET /api/v1/environments/{id}/variables": h(func(_ http.ResponseWriter, r *http.Request, _ map[string]any) any {
			return w.list("vars", "env_id", r.PathValue("id"))
		}),
		"POST /api/v1/environments/{id}/variables": h(func(rw http.ResponseWriter, r *http.Request, in map[string]any) any {
			for _, v := range w.list("vars", "env_id", r.PathValue("id")) {
				if strings.EqualFold(v["key"].(string), fmt.Sprint(in["key"])) {
					writeEnvelope(rw, 409, "conflict", "a variable with this key already exists")
					return nil
				}
			}
			return w.put("vars", map[string]any{"id": w.id("v"), "env_id": r.PathValue("id"), "key": in["key"], "type": in["type"],
				"value": nil, "sort_order": len(w.objs["vars"])})
		}),
		"PATCH /api/v1/variables/{id}":  patch("vars"),
		"DELETE /api/v1/variables/{id}": del("vars"),
		"PUT /api/v1/variables/order":   order("vars"),
		"GET /api/v1/projects/{id}/variable-keys": h(func(_ http.ResponseWriter, r *http.Request, _ map[string]any) any {
			keys := map[string]bool{}
			for _, o := range w.list("requests", "project_id", r.PathValue("id")) {
				b, _ := json.Marshal(o)
				for _, tok := range engine.FindTokens(string(b)) {
					if !strings.HasPrefix(tok.Key, "$") {
						keys[tok.Key] = true
					}
				}
			}
			out := []string{}
			for k := range keys {
				out = append(out, k)
			}
			sort.Strings(out)
			return map[string]any{"keys": out}
		}),
		// proxies
		"GET /api/v1/projects/{id}/proxies": h(func(_ http.ResponseWriter, r *http.Request, _ map[string]any) any {
			return w.list("proxies", "project_id", r.PathValue("id"))
		}),
		"POST /api/v1/projects/{id}/proxies": h(func(_ http.ResponseWriter, r *http.Request, in map[string]any) any {
			in["id"], in["project_id"], in["sort_order"], in["created_at"] = w.id("x"), r.PathValue("id"), len(w.objs["proxies"]), "x"
			return w.put("proxies", in)
		}),
		"PATCH /api/v1/proxies/{id}":  patch("proxies"),
		"DELETE /api/v1/proxies/{id}": del("proxies"),
		// examples
		"GET /api/v1/requests/{id}/examples": h(func(_ http.ResponseWriter, r *http.Request, _ map[string]any) any {
			return w.list("examples", "request_id", r.PathValue("id"))
		}),
		"POST /api/v1/requests/{id}/examples": h(func(_ http.ResponseWriter, r *http.Request, in map[string]any) any {
			in["id"], in["request_id"], in["sort_order"], in["updated_at"] = w.id("x"), r.PathValue("id"), len(w.objs["examples"]), "x"
			if req, ok := w.objs["requests"][r.PathValue("id")]; ok {
				req["example_count"] = toInt(req["example_count"]) + 1
			}
			return w.put("examples", in)
		}),
		"GET /api/v1/examples/{id}": h(func(rw http.ResponseWriter, r *http.Request, _ map[string]any) any {
			if o, ok := w.objs["examples"][r.PathValue("id")]; ok {
				return o
			}
			return notFound(rw)
		}),
		"PATCH /api/v1/examples/{id}":  patch("examples"),
		"DELETE /api/v1/examples/{id}": del("examples"),
		// webhooks (read only for agents)
		"GET /api/v1/projects/{id}/webhooks": h(func(_ http.ResponseWriter, r *http.Request, _ map[string]any) any {
			return w.list("webhooks", "project_id", r.PathValue("id"))
		}),
		"GET /api/v1/webhooks/{id}/captures": h(func(_ http.ResponseWriter, r *http.Request, _ map[string]any) any {
			after, _ := strconv.Atoi(r.URL.Query().Get("after"))
			out := []map[string]any{}
			for i := 1; i <= 3; i++ {
				if i > after {
					out = append(out, map[string]any{"id": i, "method": "POST", "path": "/cb", "query": "", "content_type": "application/json",
						"body_size": 2, "source_ip": "1.2.3.4", "received_at": "x", "responded_via": "static"})
				}
			}
			return out
		}),
		"GET /api/v1/webhooks/{id}/captures/{cid}": h(func(_ http.ResponseWriter, r *http.Request, _ map[string]any) any {
			return map[string]any{"id": 2, "method": "POST", "path": "/cb", "content_type": "application/json", "body_size": 2,
				"headers": []any{map[string]any{"key": "X-A", "value": "1"}}, "body": "e30="} // "{}"
		}),
	}
	w.put("webhooks", map[string]any{"id": "wh1", "project_id": "p1", "name": "stripe", "slug": "abc", "domain": "hooks.test",
		"resp_status": 200, "mode": "static", "created_at": "x"})

	w.a = newTestApp(t, true, routes)
	w.a.emit = func(_ context.Context, name string, data ...any) {
		if name == AgentChangedEvent {
			w.mu.Lock()
			w.events = append(w.events, data[0].(AgentChange))
			w.mu.Unlock()
		}
	}
	if err := w.a.store.PutSetting(w.a.ctx, store.SettingCurrentTeamID, "t1"); err != nil {
		t.Fatal(err)
	}
	if err := w.a.store.PutSetting(w.a.ctx, store.SettingCurrentProjectID, "p1"); err != nil {
		t.Fatal(err)
	}
	w.cs = startAgent(t, w.a)
	return w
}

// startAgent runs the app's MCP server on a free port and connects a client.
func startAgent(t *testing.T, a *App) *sdk.ClientSession {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	tok, _ := mcp.NewToken()
	if st := a.agent.Start(port, tok); !st.Running {
		t.Fatalf("agent server: %+v", st)
	}
	t.Cleanup(a.agent.Stop)
	cs, err := mcp.Connect(context.Background(), "http://127.0.0.1:"+strconv.Itoa(port)+mcp.Path, tok)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// call runs a tool and decodes its JSON result; isError results fail the test.
func (w *agentWorld) call(t *testing.T, name string, args map[string]any) map[string]any {
	t.Helper()
	text, isErr := w.try(t, name, args)
	if isErr {
		t.Fatalf("%s: tool error: %s", name, text)
	}
	out := map[string]any{}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%s: not JSON: %s", name, text)
	}
	return out
}

func (w *agentWorld) try(t *testing.T, name string, args map[string]any) (string, bool) {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	res, err := w.cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res.Content[0].(*sdk.TextContent).Text, res.IsError
}

func (w *agentWorld) serverTraffic() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Join(w.traffic, "\n")
}

func (w *agentWorld) lastEvent(t *testing.T) AgentChange {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.events) == 0 {
		t.Fatal("no agent:changed event")
	}
	return w.events[len(w.events)-1]
}

// The registered tools, exactly — anything not listed here (projects / teams /
// account / settings / updates / tunnel control / secret reading) is absent.
var wantAgentTools = []string{
	"list_projects", "open_project",
	"list_tree", "get_folder", "create_folder", "update_folder", "duplicate_node", "move_node", "delete_node",
	"get_request", "create_request", "update_request",
	"list_environments", "create_environment", "update_environment", "delete_environment", "set_active_environment",
	"set_variable", "delete_variable", "reorder_variables", "find_missing_variables", "add_missing_variables",
	"send_request", "generate_code",
	"get_history", "get_history_entry",
	"list_examples", "get_example", "save_example", "rename_example", "delete_example",
	"list_proxies", "create_proxy", "update_proxy", "delete_proxy",
	"import_collection",
	"list_tunnels", "list_captures", "get_capture",
}

func TestAgentToolsRegisteredExactly(t *testing.T) {
	w := newAgentWorld(t)
	res, err := w.cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tl := range res.Tools {
		got = append(got, tl.Name)
		if len(tl.Description) < 20 {
			t.Errorf("%s: description too short", tl.Name)
		}
		if strings.HasPrefix(tl.Name, "delete_") && !strings.Contains(tl.Description, "Immediate") {
			t.Errorf("%s: a delete tool must say it is immediate", tl.Name)
		}
	}
	want := slices.Sorted(slices.Values(wantAgentTools))
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("tools =\n%v\nwant\n%v", got, wantAgentTools)
	}
	for _, banned := range []string{"project", "team", "member", "invit", "logout", "login", "clear_history", "setting", "update_app",
		"apply_update", "create_tunnel", "delete_tunnel", "tunnel_mode", "tunnel_target", "pause", "secret_value", "reveal", "password"} {
		for _, name := range got {
			if strings.Contains(name, banned) && name != "list_projects" && name != "open_project" {
				t.Errorf("tool %s looks like a not-exposed capability (%s)", name, banned)
			}
		}
	}
	// set_variable has no way to flip a type, only to choose it for a NEW variable.
	for _, tl := range res.Tools {
		if tl.Name == "set_variable" && !strings.Contains(tl.Description, "keeps its type") {
			t.Error("set_variable must document that an existing variable keeps its type")
		}
	}
}

func TestAgentNotSignedInOrNoProject(t *testing.T) {
	w := newAgentWorld(t)
	if err := w.a.store.PutSetting(w.a.ctx, store.SettingCurrentProjectID, ""); err != nil {
		t.Fatal(err)
	}
	if msg, isErr := w.try(t, "list_tree", nil); !isErr || !strings.Contains(msg, "No project is open") {
		t.Fatalf("no project: %v %s", isErr, msg)
	}
	w.a.Logout()
	if msg, isErr := w.try(t, "list_environments", nil); !isErr || !strings.Contains(msg, "not signed in") {
		t.Fatalf("logged out: %v %s", isErr, msg)
	}
}

func TestAgentTreeAndRequests(t *testing.T) {
	w := newAgentWorld(t)
	f := w.call(t, "create_folder", map[string]any{"name": "api", "follow_redirects": "off",
		"auth": map[string]any{"type": "bearer", "bearer_token": "{{TOKEN}}"}, "timeout": map[string]any{"mode": "custom", "timeout_ms": 5000}})
	fid := f["id"].(string)
	if ev := w.lastEvent(t); !slices.Contains(ev.Kinds, "tree") {
		t.Fatalf("event %+v", ev)
	}
	r := w.call(t, "create_request", map[string]any{"name": "List users", "folder_id": fid, "method": "post", "url": "{{BASE_URL}}/users",
		"headers": []any{map[string]any{"key": "X-Trace", "value": "1"}}, "body": map[string]any{"type": "raw", "content_type": "application/json", "content": `{"a":1}`}})
	rid := r["id"].(string)

	got := w.call(t, "get_request", map[string]any{"id": rid})
	req := got["request"].(map[string]any)
	if req["method"] != "POST" || req["url"] != "{{BASE_URL}}/users" || req["body"].(map[string]any)["content"] != `{"a":1}` {
		t.Fatalf("stored = %v", req)
	}
	res := got["resolved"].(map[string]any)
	if fr := res["follow_redirects"].(map[string]any); fr["value"] != false || !strings.Contains(fr["source"].(string), "api") {
		t.Fatalf("follow = %v", fr)
	}
	if to := res["timeout_ms"].(map[string]any); to["value"] != float64(5000) {
		t.Fatalf("timeout = %v", to)
	}
	if au := res["auth"].(map[string]any)["value"].(map[string]any); au["type"] != "bearer" {
		t.Fatalf("auth = %v", au)
	}

	w.call(t, "update_request", map[string]any{"id": rid, "name": "Users", "url": "{{BASE_URL}}/v2/users", "follow_redirects": "on"})
	if ev := w.lastEvent(t); !slices.Contains(ev.RequestIDs, rid) {
		t.Fatalf("update event %+v", ev)
	}
	got = w.call(t, "get_request", map[string]any{"id": rid})
	req = got["request"].(map[string]any)
	if req["name"] != "Users" || req["url"] != "{{BASE_URL}}/v2/users" || req["method"] != "POST" || len(req["headers"].([]any)) != 1 {
		t.Fatalf("partial update = %v", req)
	}

	dup := w.call(t, "duplicate_node", map[string]any{"id": rid})
	if _, isErr := w.try(t, "duplicate_node", map[string]any{"id": fid}); !isErr {
		t.Fatal("folders are not duplicated")
	}
	w.call(t, "move_node", map[string]any{"id": dup["id"], "parent_id": "", "position": 0})
	tree := w.call(t, "list_tree", nil)
	var rootReqs int
	for _, x := range tree["requests"].([]any) {
		if x.(map[string]any)["folder_id"] == nil {
			rootReqs++
		}
	}
	if rootReqs != 1 {
		t.Fatalf("moved copy not at the root: %v", tree)
	}

	w.call(t, "update_folder", map[string]any{"id": fid, "name": "api v2", "pre_script": "console.log(1)"})
	fo := w.call(t, "get_folder", map[string]any{"id": fid})["folder"].(map[string]any)
	if fo["name"] != "api v2" || fo["pre_script"] != "console.log(1)" || fo["follow_redirects"] != "off" {
		t.Fatalf("folder = %v", fo)
	}

	w.call(t, "delete_node", map[string]any{"id": fid})
	if ev := w.lastEvent(t); !slices.Contains(ev.DeletedIDs, fid) || !slices.Contains(ev.DeletedIDs, rid) {
		t.Fatalf("delete event %+v (the folder's requests close too)", ev)
	}
	if msg, isErr := w.try(t, "get_request", map[string]any{"id": "nope"}); !isErr || msg != "Not found (or no access)." {
		t.Fatalf("404 = %v %q", isErr, msg)
	}
}

func TestAgentEnvironmentsNeverLeakSecrets(t *testing.T) {
	w := newAgentWorld(t)
	env := w.call(t, "create_environment", map[string]any{"name": "dev"})
	eid := env["id"].(string)
	w.call(t, "set_variable", map[string]any{"environment_id": eid, "key": "BASE_URL", "value": w.target.URL})
	w.call(t, "set_variable", map[string]any{"environment_id": eid, "key": "TOKEN", "value": "sup3r-s3cret", "secret": true})
	// updating keeps the type; flipping it is refused
	w.call(t, "set_variable", map[string]any{"environment_id": eid, "key": "TOKEN", "value": "sup3r-s3cret-2"})
	if msg, isErr := w.try(t, "set_variable", map[string]any{"environment_id": eid, "key": "TOKEN", "value": "x", "secret": false}); !isErr ||
		!strings.Contains(msg, "only be changed in the app") {
		t.Fatalf("flip = %v %s", isErr, msg)
	}
	if strings.Contains(w.serverTraffic(), "sup3r") {
		t.Fatalf("a secret value reached the server:\n%s", w.serverTraffic())
	}
	if got := w.a.GetSecretValues(eid)["TOKEN"]; got != "sup3r-s3cret-2" {
		t.Fatalf("local secret = %q", got)
	}
	l := w.call(t, "list_environments", nil)
	raw, _ := json.Marshal(l)
	if strings.Contains(string(raw), "sup3r") {
		t.Fatalf("list_environments leaked a secret: %s", raw)
	}
	vars := l["environments"].([]any)[0].(map[string]any)["variables"].([]any)
	if v := vars[1].(map[string]any); v["key"] != "TOKEN" || v["secret"] != true || v["has_value"] != true {
		t.Fatalf("secret row = %v", v)
	}
	if v := vars[0].(map[string]any); v["value"] != w.target.URL {
		t.Fatalf("regular row = %v", v)
	}

	w.call(t, "reorder_variables", map[string]any{"environment_id": eid, "keys": []any{"TOKEN"}})
	l = w.call(t, "list_environments", nil)
	if k := l["environments"].([]any)[0].(map[string]any)["variables"].([]any)[0].(map[string]any)["key"]; k != "TOKEN" {
		t.Fatalf("order: first = %v", k)
	}
	w.call(t, "set_active_environment", map[string]any{"id": eid})
	if l = w.call(t, "list_environments", nil); l["active_id"] != eid {
		t.Fatalf("active = %v", l["active_id"])
	}
	w.call(t, "update_environment", map[string]any{"id": eid, "name": "staging"})
	w.call(t, "delete_variable", map[string]any{"environment_id": eid, "key": "TOKEN"})
	w.call(t, "delete_environment", map[string]any{"id": eid})
	if l = w.call(t, "list_environments", nil); len(l["environments"].([]any)) != 0 {
		t.Fatalf("after delete: %v", l)
	}
}

func TestAgentMissingVariablesMatchTheButton(t *testing.T) {
	w := newAgentWorld(t)
	eid := w.call(t, "create_environment", map[string]any{"name": "dev"})["id"].(string)
	w.call(t, "set_variable", map[string]any{"environment_id": eid, "key": "BASE_URL", "value": "x"})
	f := w.call(t, "create_folder", map[string]any{"name": "a"})["id"].(string)
	w.call(t, "create_request", map[string]any{"name": "one", "folder_id": f, "url": "{{BASE_URL}}/{{USER_ID}}"})
	w.call(t, "create_request", map[string]any{"name": "two", "url": "{{BASE_URL}}/x",
		"headers": []any{map[string]any{"key": "X-Key", "value": "{{API_KEY}}"}}})

	button := w.a.MissingVariables("p1", eid).Data
	got := w.call(t, "find_missing_variables", map[string]any{"environment_id": eid})["missing"]
	if toJSON(t, got) != toJSON(t, button) || toJSON(t, button) != `["API_KEY","USER_ID"]` {
		t.Fatalf("project scope = %v, button = %v", got, button)
	}
	if got := w.call(t, "find_missing_variables", map[string]any{"environment_id": eid, "folder_id": f})["missing"]; toJSON(t, got) != `["USER_ID"]` {
		t.Fatalf("folder scope = %v", got)
	}
	add := w.call(t, "add_missing_variables", map[string]any{"environment_id": eid})
	if toJSON(t, add["created"]) != `["API_KEY","USER_ID"]` {
		t.Fatalf("add = %v", add)
	}
	if got := w.call(t, "find_missing_variables", map[string]any{"environment_id": eid})["missing"]; toJSON(t, got) != `[]` {
		t.Fatalf("after add = %v", got)
	}
}

func TestAgentSendResolvesSecretsAndRecordsHistory(t *testing.T) {
	w := newAgentWorld(t)
	eid := w.call(t, "create_environment", map[string]any{"name": "dev"})["id"].(string)
	w.call(t, "set_variable", map[string]any{"environment_id": eid, "key": "BASE_URL", "value": w.target.URL})
	w.call(t, "set_variable", map[string]any{"environment_id": eid, "key": "TOKEN", "value": "sup3r-s3cret", "secret": true})
	rid := w.call(t, "create_request", map[string]any{"name": "me", "url": "{{BASE_URL}}/json",
		"auth": map[string]any{"type": "bearer", "bearer_token": "{{TOKEN}}"}})["id"].(string)

	// Not active: environment_id resolves without switching the app's selection.
	out := w.call(t, "send_request", map[string]any{"request_id": rid, "environment_id": eid})
	resp := out["response"].(map[string]any)
	if out["ok"] != true || resp["status"] != float64(200) || resp["body"] != `{"ok":true,"auth":"Bearer sup3r-s3cret"}` || resp["truncated"] != false {
		t.Fatalf("send = %v", out)
	}
	if active := w.a.GetEnvContext("p1").Data.ActiveID; active != "" {
		t.Fatalf("send switched the active env to %q", active)
	}
	if strings.Contains(w.serverTraffic(), "sup3r") {
		t.Fatal("the secret reached the Ghostman server")
	}

	h := w.call(t, "get_history", map[string]any{"limit": 5})
	entries := h["entries"].([]any)
	if len(entries) != 1 || entries[0].(map[string]any)["source"] != SourceAgent {
		t.Fatalf("history = %v", h)
	}
	id := entries[0].(map[string]any)["id"]
	e := w.call(t, "get_history_entry", map[string]any{"id": id})
	raw, _ := json.Marshal(e["resolved"])
	if strings.Contains(string(raw), "sup3r") || !strings.Contains(string(raw), "Bearer ••••") {
		t.Fatalf("history entry resolved form not masked: %s", raw)
	}
	// The UI's send stays "user".
	page := w.a.ListHistory(HistoryFilter{ProjectID: "p1"})
	if page.Data.Items[0].Source != SourceAgent {
		t.Fatalf("summary source = %q", page.Data.Items[0].Source)
	}

	// ad hoc, inside nothing, with redirects
	out = w.call(t, "send_request", map[string]any{"method": "get", "url": w.target.URL + "/redirect"})
	if out["redirects"] != float64(1) || len(out["timing"].([]any)) != 2 {
		t.Fatalf("redirect chain = %v", out)
	}
	// body cap: 400 KB of text → 256 KB, cut on a rune boundary
	out = w.call(t, "send_request", map[string]any{"url": w.target.URL + "/big"})
	resp = out["response"].(map[string]any)
	body := resp["body"].(string)
	if resp["truncated"] != true || len(body) > agentBodyCap || len(body) < agentBodyCap-1 || strings.ContainsRune(body, '�') ||
		resp["size"] != float64(400<<10) {
		t.Fatalf("cap: truncated=%v len=%d size=%v", resp["truncated"], len(body), resp["size"])
	}
	// binary: type + size only
	out = w.call(t, "send_request", map[string]any{"url": w.target.URL + "/png"})
	resp = out["response"].(map[string]any)
	if _, has := resp["body"]; has || resp["media"] != "image" || resp["content_type"] != "image/png" {
		t.Fatalf("binary = %v", resp)
	}
	// a failed send is a normal result with ok: false
	out = w.call(t, "send_request", map[string]any{"url": "http://127.0.0.1:1/"})
	if out["ok"] != false || out["error"] == "" {
		t.Fatalf("failed send = %v", out)
	}
	// generate_code keeps {{variables}} — never the secret
	code := w.call(t, "generate_code", map[string]any{"request_id": rid, "target": "curl"})
	if s := code["snippet"].(string); strings.Contains(s, "sup3r") || !strings.Contains(s, "{{TOKEN}}") {
		t.Fatalf("snippet = %s", s)
	}
}

func TestAgentProxiesNeverReturnPasswords(t *testing.T) {
	w := newAgentWorld(t)
	p := w.call(t, "create_proxy", map[string]any{"name": "squid", "type": "http", "host": "localhost", "port": 3128,
		"username": "bob", "password": "hunter2-pw"})
	pid := p["id"].(string)
	w.call(t, "update_proxy", map[string]any{"id": pid, "port": 8080})
	l := w.call(t, "list_proxies", nil)
	raw, _ := json.Marshal(l)
	if strings.Contains(string(raw), "hunter2") || strings.Contains(w.serverTraffic(), "hunter2") {
		t.Fatalf("password leaked: %s\n%s", raw, w.serverTraffic())
	}
	px := l["proxies"].([]any)[0].(map[string]any)
	if px["has_password"] != true || px["port"] != float64(8080) || px["username"] != "bob" {
		t.Fatalf("proxy = %v", px)
	}
	if pw := w.a.GetProxyPassword(pid).Data; !pw.Set || pw.Password != "hunter2-pw" {
		t.Fatal("password not stored locally")
	}
	w.call(t, "delete_proxy", map[string]any{"id": pid})
	if pw := w.a.GetProxyPassword(pid).Data; pw.Set {
		t.Fatal("password kept after delete")
	}
}

func TestAgentExamplesImportTunnels(t *testing.T) {
	w := newAgentWorld(t)
	rid := w.call(t, "create_request", map[string]any{"name": "ping", "url": w.target.URL + "/json"})["id"].(string)
	w.call(t, "send_request", map[string]any{"request_id": rid})
	hid := w.call(t, "get_history", nil)["entries"].([]any)[0].(map[string]any)["id"]
	ex := w.call(t, "save_example", map[string]any{"request_id": rid, "name": "ok", "from_history_id": hid})
	exid := ex["id"].(string)
	if l := w.call(t, "list_examples", map[string]any{"request_id": rid}); len(l["examples"].([]any)) != 1 {
		t.Fatalf("examples = %v", l)
	}
	if g := w.call(t, "get_example", map[string]any{"id": exid}); g["status"] != float64(200) || !strings.Contains(g["body"].(string), `"ok":true`) {
		t.Fatalf("example = %v", g)
	}
	w.call(t, "rename_example", map[string]any{"id": exid, "name": "happy"})
	w.call(t, "delete_example", map[string]any{"id": exid})

	coll := `{"info":{"name":"Pets","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
		"item":[{"name":"list","request":{"method":"GET","url":"{{host}}/pets"}}]}`
	rep := w.call(t, "import_collection", map[string]any{"content": coll, "format": "postman"})
	if rep["report"] == nil {
		t.Fatalf("import = %v", rep)
	}
	if msg, isErr := w.try(t, "import_collection", map[string]any{"content": coll, "format": "openapi"}); !isErr || !strings.Contains(msg, "Postman collection") {
		t.Fatalf("wrong format = %v %s", isErr, msg)
	}

	tl := w.call(t, "list_tunnels", nil)["tunnels"].([]any)
	if len(tl) != 1 || tl[0].(map[string]any)["url"] != "https://hooks.test/h/abc" {
		t.Fatalf("tunnels = %v", tl)
	}
	caps := w.call(t, "list_captures", map[string]any{"tunnel_id": "wh1", "limit": 2})["captures"].([]any)
	if len(caps) != 2 || caps[0].(map[string]any)["id"] != float64(3) {
		t.Fatalf("captures (newest first) = %v", caps)
	}
	c := w.call(t, "get_capture", map[string]any{"tunnel_id": "wh1", "capture_id": 2})
	if c["body"] != "{}" {
		t.Fatalf("capture = %v", c)
	}
	if _, isErr := w.try(t, "list_captures", map[string]any{"tunnel_id": "other"}); !isErr {
		t.Fatal("a tunnel outside the project")
	}
}

func TestAgentAccessSettings(t *testing.T) {
	a := newTestApp(t, true, nil)
	st := a.GetAgentAccess().Data
	if st.Enabled || st.Running || st.Port != mcp.DefaultPort || st.Token != "" {
		t.Fatalf("default = %+v", st)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	if r := a.SetAgentAccessPort(80); r.Error == nil {
		t.Fatal("port 80 accepted")
	}
	a.SetAgentAccessPort(port)
	st = a.SetAgentAccessEnabled(true).Data
	t.Cleanup(a.stopAgentAccess)
	if !st.Running || len(st.Token) != 64 || st.Port != port {
		t.Fatalf("enabled = %+v", st)
	}
	old := st.Token
	st = a.RegenerateAgentToken().Data
	if st.Token == old || !st.Running {
		t.Fatalf("regenerated = %+v", st)
	}
	if _, err := mcp.Connect(context.Background(), "http://127.0.0.1:"+strconv.Itoa(port)+mcp.Path, old); err == nil {
		t.Fatal("the old token still works")
	}
	if st = a.SetAgentAccessEnabled(false).Data; st.Running {
		t.Fatal("still running")
	}
	if c, err := net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port)); err == nil {
		_ = c.Close()
		t.Fatal("disabled but listening")
	}
	// port in use → enabled, not running, with the reason
	busy, _ := net.Listen("tcp", "127.0.0.1:0")
	defer busy.Close()
	a.SetAgentAccessPort(busy.Addr().(*net.TCPAddr).Port)
	st = a.SetAgentAccessEnabled(true).Data
	if st.Running || !strings.Contains(st.Error, "already in use") {
		t.Fatalf("busy = %+v", st)
	}
}

// End to end with the SDK client: initialize → list tools → create_environment →
// create_request → add_missing_variables → send_request against httptest.
func TestAgentEndToEnd(t *testing.T) {
	w := newAgentWorld(t)
	tools, err := w.cs.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) != len(wantAgentTools) {
		t.Fatalf("list tools: %v %d", err, len(tools.Tools))
	}
	eid := w.call(t, "create_environment", map[string]any{"name": "local"})["id"].(string)
	w.call(t, "set_active_environment", map[string]any{"id": eid})
	rid := w.call(t, "create_request", map[string]any{"name": "health", "url": "{{BASE_URL}}/json"})["id"].(string)
	add := w.call(t, "add_missing_variables", map[string]any{"environment_id": eid})
	if toJSON(t, add["created"]) != `["BASE_URL"]` {
		t.Fatalf("add = %v", add)
	}
	w.call(t, "set_variable", map[string]any{"environment_id": eid, "key": "BASE_URL", "value": w.target.URL})
	out := w.call(t, "send_request", map[string]any{"request_id": rid})
	if out["ok"] != true || out["response"].(map[string]any)["status"] != float64(200) || out["environment"] != "local" {
		t.Fatalf("send = %v", out)
	}
}
