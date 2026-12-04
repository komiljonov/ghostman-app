package main

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"ghostman/internal/api"
	"ghostman/internal/cascade"
	"ghostman/internal/mcp"
	"ghostman/internal/session"
	"ghostman/internal/store"
)

// Agent tools (MCP): everything a user does inside the open project, for code
// agents (agent_access.go runs the server). Every tool calls the SAME function
// as the matching bound method — same validation, same errors — and tells the
// UI what changed (AgentChangedEvent) so it re-fetches like after its own edits.
// Deliberately NOT exposed (agent_tools_test.go asserts it): projects / teams /
// members / invitations / account, clearing history, app settings, updates,
// tunnel control, reading secret values or proxy passwords, flipping a
// variable's secret flag.

// registerAgentTools adds every tool; the order is the order agents list them in.
func (a *App) registerAgentTools(s *sdk.Server) {
	a.addProjectTools(s)
	a.addTreeTools(s)
	a.addRequestTools(s)
	a.addEnvTools(s)
	a.addRunTools(s)
	a.addHistoryTools(s)
	a.addExampleTools(s)
	a.addProxyTools(s)
	a.addImportTools(s)
	a.addTunnelTools(s)
}

// ---- shared helpers ----

var errNotSignedIn = mcp.Fail("Ghostman is not signed in — ask the user to sign in in the app, then try again")

// agentErr turns a bound method's Problem into the tool error an agent reads.
func agentErr(p *session.Problem) error {
	switch {
	case p == nil:
		return nil
	case p == problemNotLoggedIn:
		return errNotSignedIn
	case p.Status == 404 || p.Status == 403:
		return mcp.Fail("not found (or no access)")
	}
	return mcp.Fail(p.Message)
}

func (a *App) signedIn() bool { return a.session != nil && a.session.IsLoggedIn() }

// agentProject is the project open in the app (the tools' scope).
func (a *App) agentProject() (string, error) {
	if !a.signedIn() {
		return "", errNotSignedIn
	}
	id, _, _ := a.store.Setting(a.ctx, store.SettingCurrentProjectID)
	if id == "" {
		return "", mcp.Fail("no project is open in Ghostman — call list_projects and open_project, or ask the user to open one")
	}
	return id, nil
}

func required(name, v string) error {
	if strings.TrimSpace(v) == "" {
		return mcp.Fail(name + " is required")
	}
	return nil
}

var errNotInProject = mcp.Fail("not found in the open project (or no access) — list_tree shows what exists")

// projectTree is the open project's folders and requests (two list calls, like the UI).
type projectTree struct {
	projectID string
	folders   []api.Folder
	requests  []api.RequestSummary
}

func (a *App) loadTree() (projectTree, error) {
	pid, err := a.agentProject()
	if err != nil {
		return projectTree{}, err
	}
	f := a.ListFolders(pid)
	if f.Error != nil {
		return projectTree{}, agentErr(f.Error)
	}
	r := a.ListRequests(pid)
	if r.Error != nil {
		return projectTree{}, agentErr(r.Error)
	}
	return projectTree{projectID: pid, folders: f.Data, requests: r.Data}, nil
}

func (t projectTree) folder(id string) (api.Folder, bool) {
	for _, f := range t.folders {
		if f.ID == id {
			return f, true
		}
	}
	return api.Folder{}, false
}

func (t projectTree) request(id string) (api.RequestSummary, bool) {
	for _, r := range t.requests {
		if r.ID == id {
			return r, true
		}
	}
	return api.RequestSummary{}, false
}

// globals are this machine's cascade globals for the project.
func (a *App) cascadeGlobals(projectID string) (cascade.Globals, func(string) bool) {
	g := cascade.Globals{FollowRedirects: a.GetFollowRedirectsDefault(), ProxyDefault: a.GetProxyGlobal(projectID),
		TimeoutSeconds: a.GetRequestTimeoutDefault()}
	var proxies []api.Proxy
	if l := a.ListProxies(projectID); l.Error == nil {
		proxies = l.Data
	}
	known := func(id string) bool {
		return slices.ContainsFunc(proxies, func(p api.Proxy) bool { return p.ID == id })
	}
	return g, known
}

