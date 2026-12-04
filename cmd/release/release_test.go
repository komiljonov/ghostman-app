package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"ghostman/internal/updater"
)

const changelog = `# Changelog

## 1.4.0 — 2026-12-04

- **Tunnels** forward to localhost.
- Faster sends.

## 1.3.0 — 2026-11-01

- Older things.
`

func TestChangelogSection(t *testing.T) {
	notes, err := ChangelogSection(changelog, "1.4.0")
	if err != nil || notes != "- **Tunnels** forward to localhost.\n- Faster sends." {
		t.Fatalf("1.4.0: %q %v", notes, err)
	}
	if notes, _ := ChangelogSection(changelog, "1.3.0"); notes != "- Older things." {
		t.Fatalf("1.3.0: %q", notes)
	}
	if _, err := ChangelogSection(changelog, "1.5.0"); err == nil || !strings.Contains(err.Error(), "no section for 1.5.0") {
		t.Fatalf("missing: %v", err)
	}
	if _, err := ChangelogSection("## 1.4.0 — x\n\n## 1.3.0\n- a", "1.4.0"); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty: %v", err)
	}
	if _, err := ChangelogSection("## 1.4.01 — x\n- a", "1.4.0"); err == nil {
		t.Fatal("1.4.01 is not 1.4.0")
	}
}

func TestDiscoverAssets(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"ghostman-windows-amd64.exe", "ghostman-linux-amd64", "ghostman-linux-arm64", "ghostman-windows-amd64",
		"ghostman-linux-amd64.exe", "ghostman-plan9-amd64", "README.txt", "Ghostman-darwin-universal"} {
		_ = os.WriteFile(filepath.Join(dir, n), []byte(n), 0o600)
	}
	assets, err := DiscoverAssets(dir)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, a := range assets {
		keys = append(keys, a.Key())
	}
	if strings.Join(keys, ",") != "linux_amd64,linux_arm64,windows_amd64" {
		t.Fatalf("assets = %v", keys)
	}
}

