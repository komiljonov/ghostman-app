package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"ghostman/internal/api"
	"ghostman/internal/cascade"
	"ghostman/internal/codegen"
	"ghostman/internal/engine"
	"ghostman/internal/importer"
	"ghostman/internal/mcp"
)

// Agent tools: sending, code, history, examples, proxies, import, tunnels.

// agentBodyCap is the most response-body text a tool returns (truncated: true beyond).
const agentBodyCap = 256 << 10

// ---- run ----

type sendIn struct {
	RequestID      string     `json:"request_id,omitempty" jsonschema:"a stored request to send as saved; omit to send an ad hoc request (method + url)"`
	Method         string     `json:"method,omitempty" jsonschema:"ad hoc: GET | POST | PUT | PATCH | DELETE | HEAD | OPTIONS (default GET)"`
	URL            string     `json:"url,omitempty" jsonschema:"ad hoc: the URL; {{variables}} resolve"`
	Headers        []agentRow `json:"headers,omitempty" jsonschema:"ad hoc: header rows"`
	Body           *agentBody `json:"body,omitempty" jsonschema:"ad hoc: the body"`
	ParentFolderID string     `json:"parent_folder_id,omitempty" jsonschema:"ad hoc: send as if inside this folder (its auth, proxy, timeout, redirects and scripts apply); omit for the project root"`
	EnvironmentID  string     `json:"environment_id,omitempty" jsonschema:"resolve {{variables}} from this environment instead of the active one (the app's selection is not changed)"`
}

type hopOut struct {
	Method     string   `json:"method"`
	URL        string   `json:"url"`
	Status     int      `json:"status"`
	TotalMs    float64  `json:"total_ms"`
	DNSMs      *float64 `json:"dns_ms"`
	ConnectMs  *float64 `json:"connect_ms"`
	WaitMs     *float64 `json:"wait_ms"`
	DownloadMs *float64 `json:"download_ms"`
	Reused     bool     `json:"connection_reused"`
	Proxy      string   `json:"proxy,omitempty"`
	FailedIn   string   `json:"failed_phase,omitempty"`
	Error      string   `json:"error,omitempty"`
}

func hopsOut(hs []engine.Hop) []hopOut {
	out := make([]hopOut, 0, len(hs))
	for _, h := range hs {
		out = append(out, hopOut{Method: h.Method, URL: h.URL, Status: h.Status, TotalMs: h.TotalMs, DNSMs: h.DNSMs,
			ConnectMs: h.ConnectMs, WaitMs: h.WaitMs, DownloadMs: h.DownloadMs, Reused: h.ConnectionReused,
			Proxy: h.Proxy, FailedIn: h.FailedPhase, Error: h.Error})
	}
	return out
}

// capText cuts text at agentBodyCap on a UTF-8 boundary.
func capText(b []byte) (string, bool) {
	if len(b) <= agentBodyCap {
		return string(b), false
	}
	cut := agentBodyCap
	for cut > 0 && !utf8.RuneStart(b[cut]) {
		cut--
	}
	return string(b[:cut]), true
}

// sendOut is send_request's answer: the response AS RECEIVED (no masking, no
// pretty-printing), capped; media → type + size only.
func sendOut(r SendResult) map[string]any {
	out := map[string]any{"ok": r.Error == nil, "environment": r.Environment}
	if r.Error != nil {
		out["error"] = r.Error.Message
	}
	if len(r.Unresolved) > 0 {
		out["unresolved_variables"] = r.Unresolved
	}
	if r.ProxyWarning != "" {
		out["proxy_warning"] = r.ProxyWarning
	}
	out["timing"] = hopsOut(r.Hops)
	if len(r.Hops) > 1 {
		out["redirects"] = len(r.Hops) - 1
	}
	if r.Console != nil {
		out["console"] = r.Console.Entries
		errs := []string{}
		for _, e := range r.Console.Entries {
			if e.Level == "error" {
				errs = append(errs, e.Text)
			}
		}
		if len(errs) > 0 {
			out["script_errors"] = errs
		}
	}
	if resp := r.Data; resp != nil {
		res := map[string]any{"status": resp.Status, "status_text": resp.StatusText, "headers": resp.Headers,
			"duration_ms": resp.DurationMs, "content_type": resp.ContentType, "size": resp.BodySize}
		if resp.Media != engine.MediaNone {
			res["media"] = resp.Media
			res["body_omitted"] = "not a text body — only its type and size are returned"
		} else {
			raw := resp.Full
			if raw == nil {
				raw = []byte(resp.Body)
				if resp.Formatted {
					raw = []byte(resp.RawBody)
				}
			}
			body, cut := capText(raw)
			res["body"] = body
			res["truncated"] = cut || resp.FullCapped || int64(len(raw)) < resp.BodySize
		}
		out["response"] = res
	}
	return out
}