func requestLevel(id, name string, s api.RequestSummary, auth api.Auth) cascade.Level {
	return cascade.Level{ID: id, Kind: "request", Name: name, FollowRedirects: s.FollowRedirects, Auth: auth, Proxy: s.Proxy, Timeout: s.Timeout}
}

// sendOptionsFor builds a send's options from the cascade, exactly what the UI
// passes (tabsController.sendOptions) — resolved here in Go (internal/cascade).
func sendOptionsFor(name string, r cascade.Resolved) SendOptions {
	folders := make([]ScriptFolder, 0, len(r.Scripts))
	for _, f := range r.Scripts {
		folders = append(folders, ScriptFolder{Name: f.Name, PreScript: f.PreScript, PostScript: f.PostScript})
	}
	return SendOptions{FollowRedirects: r.FollowRedirects, RequestName: name, Auth: r.Auth, AuthSource: r.AuthSource.Label(),
		Folders: folders, ProxyID: r.ProxyID, TimeoutMs: r.TimeoutMs, TimeoutSource: r.TimeoutSource.TimeoutSource()}
}

// ---- projects ----

type noInput struct{}

type projectOut struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	TeamID   string `json:"team_id"`
	TeamName string `json:"team_name"`
	Open     bool   `json:"open"` // the project the tools act on
}

type openProjectIn struct {
	ProjectID string `json:"project_id" jsonschema:"the id of the project to open (from list_projects)"`
}

func (a *App) addProjectTools(s *sdk.Server) {
	mcp.Add(s, "list_projects", "List the projects you can open, across the user's teams. The one marked open is the project every other tool acts on.",
		func(context.Context, noInput) (any, error) {
			if !a.signedIn() {
				return nil, errNotSignedIn
			}
			current, _, _ := a.store.Setting(a.ctx, store.SettingCurrentProjectID)
			teams := a.ListTeams()
			if teams.Error != nil {
				return nil, agentErr(teams.Error)
			}
			out := []projectOut{}
			for _, t := range teams.Data {
				ps := a.ListProjects(t.ID)
				if ps.Error != nil {
					return nil, agentErr(ps.Error)
				}
				for _, p := range ps.Data {
					out = append(out, projectOut{ID: p.ID, Name: p.Name, TeamID: t.ID, TeamName: t.Name, Open: p.ID == current})
				}
			}
			return map[string]any{"projects": out}, nil
		})

	mcp.Add(s, "open_project", "Open a project: the app switches to it (the user sees the switch) and every other tool then acts on it.",
		func(_ context.Context, in openProjectIn) (any, error) {
			if err := required("project_id", in.ProjectID); err != nil {
				return nil, err
			}
			if !a.signedIn() {
				return nil, errNotSignedIn
			}
			teams := a.ListTeams()
			if teams.Error != nil {
				return nil, agentErr(teams.Error)
			}
			teamID := ""
			for _, t := range teams.Data {
				ps := a.ListProjects(t.ID)
				if ps.Error == nil && slices.ContainsFunc(ps.Data, func(p api.ProjectSummary) bool { return p.ID == in.ProjectID }) {
					teamID = t.ID
					break
				}
			}
			if teamID == "" {
				return nil, mcp.Fail("project not found (or no access) — list_projects shows the ones you can open")
			}
			current, _, _ := a.store.Setting(a.ctx, store.SettingCurrentTeamID)
			if current != teamID {
				if r := a.SelectTeam(teamID); r.Error != nil {
					return nil, agentErr(r.Error)
				}
			}
			r := a.SelectProject(in.ProjectID)
			if r.Error != nil {
				return nil, agentErr(r.Error)
			}
			if r.Data == nil || r.Data.ProjectID != in.ProjectID {
				return nil, mcp.Fail("could not open that project")
			}
			a.agentChanged(AgentChange{Kinds: []string{"workspace"}})
			return map[string]any{"opened": in.ProjectID}, nil
		})
}

// ---- tree ----

type treeFolderOut struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	ParentID *string `json:"parent_id"`
	Order    int32   `json:"order"`
}