func TestLoadSigningKey(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	b64 := base64.StdEncoding.EncodeToString(priv)
	if k, err := LoadSigningKey(b64); err != nil || !bytes.Equal(k, priv) {
		t.Fatal("inline key")
	}
	path := filepath.Join(t.TempDir(), "k")
	_ = os.WriteFile(path, []byte(b64+"\n"), 0o600)
	if k, err := LoadSigningKey(path); err != nil || !bytes.Equal(k, priv) {
		t.Fatal("key file")
	}
	if k, err := LoadSigningKey(base64.StdEncoding.EncodeToString(priv.Seed())); err != nil || !bytes.Equal(k, priv) {
		t.Fatal("seed")
	}
	for _, bad := range []string{"", "not base64!", base64.StdEncoding.EncodeToString([]byte("short"))} {
		if _, err := LoadSigningKey(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// fakeReleases is the server's release API: list + add-only publish.
type fakeReleases struct {
	mu       sync.Mutex
	releases map[string]map[string]bool
	notes    map[string]string
	posts    []string
}

func (f *fakeReleases) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/releases":
			var out []map[string]any
			for v, assets := range f.releases {
				var as []map[string]string
				for k := range assets {
					p := strings.SplitN(k, "_", 2)
					as = append(as, map[string]string{"os": p[0], "arch": p[1]})
				}
				out = append(out, map[string]any{"version": v, "assets": as})
			}
			_ = json.NewEncoder(w).Encode(out)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/admin/releases":
			if r.Header.Get("Authorization") != "Bearer tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if err := r.ParseMultipartForm(32 << 20); err != nil {
				t.Error(err)
				return
			}
			v := r.FormValue("version")
			var got []string
			for k := range r.MultipartForm.File {
				key := strings.TrimPrefix(k, "asset_")
				if r.FormValue("sig_"+key) == "" {
					t.Errorf("no signature for %s", key)
				}
				got = append(got, key)
			}
			if f.releases[v] == nil {
				f.releases[v] = map[string]bool{}
				f.notes[v] = r.FormValue("notes")
			} else if r.FormValue("notes") != "" {
				w.WriteHeader(http.StatusConflict)
				return
			}
			for _, k := range got {
				f.releases[v][k] = true
			}
			f.posts = append(f.posts, v+":"+strings.Join(got, ","))
			w.WriteHeader(http.StatusCreated)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestPublishAddOnly(t *testing.T) {
	f := &fakeReleases{releases: map[string]map[string]bool{}, notes: map[string]string{}}
	srv := f.server(t)
	s := Server{Base: srv.URL, Token: "tok", HTTP: srv.Client()}
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "ghostman-windows-amd64.exe"), []byte("win"), 0o600)
	assets, _ := DiscoverAssets(dir)

	res, err := PublishAll(context.Background(), s, "1.4.0", changelog, assets, key)
	if err != nil || !res.New || strings.Join(res.Published, ",") != "windows_amd64" {
		t.Fatalf("first: %+v %v", res, err)
	}
	if !strings.Contains(f.notes["1.4.0"], "Tunnels") {
		t.Fatalf("notes = %q", f.notes["1.4.0"])
	}
	// Second run (the Linux job): only the missing platform, no notes.
	_ = os.WriteFile(filepath.Join(dir, "ghostman-linux-amd64"), []byte("lin"), 0o600)
	assets, _ = DiscoverAssets(dir)
	res, err = PublishAll(context.Background(), s, "1.4.0", changelog, assets, key)
	if err != nil || res.New || strings.Join(res.Published, ",") != "linux_amd64" || strings.Join(res.Skipped, ",") != "windows_amd64" {
		t.Fatalf("second: %+v %v", res, err)
	}
	// Nothing to add: success, no request.
	res, err = PublishAll(context.Background(), s, "1.4.0", changelog, assets, key)
	if err != nil || len(res.Published) != 0 || len(f.posts) != 2 {
		t.Fatalf("third: %+v %v posts %v", res, err, f.posts)
	}
	var out bytes.Buffer
	report(&out, "1.4.0", res)
	if !strings.Contains(out.String(), "Nothing to add") {
		t.Fatal(out.String())
	}
	// No changelog section: refused before any upload.
	if _, err := PublishAll(context.Background(), s, "1.5.0", changelog, assets, key); err == nil || len(f.posts) != 2 {
		t.Fatalf("no section: %v", err)
	}
}

func TestTagRefusals(t *testing.T) {
	ok := RepoState{Branch: "main", Version: "1.4.0", Latest: "1.3.0"}
	if p := TagProblems(ok); len(p) != 0 {
		t.Fatalf("ok: %v", p)
	}
	cases := map[string]RepoState{
		"uncommitted":    {Dirty: true, Branch: "main", Version: "1.4.0"},
		"not on main":    {Branch: "feature/x", Version: "1.4.0"},
		"behind origin":  {Branch: "main", Behind: 2, Version: "1.4.0"},
		"not a version":  {Branch: "main", Version: "1.4"},
		"not newer":      {Branch: "main", Version: "1.3.0", Latest: "1.3.0"},
		"could not ask":  {Branch: "main", Version: "1.4.0", LatestErr: errors.New("offline")},
		"no section for": {Branch: "main", Version: "1.4.0", ChangelogError: errors.New("CHANGELOG.md has no section for 1.4.0")},
	}
	for want, st := range cases {
		p := TagProblems(st)
		if len(p) != 1 || !strings.Contains(p[0], want) {
			t.Errorf("%s: %v", want, p)
		}
	}
}