type codeIn struct {
	RequestID string `json:"request_id" jsonschema:"the stored request"`
	Target    string `json:"target" jsonschema:"curl | fetch | python | go"`
}

func (a *App) addRunTools(s *sdk.Server) {
	mcp.Add(s, "send_request", "Send a stored request (request_id) or an ad hoc one (method + url), exactly like the app's Send: folder + request scripts, {{variables}} with this machine's secret values, auth, proxy, timeout, redirects. Returns status, headers, the body as received (text up to 256 KB, truncated: true beyond; binary bodies: type + size only), per-hop timing / redirect chain, the scripts' console and errors. A failed send returns ok: false with the reason. The response is NOT masked: it may contain secrets. Recorded in the app's history as an agent send.",
		func(_ context.Context, in sendIn) (any, error) {
			pid, err := a.agentProject()
			if err != nil {
				return nil, err
			}
			if in.EnvironmentID != "" {
				if _, err := a.projectEnv(in.EnvironmentID); err != nil {
					return nil, err
				}
			}
			f := a.ListFolders(pid)
			if f.Error != nil {
				return nil, agentErr(f.Error)
			}
			tree := cascade.NewTree(f.Data)
			g, known := a.cascadeGlobals(pid)
			var draft api.RequestDraft
			var opts SendOptions
			id := ""
			if in.RequestID != "" {
				if in.URL != "" || in.Method != "" || in.Body != nil || in.Headers != nil || in.ParentFolderID != "" {
					return nil, mcp.Fail("give request_id OR the ad hoc fields (method, url, headers, body, parent_folder_id), not both")
				}
				r, _, err := a.requestInProject(in.RequestID)
				if err != nil {
					return nil, err
				}
				id, draft = r.ID, r.Draft()
				opts = sendOptionsFor(r.Name, tree.Request(requestLevel(r.ID, r.Name, r.RequestSummary, r.Auth), r.FolderID, g, known))
			} else {
				if err := required("url (or request_id)", in.URL); err != nil {
					return nil, err
				}
				var folder *string
				if in.ParentFolderID != "" {
					if !slices.ContainsFunc(f.Data, func(x api.Folder) bool { return x.ID == in.ParentFolderID }) {
						return nil, mcp.Fail("parent_folder_id not found in the open project")
					}
					folder = &in.ParentFolderID
				}
				method := strings.ToUpper(strings.TrimSpace(in.Method))
				if method == "" {
					method = "GET"
				}
				draft = api.RequestDraft{Method: method, URL: in.URL, Headers: rows(in.Headers), QueryParams: []api.KeyValue{},
					Body: api.RequestBody{Type: api.BodyNone}, Auth: api.Auth{Type: api.AuthInherit}}
				if in.Body != nil {
					draft.Body = in.Body.apply(draft.Body)
				}
				self := api.RequestSummary{FollowRedirects: api.SettingInherit, Proxy: api.NodeProxy{Mode: api.ProxyModeInherit},
					Timeout: api.NodeTimeout{Mode: api.TimeoutModeInherit}}
				opts = sendOptionsFor("ad hoc request", tree.Request(requestLevel("", "ad hoc request", self, draft.Auth), folder, g, known))
			}
			res := a.send(pid, id, draft, opts, sendControl{source: SourceAgent, envID: in.EnvironmentID})
			if res.Error == problemNotLoggedIn {
				return nil, errNotSignedIn
			}
			go a.agentChanged(AgentChange{Kinds: []string{"history"}})
			return sendOut(res), nil
		})

	mcp.Add(s, "generate_code", "Generate a code snippet that sends a stored request: curl, fetch, python (requests) or go (net/http). {{variables}} are kept as written (secret values are never put in a snippet); the cascade (auth, timeout, redirects) applies. Warnings name what the snippet can't represent (scripts, proxy credentials).",
		func(_ context.Context, in codeIn) (any, error) {
			r, pid, err := a.requestInProject(in.RequestID)
			if err != nil {
				return nil, err
			}
			ok := slices.ContainsFunc(codegen.Targets(), func(t codegen.Target) bool { return t.ID == in.Target })
			if !ok {
				return nil, mcp.Fail("target must be curl, fetch, python or go")
			}
			f := a.ListFolders(pid)
			if f.Error != nil {
				return nil, agentErr(f.Error)
			}
			g, known := a.cascadeGlobals(pid)
			opts := sendOptionsFor(r.Name, cascade.NewTree(f.Data).Request(requestLevel(r.ID, r.Name, r.RequestSummary, r.Auth), r.FolderID, g, known))
			c := a.GenerateCodeForRequest(pid, r.ID, opts, CodegenOptions{Target: in.Target})
			if c.Error != nil {
				return nil, agentErr(c.Error)
			}
			return map[string]any{"snippet": c.Data.Snippet, "language": c.Data.Language, "warnings": c.Data.Warnings}, nil
		})
}

