package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"ghostman/internal/updater"
)

// ---- CHANGELOG.md ----

// ChangelogSection returns the notes of "## <version> — YYYY-MM-DD" (the lines
// up to the next "## " heading), trimmed; an error when there is no section.
func ChangelogSection(text, version string) (string, error) {
	head := regexp.MustCompile(`^##\s+v?` + regexp.QuoteMeta(version) + `(\s|$)`)
	sc := bufio.NewScanner(strings.NewReader(text))
	var out []string
	in := false
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "## ") {
			if in {
				break
			}
			in = head.MatchString(line)
			continue
		}
		if in {
			out = append(out, line)
		}
	}
	if !in && len(out) == 0 {
		return "", fmt.Errorf("CHANGELOG.md has no section for %s — add \"## %s — %s\" with the release notes first",
			version, version, time.Now().Format(time.DateOnly))
	}
	notes := strings.TrimSpace(strings.Join(out, "\n"))
	if notes == "" {
		return "", fmt.Errorf("the CHANGELOG.md section for %s is empty", version)
	}
	return notes, nil
}

// ---- assets ----

// Asset is one binary to publish.
type Asset struct {
	OS, Arch, Path string
}

func (a Asset) Key() string { return a.OS + "_" + a.Arch }

var assetName = regexp.MustCompile(`^ghostman-(windows|linux|darwin)-(amd64|arm64|universal)(\.exe)?$`)

// AssetFileName is the name an asset must have in the assets dir.
func AssetFileName(goos, arch string) string {
	n := "ghostman-" + goos + "-" + arch
	if goos == "windows" {
		n += ".exe"
	}
	return n
}

// DiscoverAssets lists the files named ghostman-<os>-<arch>[.exe] in dir (".exe"
// exactly for windows). Anything else is ignored. Sorted by os/arch.
func DiscoverAssets(dir string) ([]Asset, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []Asset
	for _, e := range entries {
		m := assetName.FindStringSubmatch(e.Name())
		if e.IsDir() || m == nil || (m[1] == "windows") != (m[3] == ".exe") {
			continue
		}
		out = append(out, Asset{OS: m[1], Arch: m[2], Path: filepath.Join(dir, e.Name())})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key() < out[j].Key() })
	return out, nil
}

// ---- signing key ----

// LoadSigningKey reads GHOSTMAN_SIGNING_KEY: the key itself (base64 of the
// 64-byte private key or its 32-byte seed) or a path to a file holding it.
func LoadSigningKey(value string) (ed25519.PrivateKey, error) {
	v := strings.TrimSpace(value)
	if v == "" {
		return nil, errors.New("GHOSTMAN_SIGNING_KEY is not set (the key, or a path to the key file)")
	}
	if b, err := os.ReadFile(v); err == nil {
		v = strings.TrimSpace(string(b))
	}
	raw, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return nil, errors.New("GHOSTMAN_SIGNING_KEY is neither a key (base64) nor a readable key file")
	}
	switch len(raw) {
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	}
	return nil, fmt.Errorf("GHOSTMAN_SIGNING_KEY decodes to %d bytes, not an ed25519 private key", len(raw))
}

// ---- server ----

// Server is the release API (the UPDATE server).
type Server struct {
	Base  string
	Token string
	HTTP  *http.Client
}

// Existing returns the platforms a version already has on the server (nil map:
// the version does not exist) and whether it is yanked.
func (s Server) Existing(ctx context.Context, version string) (map[string]bool, bool, error) {
	list, err := updater.NewClientWith(s.Base, s.HTTP).List(ctx)
	if err != nil {
		return nil, false, err
	}
	for _, r := range list {
		if r.Version == version {
			have := map[string]bool{}
			for _, a := range r.Assets {
				have[a.OS+"_"+a.Arch] = true
			}
			return have, r.Yanked, nil
		}
	}
	return nil, false, nil
}

// Latest returns the newest published version ("" = none).
func (s Server) Latest(ctx context.Context) (string, error) {
	list, err := updater.NewClientWith(s.Base, s.HTTP).List(ctx)
	if err != nil {
		return "", err
	}
	best := ""
	for _, r := range list {
		if best == "" || updater.IsNewer(r.Version, best) {
			best = r.Version
		}
	}
	return best, nil
}

// Publish uploads the assets (+ their signatures) in ONE multipart request.
// notes are sent only for a new version (a re-publish may only add assets).
func (s Server) Publish(ctx context.Context, version, notes string, assets []Asset, key ed25519.PrivateKey) error {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)
	go func() {
		err := func() error {
			if err := mw.WriteField("version", version); err != nil {
				return err
			}
			if notes != "" {
				if err := mw.WriteField("notes", notes); err != nil {
					return err
				}
			}
			for _, a := range assets {
				data, err := os.ReadFile(a.Path)
				if err != nil {
					return err
				}
				if err := mw.WriteField("sig_"+a.Key(), base64.StdEncoding.EncodeToString(ed25519.Sign(key, data))); err != nil {
					return err
				}
				fw, err := mw.CreateFormFile("asset_"+a.Key(), filepath.Base(a.Path))
				if err != nil {
					return err
				}
				if _, err := fw.Write(data); err != nil {
					return err
				}
			}
			return mw.Close()
		}()
		_ = pw.CloseWithError(err)
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(s.Base, "/")+"/api/v1/admin/releases", pr)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+s.Token)
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("upload failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusCreated || resp.StatusCode == http.StatusOK {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var env struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &env) == nil && env.Error.Message != "" {
		return fmt.Errorf("the server refused the release (%d): %s", resp.StatusCode, env.Error.Message)
	}
	return fmt.Errorf("the release upload got %d from something other than the Ghostman server (%s) — check that "+
		"POST %s/api/v1/admin/releases reaches it through the proxy and that the proxy allows large, streamed uploads",
		resp.StatusCode, foreignAnswer(resp.Header.Get("Server"), body), strings.TrimRight(s.Base, "/"))
}