func TestTagDryRunChangesNothing(t *testing.T) {
	var gitCalls []string
	gitRun = func(args ...string) (string, error) {
		gitCalls = append(gitCalls, strings.Join(args, " "))
		return "git@github.com:komiljonov/ghostman-app.git", nil
	}
	gather = func(context.Context, Server, options) RepoState {
		return RepoState{Branch: "main", Version: "1.4.0", Latest: "1.3.0"}
	}
	defer func() { gitRun, gather = git, gatherState }()
	var out bytes.Buffer
	if err := run([]string{"tag", "--version", "1.4.0", "--dry-run"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "DRY RUN — would create and push tag v1.4.0") || strings.Contains(strings.Join(gitCalls, ";"), "tag -a") {
		t.Fatalf("out %q git %v", out.String(), gitCalls)
	}
	// A refused check: nothing tagged either.
	gather = func(context.Context, Server, options) RepoState {
		return RepoState{Dirty: true, Branch: "main", Version: "1.4.0"}
	}
	if err := run([]string{"tag", "--version", "1.4.0"}, &out); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatalf("dirty: %v", err)
	}
	if strings.Contains(strings.Join(gitCalls, ";"), "tag -a") {
		t.Fatal("tagged despite a failed check")
	}
	if u := ActionsURL("git@github.com:komiljonov/ghostman-app.git"); u != "https://github.com/komiljonov/ghostman-app/actions" {
		t.Fatal(u)
	}
}

const withUnreleased = `# Changelog

Intro.

## Unreleased

- Request timeouts: set a default in Settings, or override per folder or request.

## 1.3.0 — 2026-11-01

- Older things.
`

func TestPromoteUnreleased(t *testing.T) {
	text, heading, err := PromoteUnreleased(withUnreleased, "1.4.0", "2026-12-04")
	if err != nil || heading != "## 1.4.0 — 2026-12-04" {
		t.Fatalf("%q %v", heading, err)
	}
	want := "# Changelog\n\nIntro.\n\n## Unreleased\n\n## 1.4.0 — 2026-12-04\n\n" +
		"- Request timeouts: set a default in Settings, or override per folder or request.\n\n## 1.3.0 — 2026-11-01\n\n- Older things.\n"
	if text != want {
		t.Fatalf("got\n%s", text)
	}
	if notes, err := ChangelogSection(text, "1.4.0"); err != nil || !strings.HasPrefix(notes, "- Request timeouts") {
		t.Fatalf("section: %q %v", notes, err)
	}
	// The fresh Unreleased is empty: a second promotion is refused.
	if _, _, err := PromoteUnreleased(text, "1.5.0", "2026-12-05"); err == nil || !strings.Contains(err.Error(), "no entries") {
		t.Fatalf("empty: %v", err)
	}
	if _, _, err := PromoteUnreleased(changelog, "1.5.0", "2026-12-05"); err == nil || !strings.Contains(err.Error(), "no \"## Unreleased\"") {
		t.Fatalf("missing: %v", err)
	}
	// CRLF files keep their line endings.
	crlf := strings.ReplaceAll(withUnreleased, "\n", "\r\n")
	text, _, err = PromoteUnreleased(crlf, "1.4.0", "2026-12-04")
	if err != nil || strings.Contains(strings.ReplaceAll(text, "\r\n", ""), "\n") {
		t.Fatalf("crlf: %q %v", text, err)
	}
}