// ---- history ----

type historyIn struct {
	Limit     int    `json:"limit,omitempty" jsonschema:"how many, newest first (1–50, default 20)"`
	RequestID string `json:"request_id,omitempty" jsonschema:"only this request's sends"`
}

type historyIDIn struct {
	ID int64 `json:"id" jsonschema:"the history entry's id (get_history)"`
}

func (a *App) addHistoryTools(s *sdk.Server) {
	mcp.Add(s, "get_history", "List recent sends of the open project from this machine's history (the user's and agents'), newest first: method, url, status, duration, error, source (user | agent).",
		func(_ context.Context, in historyIn) (any, error) {
			pid, err := a.agentProject()
			if err != nil {
				return nil, err
			}
			limit := in.Limit
			if limit <= 0 {
				limit = 20
			}
			limit = min(limit, 50)
			r := a.ListHistory(HistoryFilter{ProjectID: pid, RequestID: in.RequestID, Limit: int64(limit)})
			if r.Error != nil {
				return nil, agentErr(r.Error)
			}
			return map[string]any{"entries": r.Data.Items, "has_more": r.Data.HasMore}, nil
		})

	mcp.Add(s, "get_history_entry", "Get one history entry: the request as written ({{variables}}) and as sent (secret values masked as ••••), the response (body up to 256 KB), timing, console.",
		func(_ context.Context, in historyIDIn) (any, error) {
			pid, err := a.agentProject()
			if err != nil {
				return nil, err
			}
			r := a.GetHistoryEntry(in.ID)
			if r.Error != nil {
				return nil, agentErr(r.Error)
			}
			e := *r.Data
			if e.Summary.ProjectID != pid {
				return nil, mcp.Fail("not found in the open project's history")
			}
			// The resolved copy holds this machine's secret values: masked for agents.
			secrets := []string{}
			if e.EnvID != "" {
				for _, v := range a.GetSecretValues(e.EnvID) {
					if v != "" {
						secrets = append(secrets, v)
					}
				}
			}
			e.Resolved = maskForm(e.Resolved, secrets)
			e.Summary.URLResolved = maskText(e.Summary.URLResolved, secrets)
			e.Hops = maskSecrets(e.Hops, secrets)
			if e.Response != nil {
				resp := *e.Response
				resp.MediaURL = ""
				if resp.Formatted {
					resp.Body, resp.RawBody, resp.Formatted = resp.RawBody, "", false
				}
				e.Response = &resp
			}
			return e, nil
		})
}

func maskText(s string, secrets []string) string {
	if len(secrets) == 0 {
		return s
	}
	h := maskSecrets([]engine.Hop{{URL: s}}, secrets)
	return h[0].URL
}

func maskForm(f HistoryRequestForm, secrets []string) HistoryRequestForm {
	f.URL = maskText(f.URL, secrets)
	f.Body = maskText(f.Body, secrets)
	hs := make([]api.KeyValue, len(f.Headers))
	for i, h := range f.Headers {
		h.Value = maskText(h.Value, secrets)
		hs[i] = h
	}
	f.Headers = hs
	return f
}

// ---- examples ----

type requestIDIn struct {
	RequestID string `json:"request_id" jsonschema:"the request's id"`
}

