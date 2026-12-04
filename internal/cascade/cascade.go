// Package cascade resolves a request's cascading settings (follow redirects,
// auth, proxy, timeout) and its folder script chain in Go, for callers that
// have no UI: the agent (MCP) tools send and describe requests without the
// frontend.
//
// It is a MIRROR of frontend/src/settingsResolver.ts + scriptChain.ts (the UI
// resolves the same values live over the tree store); the rules are the same
// and the tests use the same cases (cascade_test.go ↔ the TS test matrices).
// Change both together.
//
// Values at each level (the request, then its folders bottom-up):
//   - follow_redirects: on/off → that value; "global" → the global value, stop;
//     inherit → next folder; past the root → global.
//   - auth: bearer/basic/api_key/jwt → that node's config, stop; none → no auth,
//     stop; inherit → next folder; past the root → no auth ("nothing set in parents").
//   - proxy: proxy + a known id → that proxy, stop; proxy + unknown/deleted id →
//     inherit; none → direct, stop; global → the global default, stop; inherit →
//     next folder; past the root → the global default (none / an unknown id = direct).
//   - timeout: custom + ms in range → that value, stop; global → the global
//     default, stop; inherit (or custom without a valid ms) → next folder;
//     past the root → the global default.
package cascade

import (
	"ghostman/internal/api"
)

// Source says where a resolved value comes from.
type Source struct {
	Kind     string `json:"kind"` // "node" | "global" | "default"
	NodeKind string `json:"node_kind,omitempty"`
	ID       string `json:"id,omitempty"`
	Name     string `json:"name,omitempty"`
}

// Label is the UI's wording (settingsResolver.sourceLabel): "this request",
// "from folder ‘api’", "global", "nothing set in parents".
func (s Source) Label() string {
	switch s.Kind {
	case "global":
		return "global"
	case "default":
		return "nothing set in parents"
	}
	if s.NodeKind == "folder" {
		return "from folder ‘" + s.Name + "’"
	}
	return "this request"
}

// TimeoutSource is the wording of the engine's timeout error (timeoutSettings.errorSource):
// "set on this request", "set on folder 'x'", "global default".
func (s Source) TimeoutSource() string {
	if s.Kind == "node" {
		if s.NodeKind == "folder" {
			return "set on folder '" + s.Name + "'"
		}
		return "set on this request"
	}
	return "global default"
}

// Globals are this machine's global values (local settings).
type Globals struct {
	FollowRedirects bool
	ProxyDefault    string // "none" or a proxy id
	TimeoutSeconds  int
}

// Level is one node of the chain: the request or a folder.
type Level struct {
	ID, Kind, Name  string // Kind: "request" | "folder"
	FollowRedirects string
	Auth            api.Auth
	Proxy           api.NodeProxy
	Timeout         api.NodeTimeout
}

// ScriptFolder is one folder of the script chain, outermost first.
type ScriptFolder struct {
	Name, PreScript, PostScript string
}

// Resolved is everything a send needs from the cascade.
type Resolved struct {
	FollowRedirects bool           `json:"follow_redirects"`
	FollowSource    Source         `json:"follow_redirects_source"`
	Auth            *api.Auth      `json:"auth"` // nil = no auth
	AuthSource      Source         `json:"auth_source"`
	ProxyID         string         `json:"proxy_id"` // "" = direct
	ProxySource     Source         `json:"proxy_source"`
	TimeoutMs       int64          `json:"timeout_ms"`
	TimeoutSource   Source         `json:"timeout_source"`
	Scripts         []ScriptFolder `json:"-"`
}

func nodeSource(l Level) Source {
	return Source{Kind: "node", NodeKind: l.Kind, ID: l.ID, Name: l.Name}
}

var global = Source{Kind: "global"}

// Follow resolves follow_redirects.
func Follow(chain []Level, g bool) (bool, Source) {
	for _, l := range chain {
		switch l.FollowRedirects {
		case "global":
			return g, global
		case "on":
			return true, nodeSource(l)
		case "off":
			return false, nodeSource(l)
		}
	}
	return g, global
}

var explicitAuth = map[string]bool{api.AuthBearer: true, api.AuthBasic: true, api.AuthAPIKey: true, api.AuthJWT: true}