// task new_release through gatherState + tag, with git and the server faked.
func TestTagChangelogPromotion(t *testing.T) {
	dir := t.TempDir()
	cl := filepath.Join(dir, "CHANGELOG.md")
	var gitCalls []string
	gitRun = func(args ...string) (string, error) {
		gitCalls = append(gitCalls, strings.Join(args, " "))
		return "git@github.com:komiljonov/ghostman-app.git", nil
	}
	origToday := today
	today = func() string { return "2026-12-04" }
	// Only the changelog part of the real gatherState; the repo checks pass.
	gather = func(ctx context.Context, s Server, o options) RepoState {
		st := gatherState(ctx, s, o)
		st.Dirty, st.Branch, st.Behind, st.Latest, st.LatestErr = false, "main", 0, "1.3.0", nil
		return st
	}
	defer func() { gitRun, gather, today = git, gatherState, origToday }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) }))
	defer srv.Close()
	runTag := func(extra ...string) (string, error) {
		var out bytes.Buffer
		err := run(append([]string{"tag", "--version", "1.4.0", "--changelog", cl, "--server", srv.URL}, extra...), &out)
		return out.String(), err
	}
	read := func() string { b, _ := os.ReadFile(cl); return string(b) }

	// Dry run: shows the rename, changes nothing.
	_ = os.WriteFile(cl, []byte(withUnreleased), 0o600)
	out, err := runTag("--dry-run")
	if err != nil || !strings.Contains(out, `"## Unreleased" becomes "## 1.4.0 — 2026-12-04"`) ||
		!strings.Contains(out, `DRY RUN — would rename "## Unreleased" to "## 1.4.0 — 2026-12-04"`) {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	if read() != withUnreleased || len(gitCalls) > 1 { // only "remote get-url"
		t.Fatalf("dry run changed something: %v", gitCalls)
	}

	// Real: renamed + fresh Unreleased, committed, main pushed, THEN tagged.
	gitCalls = nil
	if out, err = runTag(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(read(), "## Unreleased\n\n## 1.4.0 — 2026-12-04\n\n- Request timeouts") {
		t.Fatal(read())
	}
	calls := strings.Join(gitCalls, ";")
	for _, want := range []string{"add " + cl, "commit -m release 1.4.0", "push origin main", "tag -a v1.4.0", "push origin v1.4.0"} {
		if !strings.Contains(calls, want) {
			t.Fatalf("missing %q in %s", want, calls)
		}
	}
	if strings.Index(calls, "push origin main") > strings.Index(calls, "tag -a") {
		t.Fatalf("tagged before pushing the release commit: %s", calls)
	}

	// Unreleased empty, no section: refused, nothing written or tagged.
	gitCalls = nil
	empty := "# Changelog\n\n## Unreleased\n\n## 1.3.0 — 2026-11-01\n\n- Older things.\n"
	_ = os.WriteFile(cl, []byte(empty), 0o600)
	if _, err = runTag(); err == nil || !strings.Contains(err.Error(), "no entries") {
		t.Fatalf("empty: %v", err)
	}
	if read() != empty || strings.Contains(strings.Join(gitCalls, ";"), "tag -a") {
		t.Fatalf("refusal changed something: %v", gitCalls)
	}

	// A section for the version exists: used as is (Unreleased untouched, no commit).
	gitCalls = nil
	has := "# Changelog\n\n## Unreleased\n\n- Next thing.\n\n## 1.4.0 — 2026-12-01\n\n- Ready.\n"
	_ = os.WriteFile(cl, []byte(has), 0o600)
	if out, err = runTag(); err != nil || !strings.Contains(out, "[ok  ] CHANGELOG.md has a section for 1.4.0") {
		t.Fatalf("%v\n%s", err, out)
	}
	if read() != has || strings.Contains(strings.Join(gitCalls, ";"), "commit") {
		t.Fatalf("section present but changed: %v", gitCalls)
	}
}

// CI run end to end through run(): the job summary per outcome.
func TestCISummary(t *testing.T) {
	f := &fakeReleases{releases: map[string]map[string]bool{}, notes: map[string]string{}}
	srv := f.server(t)
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	t.Setenv("GHOSTMAN_SIGNING_KEY", base64.StdEncoding.EncodeToString(key))
	t.Setenv("GHOSTMAN_RELEASE_TOKEN", "tok")
	t.Setenv("GITHUB_ACTIONS", "true")
	dir := t.TempDir()
	cl := filepath.Join(dir, "CHANGELOG.md")
	_ = os.WriteFile(cl, []byte(changelog), 0o600)
	assets := filepath.Join(dir, "dist")
	_ = os.Mkdir(assets, 0o700)
	_ = os.WriteFile(filepath.Join(assets, "ghostman-windows-amd64.exe"), []byte("win"), 0o600)
	ci := func(version string) (string, string, error) {
		sum := filepath.Join(t.TempDir(), "summary.md")
		var out bytes.Buffer
		err := run([]string{"--ci", "--version", version, "--assets-dir", assets, "--server", srv.URL, "--changelog", cl,
			"--expect", "windows/amd64,linux/amd64", "--summary", sum}, &out)
		b, _ := os.ReadFile(sum)
		return string(b), out.String(), err
	}

	// Linux failed to build: Windows is published, Linux reported as not built.
	sum, out, err := ci("1.4.0")
	if err != nil {
		t.Fatal(err, out)
	}
	for _, want := range []string{"### Ghostman 1.4.0", "| windows/amd64 | ✅ published |", "| linux/amd64 | ❌ not built", "New version"} {
		if !strings.Contains(sum, want) {
			t.Fatalf("summary lacks %q:\n%s", want, sum)
		}
	}
	if !strings.Contains(out, "::warning title=linux/amd64 not built::") {
		t.Fatalf("no CI warning annotation:\n%s", out)
	}

	// Re-run after the fix: Linux added, Windows untouched.
	_ = os.WriteFile(filepath.Join(assets, "ghostman-linux-amd64"), []byte("lin"), 0o600)
	sum, _, err = ci("1.4.0")
	if err != nil || !strings.Contains(sum, "| linux/amd64 | ✅ published |") || !strings.Contains(sum, "| windows/amd64 | ⏭️ already published") ||
		!strings.Contains(sum, "Platforms added") || f.posts[1] != "1.4.0:linux_amd64" {
		t.Fatalf("re-run: %v posts %v\n%s", err, f.posts, sum)
	}

	// No changelog section: the clear message, nothing uploaded.
	sum, _, err = ci("1.5.0")
	if err == nil || !strings.Contains(err.Error(), "CHANGELOG.md has no section for 1.5.0") || len(f.posts) != 2 {
		t.Fatalf("no section: %v posts %v", err, f.posts)
	}
	if !strings.Contains(sum, "**Failed:** CHANGELOG.md has no section for 1.5.0") || !strings.Contains(sum, "Nothing was published.") {
		t.Fatalf("failure summary:\n%s", sum)
	}
}

func TestParseExpect(t *testing.T) {
	got, err := ParseExpect(" windows/amd64, linux/amd64 ,darwin/universal")
	if err != nil || strings.Join(got, ",") != "windows_amd64,linux_amd64,darwin_universal" {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{"windows", "plan9/amd64", "linux/386"} {
		if _, err := ParseExpect(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if m := Missing([]string{"windows_amd64", "linux_amd64"}, []Asset{{OS: "linux", Arch: "amd64"}}); strings.Join(m, ",") != "windows_amd64" {
		t.Fatal(m)
	}
}

// A proxy's answer (nginx 502 page, another app's 401) is named as such, not
// dumped as HTML.
func TestForeignProxyAnswer(t *testing.T) {
	for _, c := range []struct {
		status int
		server string
		body   string
		want   string
	}{
		{502, "nginx/1.18.0 (Ubuntu)", "<html>\n<head><title>502 Bad Gateway</title></head>\n<body>…</body></html>", "(502 Bad Gateway, Server: nginx/1.18.0 (Ubuntu))"},
		{401, "", `{"detail":"authentication required"}`, `({"detail":"authentication required"})`},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			if c.server != "" {
				w.Header().Set("Server", c.server)
			}
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(c.body))
		}))
		_, key, _ := ed25519.GenerateKey(rand.Reader)
		dir := t.TempDir()
		_ = os.WriteFile(filepath.Join(dir, "ghostman-linux-amd64"), []byte("lin"), 0o600)
		assets, _ := DiscoverAssets(dir)
		err := Server{Base: srv.URL, Token: "tok", HTTP: srv.Client()}.Publish(context.Background(), "1.4.0", "n", assets, key)
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "something other than the Ghostman server") || strings.Contains(err.Error(), "<html>") {
			t.Errorf("%d: %v", c.status, err)
		}
	}
}