type saveExampleIn struct {
	RequestID     string `json:"request_id" jsonschema:"the request to attach the example to (must be the entry's request)"`
	Name          string `json:"name" jsonschema:"the example's name"`
	FromHistoryID int64  `json:"from_history_id" jsonschema:"the history entry whose response becomes the example (get_history)"`
}

// exampleInProject loads an example and checks its request is in the open project.
func (a *App) exampleInProject(id string) (*ExampleDetail, error) {
	if err := required("id", id); err != nil {
		return nil, err
	}
	if _, err := a.agentProject(); err != nil {
		return nil, err
	}
	d := a.GetExampleDetail(id)
	if d.Error != nil {
		return nil, agentErr(d.Error)
	}
	if _, _, err := a.requestInProject(d.Data.RequestID); err != nil {
		return nil, err
	}
	return d.Data, nil
}

func (a *App) addExampleTools(s *sdk.Server) {
	mcp.Add(s, "list_examples", "List a request's saved response examples (shared with the team): id, name, status, content type, size.",
		func(_ context.Context, in requestIDIn) (any, error) {
			if _, _, err := a.requestInProject(in.RequestID); err != nil {
				return nil, err
			}
			r := a.ListExamples(in.RequestID)
			if r.Error != nil {
				return nil, agentErr(r.Error)
			}
			return map[string]any{"examples": r.Data}, nil
		})

	mcp.Add(s, "get_example", "Get a saved example: name, status, headers, content type and the body (text up to 256 KB).",
		func(_ context.Context, in idIn) (any, error) {
			d, err := a.exampleInProject(in.ID)
			if err != nil {
				return nil, err
			}
			out := map[string]any{"id": d.ID, "request_id": d.RequestID, "name": d.Name, "status": d.Status, "headers": d.Headers,
				"content_type": d.ContentType, "size": d.BodySize}
			if d.Media != engine.MediaNone {
				out["media"] = d.Media
			} else {
				body := d.Body
				if d.Formatted {
					body = d.RawBody
				}
				out["body"], out["truncated"] = body, d.PreviewCut
			}
			return out, nil
		})

	mcp.Add(s, "save_example", "Save a history entry's response as a named example on its request (status, headers, full body; synced to the team — check the body for secrets first). Max 1 MB body.",
		func(_ context.Context, in saveExampleIn) (any, error) {
			pid, err := a.agentProject()
			if err != nil {
				return nil, err
			}
			if _, _, err := a.requestInProject(in.RequestID); err != nil {
				return nil, err
			}
			h := a.GetHistoryEntry(in.FromHistoryID)
			if h.Error != nil {
				return nil, agentErr(h.Error)
			}
			if h.Data.Summary.ProjectID != pid {
				return nil, mcp.Fail("history entry not found in the open project's history")
			}
			if h.Data.Summary.RequestID != in.RequestID {
				return nil, mcp.Fail("that history entry was not a send of this request")
			}
			r := a.SaveExample(ExampleSource{Kind: "history", HistoryID: in.FromHistoryID}, in.Name)
			if r.Error != nil {
				return nil, agentErr(r.Error)
			}
			a.agentChanged(AgentChange{Kinds: []string{"examples", "tree"}, RequestIDs: []string{in.RequestID}})
			return r.Data, nil
		})

	mcp.Add(s, "rename_example", "Rename a saved example.",
		func(_ context.Context, in renameIn) (any, error) {
			d, err := a.exampleInProject(in.ID)
			if err != nil {
				return nil, err
			}
			r := a.RenameExample(in.ID, in.Name)
			if r.Error != nil {
				return nil, agentErr(r.Error)
			}
			a.agentChanged(AgentChange{Kinds: []string{"examples", "tree"}, RequestIDs: []string{d.RequestID}})
			return r.Data, nil
		})

	mcp.Add(s, "delete_example", "Delete a saved example. Immediate and permanent for the whole team (no confirmation step) — ask the user before calling this.",
		func(_ context.Context, in idIn) (any, error) {
			d, err := a.exampleInProject(in.ID)
			if err != nil {
				return nil, err
			}
			if r := a.DeleteExample(in.ID); r.Error != nil {
				return nil, agentErr(r.Error)
			}
			a.agentChanged(AgentChange{Kinds: []string{"examples", "tree"}, RequestIDs: []string{d.RequestID}, DeletedIDs: []string{in.ID}})
			return map[string]any{"deleted": in.ID}, nil
		})
}