var htmlTitle = regexp.MustCompile(`(?is)<title>\s*(.*?)\s*</title>`)

// foreignAnswer: a short description of a response that is not the Ghostman
// server's error shape — a proxy's HTML page (its title) or a snippet.
func foreignAnswer(server string, body []byte) string {
	what := strings.Join(strings.Fields(string(body)), " ")
	if m := htmlTitle.FindSubmatch(body); m != nil {
		what = string(m[1])
	}
	if len(what) > 120 {
		what = what[:120] + "…"
	}
	if what == "" {
		what = "empty body"
	}
	if server != "" {
		what += ", Server: " + server
	}
	return what
}

// ---- the publish flow (CI and local modes) ----

// PublishResult says what happened, per platform.
type PublishResult struct {
	Published []string // os_arch uploaded now
	Skipped   []string // os_arch the version already had
	New       bool     // the version did not exist before
}

// PublishAll: notes from the changelog, sign + upload every asset the version
// does not have yet (add-only), nothing to add → no request.
func PublishAll(ctx context.Context, s Server, version, changelog string, assets []Asset, key ed25519.PrivateKey) (PublishResult, error) {
	var res PublishResult
	if _, err := updater.ParseSemver(version); err != nil {
		return res, err
	}
	notes, err := ChangelogSection(changelog, version)
	if err != nil {
		return res, err
	}
	if len(assets) == 0 {
		return res, errors.New("no assets found (expected files named ghostman-<os>-<arch>[.exe])")
	}
	have, yanked, err := s.Existing(ctx, version)
	if err != nil {
		return res, err
	}
	if yanked {
		return res, fmt.Errorf("%s is yanked — it takes no new assets; publish a new version", version)
	}
	res.New = have == nil
	var todo []Asset
	for _, a := range assets {
		if have[a.Key()] {
			res.Skipped = append(res.Skipped, a.Key())
		} else {
			todo = append(todo, a)
		}
	}
	if len(todo) == 0 {
		return res, nil
	}
	if !res.New {
		notes = "" // a re-publish only adds platforms
	}
	if err := s.Publish(ctx, version, notes, todo, key); err != nil {
		return res, err
	}
	for _, a := range todo {
		res.Published = append(res.Published, a.Key())
	}
	return res, nil
}

// ---- CI job summary ----

// ParseExpect reads --expect "windows/amd64,linux/amd64" into asset keys
// (windows_amd64, …): the platforms CI meant to build, so a missing one is
// reported as "not built" rather than silently absent.
func ParseExpect(list string) ([]string, error) {
	var keys []string
	for _, p := range strings.Split(list, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		goos, arch, ok := strings.Cut(p, "/")
		if !ok || !assetName.MatchString(AssetFileName(goos, arch)) {
			return nil, fmt.Errorf("--expect: %q is not <os>/<arch> (e.g. windows/amd64)", p)
		}
		keys = append(keys, goos+"_"+arch)
	}
	return keys, nil
}

// Missing: the expected platforms with no asset (their build failed).
func Missing(expect []string, assets []Asset) []string {
	have := map[string]bool{}
	for _, a := range assets {
		have[a.Key()] = true
	}
	var out []string
	for _, k := range expect {
		if !have[k] {
			out = append(out, k)
		}
	}
	return out
}

// Summary renders the publish outcome as markdown for the CI job summary: one
// row per platform (expected or found) — published / already there / not built —
// and the error, if any. A failed run published nothing: the upload is one
// all-or-nothing request, and every check runs before it.
func Summary(version string, expect []string, assets []Asset, res PublishResult, runErr error) string {
	rows := map[string]string{}
	var order []string
	add := func(k, v string) {
		if _, ok := rows[k]; !ok {
			order = append(order, k)
		}
		rows[k] = v
	}
	for _, k := range expect {
		add(k, "❌ not built — its build job failed (see its log); after fixing, re-run the release workflow with version "+version)
	}
	for _, a := range assets {
		add(a.Key(), "⚠️ built, not published (the run failed)")
	}
	if runErr == nil {
		for _, k := range res.Skipped {
			add(k, "⏭️ already published — left untouched (add-only)")
		}
		for _, k := range res.Published {
			add(k, "✅ published")
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### Ghostman %s\n\n", version)
	if len(order) > 0 {
		b.WriteString("| Platform | Result |\n| --- | --- |\n")
		for _, k := range order {
			fmt.Fprintf(&b, "| %s | %s |\n", strings.Replace(k, "_", "/", 1), rows[k])
		}
		b.WriteString("\n")
	}
	switch {
	case runErr != nil:
		fmt.Fprintf(&b, "**Failed:** %s\n\nNothing was published.\n", runErr)
	case res.New:
		b.WriteString("New version: the CHANGELOG.md section is its release notes.\n")
	case len(res.Published) > 0:
		b.WriteString("Platforms added to an existing version (its notes are unchanged).\n")
	default:
		b.WriteString("Nothing to add: every built platform was already published.\n")
	}
	return b.String()
}