type treeRequestOut struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Method   string  `json:"method"`
	URL      string  `json:"url"`
	FolderID *string `json:"folder_id"`
	Order    int32   `json:"order"`
}

type idIn struct {
	ID string `json:"id" jsonschema:"the id"`
}

// agentNodeSettings are the cascading settings a folder or request can set.
type agentNodeSettings struct {
	FollowRedirects *string         `json:"follow_redirects,omitempty" jsonschema:"inherit | global | on | off"`
	Auth            *agentAuth      `json:"auth,omitempty" jsonschema:"auth settings; only the given fields change (fields of other types are kept)"`
	Proxy           *agentProxyMode `json:"proxy,omitempty" jsonschema:"proxy setting"`
	Timeout         *agentTimeout   `json:"timeout,omitempty" jsonschema:"timeout setting"`
}

type agentProxyMode struct {
	Mode    string `json:"mode" jsonschema:"inherit | global | none | proxy"`
	ProxyID string `json:"proxy_id,omitempty" jsonschema:"with mode proxy: the proxy's id (list_proxies)"`
}

type agentTimeout struct {
	Mode      string `json:"mode" jsonschema:"inherit | global | custom"`
	TimeoutMs int64  `json:"timeout_ms,omitempty" jsonschema:"with mode custom: 1000–600000"`
}

func (p *agentProxyMode) node() api.NodeProxy {
	n := api.NodeProxy{Mode: p.Mode}
	if p.Mode == api.ProxyModeProxy && p.ProxyID != "" {
		id := p.ProxyID
		n.ProxyID = &id
	}
	return n
}

func (t *agentTimeout) node() api.NodeTimeout {
	n := api.NodeTimeout{Mode: t.Mode}
	if t.Mode == api.TimeoutModeCustom {
		ms := t.TimeoutMs
		n.TimeoutMs = &ms
	}
	return n
}

// agentAuth is a partial auth config: nil fields keep the stored value.
type agentAuth struct {
	Type            *string `json:"type,omitempty" jsonschema:"inherit | none | bearer | basic | api_key | jwt"`
	BearerToken     *string `json:"bearer_token,omitempty" jsonschema:"bearer: the token; {{variables}} allowed (a secret variable is the safe way — literal text is synced to the team)"`
	BasicUsername   *string `json:"basic_username,omitempty"`
	BasicPassword   *string `json:"basic_password,omitempty"`
	APIKeyName      *string `json:"api_key_name,omitempty"`
	APIKeyValue     *string `json:"api_key_value,omitempty"`
	APIKeyIn        *string `json:"api_key_in,omitempty" jsonschema:"header | query"`
	JWTAlgorithm    *string `json:"jwt_algorithm,omitempty" jsonschema:"HS256 | HS384 | HS512"`
	JWTSecret       *string `json:"jwt_secret,omitempty"`
	JWTSecretBase64 *bool   `json:"jwt_secret_base64,omitempty"`
	JWTPayload      *string `json:"jwt_payload,omitempty" jsonschema:"JSON object; {{$now+N}} string values become unix seconds"`
	JWTAddTo        *string `json:"jwt_add_to,omitempty" jsonschema:"header | query"`
	JWTName         *string `json:"jwt_name,omitempty"`
	JWTPrefix       *string `json:"jwt_prefix,omitempty"`
}

func (p *agentAuth) apply(a api.Auth) api.Auth {
	set := func(dst *string, v *string) {
		if v != nil {
			*dst = *v
		}
	}
	set(&a.Type, p.Type)
	set(&a.BearerToken, p.BearerToken)
	set(&a.BasicUsername, p.BasicUsername)
	set(&a.BasicPassword, p.BasicPassword)
	set(&a.APIKeyName, p.APIKeyName)
	set(&a.APIKeyValue, p.APIKeyValue)
	set(&a.APIKeyIn, p.APIKeyIn)
	set(&a.JWTAlgorithm, p.JWTAlgorithm)
	set(&a.JWTSecret, p.JWTSecret)
	if p.JWTSecretBase64 != nil {
		a.JWTSecretBase64 = *p.JWTSecretBase64
	}
	set(&a.JWTPayload, p.JWTPayload)
	set(&a.JWTAddTo, p.JWTAddTo)
	set(&a.JWTName, p.JWTName)
	set(&a.JWTPrefix, p.JWTPrefix)
	return api.NormalizeAuth(a)
}