// ---- proxies ----

type proxyOut struct {
	api.Proxy
	HasPassword   bool `json:"has_password"` // a password is stored on this machine (never returned)
	GlobalDefault bool `json:"global_default"`
}

type createProxyIn struct {
	Name     string  `json:"name" jsonschema:"the proxy's name"`
	Type     string  `json:"type" jsonschema:"http | https | socks5"`
	Host     string  `json:"host" jsonschema:"host name or IP"`
	Port     int32   `json:"port" jsonschema:"1–65535"`
	Username string  `json:"username,omitempty" jsonschema:"optional; synced to the team"`
	Password *string `json:"password,omitempty" jsonschema:"optional; stored ONLY on this machine (never synced, never returned)"`
	Bypass   string  `json:"bypass,omitempty" jsonschema:"comma-separated hosts that go direct; *.example.com = any subdomain"`
}

type updateProxyIn struct {
	ID       string  `json:"id" jsonschema:"the proxy's id"`
	Name     *string `json:"name,omitempty"`
	Type     *string `json:"type,omitempty" jsonschema:"http | https | socks5"`
	Host     *string `json:"host,omitempty"`
	Port     *int32  `json:"port,omitempty"`
	Username *string `json:"username,omitempty"`
	Password *string `json:"password,omitempty" jsonschema:"stored ONLY on this machine; \"\" removes it"`
	Bypass   *string `json:"bypass,omitempty"`
}

func proxyInput(p api.Proxy) ProxyInput {
	return ProxyInput{Name: p.Name, ProxyType: p.ProxyType, Host: p.Host, Port: p.Port, Username: p.Username, Bypass: p.Bypass}
}

func (a *App) projectProxy(id string) (api.Proxy, error) {
	pid, err := a.agentProject()
	if err != nil {
		return api.Proxy{}, err
	}
	l := a.ListProxies(pid)
	if l.Error != nil {
		return api.Proxy{}, agentErr(l.Error)
	}
	for _, p := range l.Data {
		if p.ID == id {
			return p, nil
		}
	}
	return api.Proxy{}, mcp.Fail("proxy not found in the open project — list_proxies shows them")
}

func (a *App) addProxyTools(s *sdk.Server) {
	mcp.Add(s, "list_proxies", "List the open project's proxies (type, host, port, username, bypass), whether this machine has a password for each (has_password — the password itself is never returned) and which one is this machine's global default.",
		func(context.Context, noInput) (any, error) {
			pid, err := a.agentProject()
			if err != nil {
				return nil, err
			}
			l := a.ListProxies(pid)
			if l.Error != nil {
				return nil, agentErr(l.Error)
			}
			def := a.GetProxyGlobal(pid)
			out := []proxyOut{}
			for _, p := range l.Data {
				pw := a.GetProxyPassword(p.ID)
				out = append(out, proxyOut{Proxy: p, HasPassword: pw.Data != nil && pw.Data.Set, GlobalDefault: p.ID == def})
			}
			return map[string]any{"proxies": out}, nil
		})

	mcp.Add(s, "create_proxy", "Create a proxy in the open project (shared with the team; the password stays on this machine). Requests use it through their proxy setting (update_request / update_folder, mode proxy).",
		func(_ context.Context, in createProxyIn) (any, error) {
			pid, err := a.agentProject()
			if err != nil {
				return nil, err
			}
			r := a.CreateProxy(pid, ProxyInput{Name: in.Name, ProxyType: in.Type, Host: in.Host, Port: in.Port, Username: in.Username, Bypass: in.Bypass})
			if r.Error != nil {
				return nil, agentErr(r.Error)
			}
			defer a.agentChanged(AgentChange{Kinds: []string{"proxies"}})
			if in.Password != nil {
				if e := a.SetProxyPassword(r.Data.ID, *in.Password); e.Error != nil {
					return nil, mcp.Fail("the proxy was created (id " + r.Data.ID + ") but its password was not stored: " + e.Error.Message)
				}
			}
			return map[string]any{"id": r.Data.ID, "name": r.Data.Name}, nil
		})

	mcp.Add(s, "update_proxy", "Change a proxy: only the given fields change. The password is stored only on this machine (\"\" removes it).",
		func(_ context.Context, in updateProxyIn) (any, error) {
			p, err := a.projectProxy(in.ID)
			if err != nil {
				return nil, err
			}
			saved := proxyInput(p)
			next := saved
			set := func(dst *string, v *string) {
				if v != nil {
					*dst = *v
				}
			}
			set(&next.Name, in.Name)
			set(&next.ProxyType, in.Type)
			set(&next.Host, in.Host)
			set(&next.Username, in.Username)
			set(&next.Bypass, in.Bypass)
			if in.Port != nil {
				next.Port = *in.Port
			}
			defer a.agentChanged(AgentChange{Kinds: []string{"proxies"}})
			if next != saved {
				if r := a.UpdateProxy(in.ID, saved, next); r.Error != nil {
					return nil, agentErr(r.Error)
				}
			}
			if in.Password != nil {
				if e := a.SetProxyPassword(in.ID, *in.Password); e.Error != nil {
					return nil, agentErr(e.Error)
				}
			}
			return map[string]any{"updated": in.ID}, nil
		})

	mcp.Add(s, "delete_proxy", "Delete a proxy (and this machine's password for it); requests using it fall back to inherit. Immediate and permanent for the whole team (no confirmation step) — ask the user before calling this.",
		func(_ context.Context, in idIn) (any, error) {
			if _, err := a.projectProxy(in.ID); err != nil {
				return nil, err
			}
			if r := a.DeleteProxy(in.ID); r.Error != nil {
				return nil, agentErr(r.Error)
			}
			a.agentChanged(AgentChange{Kinds: []string{"proxies", "tree"}, DeletedIDs: []string{in.ID}})
			return map[string]any{"deleted": in.ID}, nil
		})
}