// Auth resolves the effective auth config (nil = no auth).
func Auth(chain []Level) (*api.Auth, Source) {
	for _, l := range chain {
		t := l.Auth.Type
		if t == api.AuthNone {
			return nil, nodeSource(l)
		}
		if explicitAuth[t] {
			a := l.Auth
			return &a, nodeSource(l)
		}
	}
	return nil, Source{Kind: "default"}
}

// Proxy resolves the proxy id ("" = direct); known says whether an id is one of the project's proxies.
func Proxy(chain []Level, globalDefault string, known func(string) bool) (string, Source) {
	def := ""
	if globalDefault != "" && globalDefault != "none" && known(globalDefault) {
		def = globalDefault
	}
	for _, l := range chain {
		switch l.Proxy.Mode {
		case "none":
			return "", nodeSource(l)
		case "global":
			return def, global
		case "proxy":
			if l.Proxy.ProxyID != nil && known(*l.Proxy.ProxyID) {
				return *l.Proxy.ProxyID, nodeSource(l)
			}
		}
	}
	return def, global
}

// Timeout resolves the overall send deadline in ms.
func Timeout(chain []Level, globalSeconds int) (int64, Source) {
	def := int64(globalSeconds) * 1000
	for _, l := range chain {
		switch l.Timeout.Mode {
		case api.TimeoutModeGlobal:
			return def, global
		case api.TimeoutModeCustom:
			if ms := l.Timeout.TimeoutMs; ms != nil && *ms >= api.TimeoutMinMs && *ms <= api.TimeoutMaxMs {
				return *ms, nodeSource(l)
			}
		}
	}
	return def, global
}

// Tree is a project's folders by id (the folder list as the server returns it).
type Tree map[string]api.Folder

// NewTree indexes a folder list.
func NewTree(folders []api.Folder) Tree {
	t := make(Tree, len(folders))
	for _, f := range folders {
		t[f.ID] = f
	}
	return t
}

// Ancestors are the folders above parentID's level, nearest first (parentID
// itself first). A broken parent loop stops the walk.
func (t Tree) Ancestors(parentID *string) []api.Folder {
	var out []api.Folder
	seen := map[string]bool{}
	for parentID != nil && !seen[*parentID] {
		seen[*parentID] = true
		f, ok := t[*parentID]
		if !ok {
			break
		}
		out = append(out, f)
		parentID = f.ParentID
	}
	return out
}

// FolderLevel is a folder as a chain level.
func FolderLevel(f api.Folder) Level {
	return Level{ID: f.ID, Kind: "folder", Name: f.Name, FollowRedirects: f.FollowRedirects, Auth: f.Auth, Proxy: f.Proxy, Timeout: f.Timeout}
}

// Request resolves everything for a request (own values in self, Kind "request")
// inside folderID. known reports the project's proxy ids.
func (t Tree) Request(self Level, folderID *string, g Globals, known func(string) bool) Resolved {
	folders := t.Ancestors(folderID)
	return resolve(self, folders, g, known)
}

// Folder resolves what a folder's own settings make of a request that inherits
// everything inside it (get_folder: the folder's effective values).
func (t Tree) Folder(id string, g Globals, known func(string) bool) (Resolved, bool) {
	f, ok := t[id]
	if !ok {
		return Resolved{}, false
	}
	return resolve(FolderLevel(f), t.Ancestors(f.ParentID), g, known), true
}

func resolve(self Level, folders []api.Folder, g Globals, known func(string) bool) Resolved {
	chain := []Level{self}
	for _, f := range folders {
		chain = append(chain, FolderLevel(f))
	}
	var r Resolved
	r.FollowRedirects, r.FollowSource = Follow(chain, g.FollowRedirects)
	r.Auth, r.AuthSource = Auth(chain)
	r.ProxyID, r.ProxySource = Proxy(chain, g.ProxyDefault, known)
	r.TimeoutMs, r.TimeoutSource = Timeout(chain, g.TimeoutSeconds)
	r.Scripts = make([]ScriptFolder, 0, len(folders))
	for i := len(folders) - 1; i >= 0; i-- { // outermost first
		f := folders[i]
		r.Scripts = append(r.Scripts, ScriptFolder{Name: f.Name, PreScript: f.PreScript, PostScript: f.PostScript})
	}
	return r
}