type createFolderIn struct {
	Name     string `json:"name" jsonschema:"the folder's name"`
	ParentID string `json:"parent_id,omitempty" jsonschema:"the parent folder's id; omit for the project root"`
	updateFolderFields
}

type updateFolderFields struct {
	PreScript  *string `json:"pre_script,omitempty" jsonschema:"JavaScript run before every request inside (gm API); \"\" clears"`
	PostScript *string `json:"post_script,omitempty" jsonschema:"JavaScript run after every request inside; \"\" clears"`
	agentNodeSettings
}

type updateFolderIn struct {
	ID   string  `json:"id" jsonschema:"the folder's id"`
	Name *string `json:"name,omitempty" jsonschema:"a new name"`
	updateFolderFields
}

type moveIn struct {
	ID       string `json:"id" jsonschema:"the request or folder to move"`
	ParentID string `json:"parent_id,omitempty" jsonschema:"the target folder's id; omit (or \"\") for the project root"`
	Position *int   `json:"position,omitempty" jsonschema:"0-based position among the target's folders (for a folder) or requests (for a request); omit for the end"`
}

func (a *App) addTreeTools(s *sdk.Server) {
	mcp.Add(s, "list_tree", "List the open project's folders and requests (ids, names, method, url, parent, order) — no bodies. Requests list after folders inside a parent; order is the position among siblings of the same kind.",
		func(context.Context, noInput) (any, error) {
			t, err := a.loadTree()
			if err != nil {
				return nil, err
			}
			folders := make([]treeFolderOut, 0, len(t.folders))
			for _, f := range t.folders {
				folders = append(folders, treeFolderOut{ID: f.ID, Name: f.Name, ParentID: f.ParentID, Order: f.SortOrder})
			}
			reqs := make([]treeRequestOut, 0, len(t.requests))
			for _, r := range t.requests {
				reqs = append(reqs, treeRequestOut{ID: r.ID, Name: r.Name, Method: r.Method, URL: r.URL, FolderID: r.FolderID, Order: r.SortOrder})
			}
			return map[string]any{"project_id": t.projectID, "folders": folders, "requests": reqs}, nil
		})

	mcp.Add(s, "get_folder", "Get a folder: its name, parent, scripts and its own settings (auth, proxy, follow_redirects, timeout), plus what a request inside it that inherits everything resolves to, and from where.",
		func(_ context.Context, in idIn) (any, error) {
			t, err := a.loadTree()
			if err != nil {
				return nil, err
			}
			f, ok := t.folder(in.ID)
			if !ok {
				return nil, errNotInProject
			}
			g, known := a.cascadeGlobals(t.projectID)
			r, _ := cascade.NewTree(t.folders).Folder(f.ID, g, known)
			return map[string]any{"folder": f, "resolved": resolvedOut(r)}, nil
		})

	mcp.Add(s, "create_folder", "Create a folder (at the root or inside parent_id), optionally with scripts and settings. Saved to the team's server at once.",
		func(_ context.Context, in createFolderIn) (any, error) {
			if err := required("name", in.Name); err != nil {
				return nil, err
			}
			t, err := a.loadTree()
			if err != nil {
				return nil, err
			}
			if in.ParentID != "" {
				if _, ok := t.folder(in.ParentID); !ok {
					return nil, errNotInProject
				}
			}
			r := a.CreateFolder(t.projectID, in.Name, in.ParentID)
			if r.Error != nil {
				return nil, agentErr(r.Error)
			}
			id := r.Data.ID
			defer a.agentChanged(AgentChange{Kinds: []string{"tree"}})
			if err := a.saveFolderFields(id, in.updateFolderFields); err != nil {
				return nil, mcp.Fail("the folder was created (id " + id + ") but its settings were not saved: " + err.Error())
			}
			return map[string]any{"id": id, "name": r.Data.Name}, nil
		})

	mcp.Add(s, "update_folder", "Change a folder: name, pre/post scripts and its cascading settings (auth, proxy, follow_redirects, timeout). Only the given fields change. Saved to the team's server at once.",
		func(_ context.Context, in updateFolderIn) (any, error) {
			t, err := a.loadTree()
			if err != nil {
				return nil, err
			}
			if _, ok := t.folder(in.ID); !ok {
				return nil, errNotInProject
			}
			defer a.agentChanged(AgentChange{Kinds: []string{"tree"}})
			if in.Name != nil {
				if r := a.RenameFolder(in.ID, *in.Name); r.Error != nil {
					return nil, agentErr(r.Error)
				}
			}
			if err := a.saveFolderFields(in.ID, in.updateFolderFields); err != nil {
				return nil, err
			}
			return map[string]any{"updated": in.ID}, nil
		})

	mcp.Add(s, "duplicate_node", "Duplicate a request: creates \"<name> copy\" next to it with the same contents. (Folders cannot be duplicated.)",
		func(_ context.Context, in idIn) (any, error) {
			t, err := a.loadTree()
			if err != nil {
				return nil, err
			}
			if _, ok := t.folder(in.ID); ok {
				return nil, mcp.Fail("folders can't be duplicated — only requests (the app works the same way)")
			}
			if _, ok := t.request(in.ID); !ok {
				return nil, errNotInProject
			}
			r := a.DuplicateRequest(in.ID)
			if r.Error != nil {
				return nil, agentErr(r.Error)
			}
			a.agentChanged(AgentChange{Kinds: []string{"tree"}})
			return map[string]any{"id": r.Data.ID, "name": r.Data.Name}, nil
		})

	mcp.Add(s, "move_node", "Move a request or folder into another folder (or the root) and/or to a position among its siblings.",
		func(_ context.Context, in moveIn) (any, error) {
			t, err := a.loadTree()
			if err != nil {
				return nil, err
			}
			if in.ParentID != "" {
				if _, ok := t.folder(in.ParentID); !ok {
					return nil, mcp.Fail("target folder not found in the open project")
				}
			}
			kind, current, siblings := "", "", []sibling{}
			if f, ok := t.folder(in.ID); ok {
				kind, current = api.NodeFolder, deref(f.ParentID)
				for _, o := range t.folders {
					if deref(o.ParentID) == in.ParentID && o.ID != in.ID {
						siblings = append(siblings, sibling{o.ID, o.SortOrder})
					}
				}
			} else if r, ok := t.request(in.ID); ok {
				kind, current = api.NodeRequest, deref(r.FolderID)
				for _, o := range t.requests {
					if deref(o.FolderID) == in.ParentID && o.ID != in.ID {
						siblings = append(siblings, sibling{o.ID, o.SortOrder})
					}
				}
			} else {
				return nil, errNotInProject
			}
			sort.SliceStable(siblings, func(i, j int) bool { return siblings[i].order < siblings[j].order })
			ids := make([]string, 0, len(siblings)+1)
			for _, sb := range siblings {
				ids = append(ids, sb.id)
			}
			pos := len(ids)
			if in.Position != nil && *in.Position >= 0 && *in.Position < pos {
				pos = *in.Position
			}
			ids = slices.Insert(ids, pos, in.ID)
			if r := a.PlaceNode(kind, t.projectID, in.ID, current, in.ParentID, ids); r.Error != nil {
				return nil, agentErr(r.Error)
			}
			a.agentChanged(AgentChange{Kinds: []string{"tree"}})
			return map[string]any{"moved": in.ID, "parent_id": in.ParentID, "position": pos}, nil
		})

	mcp.Add(s, "delete_node", "Delete a request, or a folder WITH everything inside it. Immediate and permanent for the whole team (no confirmation step) — ask the user before calling this.",
		func(_ context.Context, in idIn) (any, error) {
			t, err := a.loadTree()
			if err != nil {
				return nil, err
			}
			var res EmptyResult
			deleted := []string{in.ID}
			if _, ok := t.folder(in.ID); ok {
				deleted = append(deleted, t.inside(in.ID)...)
				res = a.DeleteFolder(in.ID)
			} else if _, ok := t.request(in.ID); ok {
				res = a.DeleteRequest(in.ID)
			} else {
				return nil, errNotInProject
			}
			if res.Error != nil {
				return nil, agentErr(res.Error)
			}
			a.agentChanged(AgentChange{Kinds: []string{"tree", "examples"}, DeletedIDs: deleted})
			return map[string]any{"deleted": in.ID}, nil
		})
}