// ---- import ----

type importIn struct {
	Path    string `json:"path,omitempty" jsonschema:"a .json / .yaml file on this machine"`
	Content string `json:"content,omitempty" jsonschema:"the file's text instead of a path"`
	Format  string `json:"format" jsonschema:"postman (a collection or an environment export) | openapi (OpenAPI 3 or Swagger 2)"`
}

func (a *App) addImportTools(s *sdk.Server) {
	mcp.Add(s, "import_collection", "Import into the open project, like the app's Import…: a Postman collection (→ one new root folder), a Postman environment (→ one new environment) or an OpenAPI / Swagger spec (→ one root folder + one environment per server). Returns the full report: what was imported, changed, dropped or failed.",
		func(_ context.Context, in importIn) (any, error) {
			pid, err := a.agentProject()
			if err != nil {
				return nil, err
			}
			if (in.Path == "") == (in.Content == "") {
				return nil, mcp.Fail("give path or content (one of them)")
			}
			path := in.Path
			if in.Content != "" {
				if len(in.Content) > maxImportFileBytes {
					return nil, mcp.Fail("the content is too big to import")
				}
				dir, err := os.MkdirTemp("", "ghostman-import-")
				if err != nil {
					return nil, mcp.Fail("could not stage the content: " + err.Error())
				}
				defer os.RemoveAll(dir)
				path = filepath.Join(dir, "import.json")
				if err := os.WriteFile(path, []byte(in.Content), 0o600); err != nil {
					return nil, mcp.Fail("could not stage the content: " + err.Error())
				}
			}
			data, p := readImportFile(path)
			if p != nil {
				return nil, mcp.Fail(p.Message)
			}
			info, err := importer.Sniff(data)
			if err != nil {
				return nil, mcp.Fail(err.Error())
			}
			var r ImportReportResult
			switch {
			case in.Format == "openapi" && info.Kind == importer.KindOpenAPI:
				r = a.ImportOpenAPI(pid, path)
			case in.Format == "postman" && info.Kind == importer.KindCollection:
				r = a.ImportPostmanCollection(pid, path)
			case in.Format == "postman" && info.Kind == importer.KindEnvironment:
				r = a.ImportPostmanEnvironment(pid, path)
			case in.Format != "postman" && in.Format != "openapi":
				return nil, mcp.Fail("format must be postman or openapi")
			default:
				return nil, mcp.Fail("the file is " + withArticle(info.Kind) + ", not what format says (" + in.Format + ")")
			}
			if r.Error != nil {
				return nil, agentErr(r.Error)
			}
			a.agentChanged(AgentChange{Kinds: []string{"tree", "envs"}})
			return map[string]any{"report": r.Data}, nil
		})
}

// ---- tunnels (read only) ----

