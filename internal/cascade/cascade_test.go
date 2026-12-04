package cascade

import (
	"testing"

	"ghostman/internal/api"
)

// The cases mirror the TS matrices (settingsResolver / proxySettings /
// timeoutSettings / auth tests): the two resolvers must agree.

func lvl(id, kind string) Level { return Level{ID: id, Kind: kind, Name: id} }
func strp(s string) *string     { return &s }
func i64(n int64) *int64        { return &n }

func TestFollow(t *testing.T) {
	req := func(v string) Level { l := lvl("req", "request"); l.FollowRedirects = v; return l }
	fol := func(id, v string) Level { l := lvl(id, "folder"); l.FollowRedirects = v; return l }
	cases := []struct {
		name  string
		chain []Level
		g     bool
		want  bool
		label string
	}{
		{"own on", []Level{req("on"), fol("api", "off")}, false, true, "this request"},
		{"global stops", []Level{req("global"), fol("api", "off")}, true, true, "global"},
		{"inherit to folder", []Level{req("inherit"), fol("api", "off")}, true, false, "from folder ‘api’"},
		{"chain end", []Level{req("inherit"), fol("api", "inherit")}, false, false, "global"},
		{"unknown is inherit", []Level{req("sideways"), fol("api", "on")}, false, true, "from folder ‘api’"},
	}
	for _, c := range cases {
		v, s := Follow(c.chain, c.g)
		if v != c.want || s.Label() != c.label {
			t.Errorf("%s: %v %q", c.name, v, s.Label())
		}
	}
}

func TestAuth(t *testing.T) {
	req := func(typ string) Level { l := lvl("req", "request"); l.Auth = api.Auth{Type: typ}; return l }
	fol := func(id, typ, tok string) Level {
		l := lvl(id, "folder")
		l.Auth = api.Auth{Type: typ, BearerToken: tok}
		return l
	}
	if a, s := Auth([]Level{req("basic"), fol("api", "bearer", "x")}); a == nil || a.Type != "basic" || s.Label() != "this request" {
		t.Fatal("own wins", a, s)
	}
	if a, s := Auth([]Level{req("none"), fol("api", "bearer", "x")}); a != nil || s.Label() != "this request" {
		t.Fatal("none stops", a, s)
	}
	if a, s := Auth([]Level{req("inherit"), fol("v2", "inherit", ""), fol("api", "bearer", "{{T}}")}); a == nil || a.BearerToken != "{{T}}" || s.Label() != "from folder ‘api’" {
		t.Fatal("inherit walks", a, s)
	}
	if a, s := Auth([]Level{req("inherit")}); a != nil || s.Label() != "nothing set in parents" {
		t.Fatal("default", a, s)
	}
}

func TestProxy(t *testing.T) {
	known := func(id string) bool { return id == "corp" || id == "squid" }
	req := func(mode string, id *string) Level {
		l := lvl("req", "request")
		l.Proxy = api.NodeProxy{Mode: mode, ProxyID: id}
		return l
	}
	fol := func(id, mode string, pid *string) Level {
		l := lvl(id, "folder")
		l.Proxy = api.NodeProxy{Mode: mode, ProxyID: pid}
		return l
	}
	cases := []struct {
		name   string
		chain  []Level
		global string
		want   string
		label  string
	}{
		{"own proxy", []Level{req("proxy", strp("squid")), fol("api", "none", nil)}, "corp", "squid", "this request"},
		{"none stops", []Level{req("none", nil), fol("api", "proxy", strp("corp"))}, "corp", "", "this request"},
		{"global stops", []Level{req("global", nil), fol("api", "proxy", strp("squid"))}, "corp", "corp", "global"},
		{"inherit to folder", []Level{req("inherit", nil), fol("api", "proxy", strp("corp"))}, "none", "corp", "from folder ‘api’"},
		{"chain end", []Level{req("inherit", nil), fol("api", "inherit", nil)}, "squid", "squid", "global"},
		{"deleted proxy is inherit", []Level{req("proxy", strp("gone")), fol("api", "proxy", strp("corp"))}, "none", "corp", "from folder ‘api’"},
		{"deleted global reads none", []Level{req("global", nil)}, "gone", "", "global"},
	}
	for _, c := range cases {
		v, s := Proxy(c.chain, c.global, known)
		if v != c.want || s.Label() != c.label {
			t.Errorf("%s: %q %q", c.name, v, s.Label())
		}
	}
}

func TestTimeout(t *testing.T) {
	req := func(mode string, ms *int64) Level {
		l := lvl("req", "request")
		l.Timeout = api.NodeTimeout{Mode: mode, TimeoutMs: ms}
		return l
	}
	fol := func(id, mode string, ms *int64) Level {
		l := lvl(id, "folder")
		l.Timeout = api.NodeTimeout{Mode: mode, TimeoutMs: ms}
		return l
	}
	cases := []struct {
		name   string
		chain  []Level
		global int
		want   int64
		source string
	}{
		{"own custom", []Level{req("custom", i64(2000)), fol("slow", "custom", i64(60000))}, 30, 2000, "set on this request"},
		{"global stops", []Level{req("global", nil), fol("slow", "custom", i64(60000))}, 3, 3000, "global default"},
		{"inherit to folder", []Level{req("inherit", nil), fol("slow-reports", "custom", i64(5000))}, 30, 5000, "set on folder 'slow-reports'"},
		{"folder global stops", []Level{req("inherit", nil), fol("inner", "global", nil), fol("outer", "custom", i64(90000))}, 10, 10000, "global default"},
		{"chain end", []Level{req("inherit", nil)}, 45, 45000, "global default"},
		{"custom without value", []Level{req("custom", nil), fol("api", "custom", i64(7000))}, 30, 7000, "set on folder 'api'"},
		{"custom out of range", []Level{req("custom", i64(999))}, 30, 30000, "global default"},
	}
	for _, c := range cases {
		v, s := Timeout(c.chain, c.global)
		if v != c.want || s.TimeoutSource() != c.source {
			t.Errorf("%s: %d %q", c.name, v, s.TimeoutSource())
		}
	}
}

func TestRequestInTree(t *testing.T) {
	outer := api.Folder{ID: "o", Name: "outer", PreScript: "o-pre", Timeout: api.NodeTimeout{Mode: "custom", TimeoutMs: i64(60000)}}
	inner := api.Folder{ID: "i", Name: "inner", ParentID: strp("o"), PostScript: "i-post", Auth: api.Auth{Type: "bearer", BearerToken: "{{T}}"}}
	tree := NewTree([]api.Folder{outer, inner})
	self := Level{ID: "r", Kind: "request", Name: "R", Auth: api.Auth{Type: "inherit"}}
	r := tree.Request(self, strp("i"), Globals{FollowRedirects: true, ProxyDefault: "none", TimeoutSeconds: 30}, func(string) bool { return false })
	if r.TimeoutMs != 60000 || r.TimeoutSource.TimeoutSource() != "set on folder 'outer'" || r.Auth == nil || r.AuthSource.Label() != "from folder ‘inner’" ||
		!r.FollowRedirects || r.ProxyID != "" {
		t.Fatalf("%+v", r)
	}
	if len(r.Scripts) != 2 || r.Scripts[0].Name != "outer" || r.Scripts[1].PostScript != "i-post" {
		t.Fatalf("scripts outermost first: %+v", r.Scripts)
	}
	// A parent loop never hangs.
	loop := NewTree([]api.Folder{{ID: "a", ParentID: strp("b")}, {ID: "b", ParentID: strp("a")}})
	if got := loop.Ancestors(strp("a")); len(got) != 2 {
		t.Fatal(got)
	}
}