// The GitHub Release copy: the server's bytes, verified, + SHA256SUMS + notes.
func TestMirror(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	files := map[string][]byte{"windows/amd64": []byte("win-binary"), "linux/amd64": []byte("linux-binary")}
	yanked, tamper, newer := false, false, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/releases" {
			var as []map[string]any
			for p, b := range files {
				goos, arch, _ := strings.Cut(p, "/")
				sum := sha256.Sum256(b)
				as = append(as, map[string]any{"os": goos, "arch": arch, "size": len(b), "sha256": hex.EncodeToString(sum[:]),
					"signature": base64.StdEncoding.EncodeToString(ed25519.Sign(key, b)), "url": "/api/v1/releases/1.4.0/download/" + p})
			}
			list := []map[string]any{{"version": "1.4.0", "notes": "- **Tunnels**", "yanked": yanked, "assets": as}}
			if newer {
				list = append(list, map[string]any{"version": "1.10.0", "notes": "n", "assets": []any{}})
			}
			_ = json.NewEncoder(w).Encode(list)
			return
		}
		b, ok := files[strings.TrimPrefix(r.URL.Path, "/api/v1/releases/1.4.0/download/")]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if tamper {
			b = append([]byte("X"), b[1:]...)
		}
		_, _ = w.Write(b)
	}))
	defer srv.Close()
	c := updater.NewClientWith(srv.URL, srv.Client())

	dir := t.TempDir()
	names, err := Mirror(context.Background(), c, "1.4.0", pub, dir)
	if err != nil || strings.Join(names, ",") != "ghostman-linux-amd64,ghostman-windows-amd64.exe" {
		t.Fatalf("%v %v", names, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "ghostman-windows-amd64.exe")); string(b) != "win-binary" {
		t.Fatalf("windows = %q", b)
	}
	sums, _ := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	lsum := sha256.Sum256([]byte("linux-binary"))
	if !strings.HasPrefix(string(sums), hex.EncodeToString(lsum[:])+"  ghostman-linux-amd64\n") || strings.Count(string(sums), "\n") != 2 {
		t.Fatalf("SHA256SUMS:\n%s", sums)
	}
	if n, _ := os.ReadFile(filepath.Join(dir, "notes.md")); string(n) != "- **Tunnels**" {
		t.Fatalf("notes = %q", n)
	}
	if l, _ := os.ReadFile(filepath.Join(dir, "latest")); string(l) != "true\n" {
		t.Fatalf("latest = %q", l)
	}
	newer = true // a newer version exists: this one must not take GitHub's "Latest"
	dir2 := t.TempDir()
	if _, err := Mirror(context.Background(), c, "1.4.0", pub, dir2); err != nil {
		t.Fatal(err)
	}
	if l, _ := os.ReadFile(filepath.Join(dir2, "latest")); string(l) != "false\n" {
		t.Fatalf("latest with a newer release = %q", l)
	}
	newer = false

	// A tampered download or a different key: refused, never mirrored.
	tamper = true
	if _, err := Mirror(context.Background(), c, "1.4.0", pub, t.TempDir()); !errors.Is(err, updater.ErrVerify) {
		t.Fatalf("tampered: %v", err)
	}
	tamper = false
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := Mirror(context.Background(), c, "1.4.0", other, t.TempDir()); !errors.Is(err, updater.ErrVerify) {
		t.Fatalf("wrong key: %v", err)
	}
	if _, err := Mirror(context.Background(), c, "9.9.9", pub, t.TempDir()); err == nil || !strings.Contains(err.Error(), "has no release 9.9.9") {
		t.Fatalf("unknown: %v", err)
	}
	yanked = true
	if _, err := Mirror(context.Background(), c, "1.4.0", pub, t.TempDir()); err == nil || !strings.Contains(err.Error(), "yanked") {
		t.Fatalf("yanked: %v", err)
	}
}