type capturesIn struct {
	TunnelID string `json:"tunnel_id" jsonschema:"the tunnel's id (list_tunnels)"`
	Limit    int    `json:"limit,omitempty" jsonschema:"how many, newest first (1–50, default 20)"`
}

type captureIn struct {
	TunnelID  string `json:"tunnel_id" jsonschema:"the tunnel's id"`
	CaptureID int64  `json:"capture_id" jsonschema:"the capture's id (list_captures)"`
}

func (a *App) projectWebhook(id string) error {
	pid, err := a.agentProject()
	if err != nil {
		return err
	}
	l := a.ListWebhooks(pid)
	if l.Error != nil {
		return agentErr(l.Error)
	}
	if !slices.ContainsFunc(l.Data, func(w api.Webhook) bool { return w.ID == id }) {
		return mcp.Fail("tunnel not found in the open project — list_tunnels shows them")
	}
	return nil
}

func (a *App) addTunnelTools(s *sdk.Server) {
	mcp.Add(s, "list_tunnels", "List the open project's tunnels (webhook endpoints): id, name, public URLs, mode (static | live), this machine's local target and connection state. Read only: tunnels are created and controlled in the app.",
		func(context.Context, noInput) (any, error) {
			pid, err := a.agentProject()
			if err != nil {
				return nil, err
			}
			l := a.ListWebhooks(pid)
			if l.Error != nil {
				return nil, agentErr(l.Error)
			}
			cfgs := a.ListTunnelConfigs().Data
			states := map[string]string{}
			for _, st := range a.TunnelStates() {
				states[st.EndpointID] = st.Status
			}
			out := []map[string]any{}
			for _, w := range l.Data {
				o := map[string]any{"id": w.ID, "name": w.Name, "mode": w.Mode, "slug": w.Slug, "domain": w.Domain,
					"url": "https://" + w.Domain + "/h/" + w.Slug, "static_status": w.RespStatus}
				if c, ok := cfgs[w.ID]; ok {
					o["local_target"], o["paused"] = c.TargetURL, c.Paused
				}
				if st, ok := states[w.ID]; ok {
					o["state"] = st
				}
				out = append(out, o)
			}
			return map[string]any{"tunnels": out}, nil
		})

	mcp.Add(s, "list_captures", "List the requests a tunnel received, newest first: id, method, path, query, content type, size, sender IP, time, how it was answered.",
		func(_ context.Context, in capturesIn) (any, error) {
			if err := a.projectWebhook(in.TunnelID); err != nil {
				return nil, err
			}
			limit := in.Limit
			if limit <= 0 {
				limit = 20
			}
			limit = min(limit, 50)
			// The server pages ascending: read to the end, keeping the newest `limit`.
			rows, p := call(a, func(ctx context.Context, c *api.APIClient) ([]api.CaptureSummary, error) {
				out := []api.CaptureSummary{}
				cursor := int64(0)
				for range 200 {
					page, err := c.ListCaptures(ctx, in.TunnelID, cursor, api.MaxCapturePage)
					if err != nil {
						return nil, err
					}
					out = append(out, page...)
					if len(out) > limit {
						out = out[len(out)-limit:]
					}
					if len(page) < api.MaxCapturePage {
						break
					}
					cursor = page[len(page)-1].ID
				}
				return out, nil
			})
			if p != nil {
				return nil, agentErr(p)
			}
			slices.Reverse(rows)
			return map[string]any{"captures": rows}, nil
		})

	mcp.Add(s, "get_capture", "Get one captured request: headers, body (text up to 256 KB) and what the sender was answered.",
		func(_ context.Context, in captureIn) (any, error) {
			if err := a.projectWebhook(in.TunnelID); err != nil {
				return nil, err
			}
			c, p := call(a, func(ctx context.Context, c *api.APIClient) (api.Capture, error) {
				return c.GetCapture(ctx, in.TunnelID, in.CaptureID)
			})
			if p != nil {
				return nil, agentErr(p)
			}
			d := captureDetail(c)
			out := map[string]any{"summary": d.Summary, "headers": d.Headers, "response": d.Response, "timings": d.Timings}
			if d.Media != engine.MediaNone {
				out["media"] = d.Media
			} else {
				body, cut := capText(c.Body)
				out["body"], out["truncated"] = body, cut || d.Summary.BodyTruncated
			}
			return out, nil
		})
}