type sibling struct {
	id    string
	order int32
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// inside lists every folder and request below folderID (deleted with it).
func (t projectTree) inside(folderID string) []string {
	var out []string
	parents := map[string]bool{folderID: true}
	for changed := true; changed; {
		changed = false
		for _, f := range t.folders {
			if !parents[f.ID] && parents[deref(f.ParentID)] {
				parents[f.ID], changed = true, true
				out = append(out, f.ID)
			}
		}
	}
	for _, r := range t.requests {
		if parents[deref(r.FolderID)] {
			out = append(out, r.ID)
		}
	}
	return out
}

// saveFolderFields applies scripts + settings in ONE PATCH (SaveFolderSettings,
// as the folder Settings… modal does). Nothing given → nothing sent.
func (a *App) saveFolderFields(id string, in updateFolderFields) error {
	if in.PreScript == nil && in.PostScript == nil && in.FollowRedirects == nil && in.Auth == nil && in.Proxy == nil && in.Timeout == nil {
		return nil
	}
	t, err := a.loadTree()
	if err != nil {
		return err
	}
	f, ok := t.folder(id)
	if !ok {
		return errNotInProject
	}
	saved := FolderSettingsInput{FollowRedirects: f.FollowRedirects, Auth: f.Auth, PreScript: f.PreScript, PostScript: f.PostScript,
		Proxy: f.Proxy, Timeout: f.Timeout}
	next := saved
	if in.PreScript != nil {
		next.PreScript = *in.PreScript
	}
	if in.PostScript != nil {
		next.PostScript = *in.PostScript
	}
	if in.FollowRedirects != nil {
		next.FollowRedirects = *in.FollowRedirects
	}
	if in.Auth != nil {
		next.Auth = in.Auth.apply(f.Auth)
	}
	if in.Proxy != nil {
		next.Proxy = in.Proxy.node()
	}
	if in.Timeout != nil {
		next.Timeout = in.Timeout.node()
	}
	if r := a.SaveFolderSettings(id, saved, next); r.Error != nil {
		return agentErr(r.Error)
	}
	return nil
}

// ---- requests ----

type valueSource struct {
	Value  any    `json:"value"`
	Source string `json:"source"`
}

// resolvedOut is the cascade as an agent reads it: each value with where it comes from.
func resolvedOut(r cascade.Resolved) map[string]valueSource {
	proxy := any(nil)
	if r.ProxyID != "" {
		proxy = r.ProxyID
	}
	auth := any(nil)
	if r.Auth != nil {
		auth = *r.Auth
	}
	return map[string]valueSource{
		"follow_redirects": {r.FollowRedirects, r.FollowSource.Label()},
		"auth":             {auth, r.AuthSource.Label()},
		"proxy_id":         {proxy, r.ProxySource.Label()},
		"timeout_ms":       {r.TimeoutMs, r.TimeoutSource.Label()},
	}
}

type agentRow struct {
	Key     string `json:"key" jsonschema:"the name"`
	Value   string `json:"value,omitempty" jsonschema:"the value; {{variables}} allowed"`
	Enabled *bool  `json:"enabled,omitempty" jsonschema:"default true; false keeps the row but does not send it"`
}

func rows(in []agentRow) []api.KeyValue {
	out := make([]api.KeyValue, 0, len(in))
	for _, r := range in {
		on := r.Enabled == nil || *r.Enabled
		out = append(out, api.KeyValue{Key: r.Key, Value: r.Value, Enabled: on})
	}
	return out
}

type agentBody struct {
	Type        string     `json:"type" jsonschema:"none | raw | form (application/x-www-form-urlencoded) | multipart (form-data: text fields only; file fields are chosen in the app and kept)"`
	ContentType string     `json:"content_type,omitempty" jsonschema:"raw only, e.g. application/json"`
	Content     *string    `json:"content,omitempty" jsonschema:"raw only: the body text; {{variables}} allowed"`
	Fields      []agentRow `json:"fields,omitempty" jsonschema:"form / multipart: the fields (replace the existing ones of that type)"`
}

func (b *agentBody) apply(cur api.RequestBody) api.RequestBody {
	cur.Type = b.Type
	if b.ContentType != "" {
		cur.ContentType = b.ContentType
	}
	if b.Content != nil {
		cur.Content = *b.Content
	}
	switch {
	case b.Fields == nil:
	case b.Type == api.BodyForm:
		cur.Fields = rows(b.Fields)
	case b.Type == api.BodyMultipart:
		parts := []api.MultipartField{}
		for _, r := range rows(b.Fields) {
			parts = append(parts, api.MultipartField{Key: r.Key, Kind: api.PartText, Value: r.Value, Enabled: r.Enabled})
		}
		for _, p := range cur.Parts { // files are chosen in the app (local paths): kept
			if p.Kind == api.PartFile {
				parts = append(parts, p)
			}
		}
		cur.Parts = parts
	}
	return cur
}

// requestFields are what create_request / update_request may set; nil = unchanged.
type requestFields struct {
	Method         *string    `json:"method,omitempty" jsonschema:"GET | POST | PUT | PATCH | DELETE | HEAD | OPTIONS"`
	URL            *string    `json:"url,omitempty" jsonschema:"the URL; {{variables}} allowed, e.g. {{BASE_URL}}/users"`
	QueryParams    []agentRow `json:"query_params,omitempty" jsonschema:"replaces every query param row"`
	Headers        []agentRow `json:"headers,omitempty" jsonschema:"replaces every header row"`
	Body           *agentBody `json:"body,omitempty"`
	PreScript      *string    `json:"pre_script,omitempty" jsonschema:"JavaScript run before the send (gm API); \"\" clears"`
	PostScript     *string    `json:"post_script,omitempty" jsonschema:"JavaScript run after the response; \"\" clears"`
	ResponseFilter *string    `json:"response_filter,omitempty" jsonschema:"jq query the app applies to responses; \"\" clears"`
	agentNodeSettings
}

type createRequestIn struct {
	Name     string `json:"name" jsonschema:"the request's name"`
	FolderID string `json:"folder_id,omitempty" jsonschema:"the folder to create it in; omit for the project root"`
	requestFields
}

type updateRequestIn struct {
	ID   string  `json:"id" jsonschema:"the request's id"`
	Name *string `json:"name,omitempty" jsonschema:"a new name"`
	requestFields
}

// requestInProject loads a request and checks it belongs to the open project.
func (a *App) requestInProject(id string) (api.Request, string, error) {
	pid, err := a.agentProject()
	if err != nil {
		return api.Request{}, "", err
	}
	r := a.GetRequest(id)
	if r.Error != nil {
		return api.Request{}, "", agentErr(r.Error)
	}
	if r.Data.ProjectID != pid {
		return api.Request{}, "", errNotInProject
	}
	return *r.Data, pid, nil
}

// applyRequestFields saves the fields through the same calls as the editor:
// SaveRequest (the autosave PATCH, its validation and auth memory) and the
// Settings tab's own setters.
func (a *App) applyRequestFields(id string, name *string, in requestFields) error {
	cur, _, err := a.requestInProject(id)
	if err != nil {
		return err
	}
	base := cur.Draft()
	draft := base
	draft.Headers = slices.Clone(base.Headers)
	draft.QueryParams = slices.Clone(base.QueryParams)
	if in.Method != nil {
		draft.Method = strings.ToUpper(strings.TrimSpace(*in.Method))
	}
	if in.URL != nil {
		draft.URL = *in.URL
	}
	if in.QueryParams != nil {
		draft.QueryParams = rows(in.QueryParams)
	}
	if in.Headers != nil {
		draft.Headers = rows(in.Headers)
	}
	if in.Body != nil {
		draft.Body = in.Body.apply(base.Body)
	}
	if in.Auth != nil {
		draft.Auth = in.Auth.apply(base.Auth)
	}
	if in.PreScript != nil {
		draft.PreScript = *in.PreScript
	}
	if in.PostScript != nil {
		draft.PostScript = *in.PostScript
	}
	if in.ResponseFilter != nil {
		draft.ResponseFilter = *in.ResponseFilter
	}
	if r := a.SaveRequest(id, base, draft); r.Error != nil {
		return agentErr(r.Error)
	}
	if name != nil {
		if r := a.UpdateRequest(id, api.RequestPatch{Name: name}); r.Error != nil {
			return agentErr(r.Error)
		}
	}
	if in.FollowRedirects != nil {
		if r := a.SetRequestFollowRedirects(id, *in.FollowRedirects); r.Error != nil {
			return agentErr(r.Error)
		}
	}
	if in.Proxy != nil {
		n := in.Proxy.node()
		if r := a.SetRequestProxy(id, n.Mode, deref(n.ProxyID)); r.Error != nil {
			return agentErr(r.Error)
		}
	}
	if in.Timeout != nil {
		n := in.Timeout.node()
		ms := int64(0)
		if n.TimeoutMs != nil {
			ms = *n.TimeoutMs
		}
		if r := a.SetRequestTimeout(id, n.Mode, ms); r.Error != nil {
			return agentErr(r.Error)
		}
	}
	return nil
}

func (a *App) addRequestTools(s *sdk.Server) {
	mcp.Add(s, "get_request", "Get a request as stored ({{variables}} untouched): method, url, query params, headers, body, auth, scripts, jq filter and its own settings, plus the RESOLVED cascade (follow_redirects, auth, proxy, timeout) with where each value comes from.",
		func(_ context.Context, in idIn) (any, error) {
			r, pid, err := a.requestInProject(in.ID)
			if err != nil {
				return nil, err
			}
			f := a.ListFolders(pid)
			if f.Error != nil {
				return nil, agentErr(f.Error)
			}
			g, known := a.cascadeGlobals(pid)
			res := cascade.NewTree(f.Data).Request(requestLevel(r.ID, r.Name, r.RequestSummary, r.Auth), r.FolderID, g, known)
			return map[string]any{"request": r, "resolved": resolvedOut(res)}, nil
		})

	mcp.Add(s, "create_request", "Create a request (at the root or in folder_id) with any of its fields. Saved to the team's server at once.",
		func(_ context.Context, in createRequestIn) (any, error) {
			if err := required("name", in.Name); err != nil {
				return nil, err
			}
			t, err := a.loadTree()
			if err != nil {
				return nil, err
			}
			if in.FolderID != "" {
				if _, ok := t.folder(in.FolderID); !ok {
					return nil, mcp.Fail("folder not found in the open project")
				}
			}
			r := a.CreateRequest(t.projectID, in.Name, in.FolderID)
			if r.Error != nil {
				return nil, agentErr(r.Error)
			}
			id := r.Data.ID
			defer a.agentChanged(AgentChange{Kinds: []string{"tree"}, RequestIDs: []string{id}})
			if err := a.applyRequestFields(id, nil, in.requestFields); err != nil {
				var te *mcp.ToolError
				msg := err.Error()
				if errors.As(err, &te) {
					msg = te.Message
				}
				return nil, mcp.Fail("the request was created (id " + id + ") but not all fields were saved: " + msg)
			}
			return map[string]any{"id": id, "name": in.Name}, nil
		})

	mcp.Add(s, "update_request", "Change a request. Partial: only the given fields change (query_params / headers / body fields replace that list as a whole; auth changes only the given auth fields). Saved to the team's server at once; an open tab in the app reloads.",
		func(_ context.Context, in updateRequestIn) (any, error) {
			if err := required("id", in.ID); err != nil {
				return nil, err
			}
			err := a.applyRequestFields(in.ID, in.Name, in.requestFields)
			if !errors.Is(err, errNotSignedIn) && !errors.Is(err, errNotInProject) {
				a.agentChanged(AgentChange{Kinds: []string{"tree"}, RequestIDs: []string{in.ID}})
			}
			if err != nil {
				return nil, err
			}
			return map[string]any{"updated": in.ID}, nil
		})
}
