// Command release publishes Ghostman releases to the update server
// (README "Releasing"). Cross-platform Go: no shell steps.
//
//	CI:     go run ./cmd/release --ci --version 1.4.0 --assets-dir dist
//	Local:  go run ./cmd/release --local --version 1.4.0      (builds this OS, then the same)
//	Tag:    go run ./cmd/release tag --version 1.4.0 [--local] [--dry-run]   (task new_release)
//	Mirror: go run ./cmd/release mirror --version 1.4.0 --out DIR             (GitHub Release copy)
//	Setup:  go run ./cmd/release installer --version 1.4.0 --assets-dir dist --out DIR
//	        (the Windows installer for the GitHub Release: signed, only when it wraps the published exe;
//	        --attached PATH instead of --assets-dir when it is already attached — installer.go)
//
// Publishing reads the notes from CHANGELOG.md ("## 1.4.0 — YYYY-MM-DD"),
// signs every asset with GHOSTMAN_SIGNING_KEY (ed25519; the key or a path to
// it) and uploads them in ONE request with GHOSTMAN_RELEASE_TOKEN. Re-running
// for a version only adds the platforms it lacks.
package main

import (
	"context"
	"crypto/ed25519"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"ghostman/internal/updater"
)

const defaultUpdateURL = "https://api.ghostman.uz"

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

type options struct {
	ci, local, dryRun  bool
	version, assetsDir string
	out                string // mirror: where the update server's release is copied
	attached           string // installer: the copy already on the GitHub Release
	server, changelog  string
	apiServer, keyB64  string   // local builds: the app's default API server; a test-only release key override
	summary            string   // CI: append a markdown outcome here (the job summary)
	expect             []string // CI: platforms that were meant to be built (os_arch)
}

func parse(args []string) (string, options, error) {
	cmd := "publish"
	if len(args) > 0 && (args[0] == "tag" || args[0] == "mirror" || args[0] == "installer") {
		cmd, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("release", flag.ContinueOnError)
	var o options
	fs.BoolVar(&o.ci, "ci", false, "CI mode: publish the assets in --assets-dir (no building)")
	fs.BoolVar(&o.local, "local", false, "local mode: build this OS, then publish (tag: publish locally instead of CI)")
	fs.BoolVar(&o.dryRun, "dry-run", false, "tag: run the checks, print what would happen, change nothing")
	fs.StringVar(&o.version, "version", "", "the version, e.g. 1.4.0")
	fs.StringVar(&o.out, "out", "", "mirror: directory for the server's assets + SHA256SUMS + notes.md (GitHub Release)")
	fs.StringVar(&o.assetsDir, "assets-dir", "", "CI: directory with ghostman-<os>-<arch>[.exe] (installer: + Ghostman-Setup-<version>.exe)")
	fs.StringVar(&o.attached, "attached", "", "installer: the installer already attached to the GitHub Release (downloaded): checksum only")
	fs.StringVar(&o.server, "server", envOr("GHOSTMAN_UPDATE_URL", defaultUpdateURL), "the update server (releases API)")
	fs.StringVar(&o.changelog, "changelog", "CHANGELOG.md", "the changelog")
	fs.StringVar(&o.apiServer, "api-server", defaultUpdateURL, "local builds: the app's default API server")
	fs.StringVar(&o.keyB64, "test-release-key", "", "local builds, TESTS ONLY: a throwaway release public key compiled in instead of the real one")
	summary := fs.String("summary", "", "CI: append the outcome as markdown to this file (e.g. $GITHUB_STEP_SUMMARY)")
	expect := fs.String("expect", "", "CI: platforms that were meant to be built, e.g. windows/amd64,linux/amd64 (a missing one is reported)")
	if err := fs.Parse(args); err != nil {
		return "", o, err
	}
	o.summary = *summary
	var err error
	if o.expect, err = ParseExpect(*expect); err != nil {
		return "", o, err
	}
	o.version = strings.TrimPrefix(strings.TrimSpace(o.version), "v")
	if o.version == "" {
		return "", o, errors.New("--version is required")
	}
	if _, err := updater.ParseSemver(o.version); err != nil {
		return "", o, err
	}
	if (cmd == "mirror" || cmd == "installer") && o.out == "" {
		return "", o, fmt.Errorf("%s needs --out", cmd)
	}
	if cmd == "installer" && (o.assetsDir == "") == (o.attached == "") {
		return "", o, errors.New("installer needs --assets-dir (this run's build) or --attached (already on the release)")
	}
	if cmd == "publish" && o.ci == o.local {
		return "", o, errors.New("choose --ci or --local")
	}
	if o.ci && o.assetsDir == "" {
		return "", o, errors.New("--ci needs --assets-dir")
	}
	return cmd, o, nil
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func run(args []string, out io.Writer) error {
	cmd, o, err := parse(args)
	if err != nil {
		return err
	}
	ctx := context.Background()
	s := Server{Base: o.server, Token: os.Getenv("GHOSTMAN_RELEASE_TOKEN"), HTTP: &http.Client{Timeout: 10 * time.Minute}}
	switch cmd {
	case "tag":
		return tag(ctx, s, o, out)
	case "mirror":
		return mirror(ctx, o, updater.ReleasePublicKey, out)
	case "installer":
		return installer(o, updater.ReleasePublicKey, out)
	}
	return publish(ctx, s, o, out)
}

// publish: CI (assets given) or local (build this OS first).
func publish(ctx context.Context, s Server, o options, out io.Writer) (err error) {
	var assets []Asset
	var res PublishResult
	if o.summary != "" {
		defer func() {
			if werr := appendFile(o.summary, Summary(o.version, o.expect, assets, res, err)); werr != nil {
				fmt.Fprintln(out, "could not write the summary:", werr)
			}
		}()
	}
	changelog, err := os.ReadFile(o.changelog)
	if err != nil {
		return fmt.Errorf("could not read %s: %w", o.changelog, err)
	}
	if _, err := ChangelogSection(string(changelog), o.version); err != nil {
		return err // before building anything
	}
	key, err := LoadSigningKey(os.Getenv("GHOSTMAN_SIGNING_KEY"))
	if err != nil {
		return err
	}
	if s.Token == "" {
		return errors.New("GHOSTMAN_RELEASE_TOKEN is not set")
	}
	dir := o.assetsDir
	if o.local {
		if dir, err = buildLocal(o, out); err != nil {
			return err
		}
	}
	if assets, err = DiscoverAssets(dir); err != nil {
		return err
	}
	for _, k := range Missing(o.expect, assets) {
		goos, arch, _ := strings.Cut(k, "_")
		p := goos + "/" + arch
		fmt.Fprintf(out, "Not built: %s (no %s in %s) — publishing the rest.\n", p, AssetFileName(goos, arch), dir)
		if os.Getenv("GITHUB_ACTIONS") == "true" {
			fmt.Fprintf(out, "::warning title=%s not built::%s %s was not published — its build failed. Fix it, then re-run the release workflow (workflow_dispatch) with version %s.\n", p, o.version, p, o.version)
		}
	}
	if res, err = PublishAll(ctx, s, o.version, string(changelog), assets, key); err != nil {
		return err
	}
	report(out, o.version, res)
	return nil
}

func appendFile(path, text string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func report(out io.Writer, version string, res PublishResult) {
	switch {
	case len(res.Published) == 0:
		fmt.Fprintf(out, "Nothing to add: %s already has %s.\n", version, strings.Join(res.Skipped, ", "))
	case res.New:
		fmt.Fprintf(out, "Published %s: %s.\n", version, strings.Join(res.Published, ", "))
	default:
		fmt.Fprintf(out, "Added to %s: %s.\n", version, strings.Join(res.Published, ", "))
	}
	if len(res.Published) > 0 && len(res.Skipped) > 0 {
		fmt.Fprintf(out, "Skipped (already published): %s.\n", strings.Join(res.Skipped, ", "))
	}
}

// buildLocal builds this OS with the release ldflags into a temp assets dir.
func buildLocal(o options, out io.Writer) (string, error) {
	ld := fmt.Sprintf("-X main.appVersion=%s -X main.updateURL=%s -X main.defaultServerURL=%s", o.version, o.server, o.apiServer)
	if o.keyB64 != "" {
		ld += " -X main.releaseKeyOverride=" + o.keyB64
		fmt.Fprintln(out, "WARNING: --test-release-key: this build trusts a throwaway key — never publish it as a real release.")
	}
	args := []string{"build", "-ldflags", ld}
	if runtime.GOOS == "linux" {
		args = append(args, "-tags", "webkit2_41")
	}
	fmt.Fprintf(out, "Building %s/%s %s…\n", runtime.GOOS, runtime.GOARCH, o.version)
	c := exec.CommandContext(context.Background(), "wails", args...)
	c.Stdout, c.Stderr = out, os.Stderr
	if err := c.Run(); err != nil {
		return "", fmt.Errorf("wails build failed: %w", err)
	}
	bin := filepath.Join("build", "bin", "ghostman")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	dir, err := os.MkdirTemp("", "ghostman-release-*")
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(bin)
	if err != nil {
		return "", err
	}
	dst := filepath.Join(dir, AssetFileName(runtime.GOOS, runtime.GOARCH))
	return dir, os.WriteFile(dst, data, 0o755)
}

// ---- task new_release ----

// RepoState is what the tag checks look at.
type RepoState struct {
	Dirty          bool
	Branch         string
	Behind         int
	Version        string
	Latest         string // newest published ("" = none)
	LatestErr      error
	ChangelogError error
	// Promote is set when CHANGELOG.md has no section for Version but
	// "## Unreleased" has entries: the release renames that section first.
	Promote *Promotion
}

// Promotion is the CHANGELOG.md rewrite "## Unreleased" → "## <version> — <date>".
type Promotion struct {
	Path    string
	Text    string // the whole new file
	Heading string // "## 1.4.0 — 2026-12-04"
}

// TagProblems are the reasons not to tag (empty = go).
func TagProblems(s RepoState) []string {
	var p []string
	if s.Dirty {
		p = append(p, "the working tree has uncommitted changes")
	}
	if s.Branch != "main" {
		p = append(p, fmt.Sprintf("not on main (on %q)", s.Branch))
	}
	if s.Behind > 0 {
		p = append(p, fmt.Sprintf("main is %d commit(s) behind origin/main — pull first", s.Behind))
	}
	if _, err := updater.ParseSemver(s.Version); err != nil {
		p = append(p, err.Error())
	}
	switch {
	case s.LatestErr != nil:
		p = append(p, "could not ask the update server for the latest version: "+s.LatestErr.Error())
	case s.Latest != "" && !updater.IsNewer(s.Version, s.Latest):
		p = append(p, fmt.Sprintf("%s is not newer than the latest published version %s", s.Version, s.Latest))
	}
	if s.ChangelogError != nil {
		p = append(p, s.ChangelogError.Error())
	}
	return p
}

func git(args ...string) (string, error) {
	out, err := exec.CommandContext(context.Background(), "git", args...).Output()
	return strings.TrimSpace(string(out)), err
}

func gatherState(ctx context.Context, s Server, o options) RepoState {
	st := RepoState{Version: o.version}
	if porcelain, err := git("status", "--porcelain"); err != nil || porcelain != "" {
		st.Dirty = true
	}
	st.Branch, _ = git("rev-parse", "--abbrev-ref", "HEAD")
	_, _ = git("fetch", "--quiet", "origin", "main")
	if n, err := git("rev-list", "--count", "HEAD..origin/main"); err == nil {
		st.Behind, _ = strconv.Atoi(n)
	}
	st.Latest, st.LatestErr = s.Latest(ctx)
	changelog, err := os.ReadFile(o.changelog)
	if err != nil {
		st.ChangelogError = fmt.Errorf("could not read %s", o.changelog)
	} else if _, err := ChangelogSection(string(changelog), o.version); err != nil {
		// No section for the version: the "## Unreleased" entries become it.
		text, heading, perr := PromoteUnreleased(string(changelog), o.version, today())
		if perr != nil {
			st.ChangelogError = perr
		} else {
			st.Promote = &Promotion{Path: o.changelog, Text: text, Heading: heading}
		}
	}
	return st
}

// today is replaced in tests.
var today = func() string { return time.Now().Format(time.DateOnly) }

// ActionsURL turns the origin remote into its GitHub Actions page.
func ActionsURL(remote string) string {
	r := strings.TrimSuffix(strings.TrimSpace(remote), ".git")
	if after, ok := strings.CutPrefix(r, "git@github.com:"); ok {
		r = "https://github.com/" + after
	}
	if !strings.HasPrefix(r, "https://github.com/") {
		return ""
	}
	return r + "/actions"
}

// gather / gitRun are replaced in tests.
var (
	gather = gatherState
	gitRun = git
)

func tag(ctx context.Context, s Server, o options, out io.Writer) error {
	st := gather(ctx, s, o)
	problems := TagProblems(st)
	fmt.Fprintf(out, "Release %s — checks:\n", o.version)
	check := func(ok bool, what string) {
		mark := "ok  "
		if !ok {
			mark = "FAIL"
		}
		fmt.Fprintf(out, "  [%s] %s\n", mark, what)
	}
	check(!st.Dirty, "clean working tree")
	check(st.Branch == "main" && st.Behind == 0, "on main, up to date with origin")
	latest := st.Latest
	if latest == "" {
		latest = "none"
	}
	check(st.LatestErr == nil && (st.Latest == "" || updater.IsNewer(o.version, st.Latest)), "newer than the latest published ("+latest+")")
	if st.Promote != nil {
		check(true, fmt.Sprintf("CHANGELOG.md: \"## Unreleased\" becomes %q", st.Promote.Heading))
	} else {
		check(st.ChangelogError == nil, "CHANGELOG.md has a section for "+o.version)
	}
	if len(problems) > 0 {
		return fmt.Errorf("not releasing:\n  - %s", strings.Join(problems, "\n  - "))
	}
	remote, _ := gitRun("remote", "get-url", "origin")
	if o.dryRun {
		if st.Promote != nil {
			fmt.Fprintf(out, "DRY RUN — would rename \"## Unreleased\" to %q in %s (a fresh empty \"## Unreleased\" above it),\n", st.Promote.Heading, st.Promote.Path)
			fmt.Fprintf(out, "  commit it as \"release %s\" and push main, then create and push tag v%s", o.version, o.version)
		} else {
			fmt.Fprintf(out, "DRY RUN — would create and push tag v%s", o.version)
		}
		if o.local {
			fmt.Fprintf(out, ", then build and publish this OS locally")
		}
		fmt.Fprintln(out, ".")
		return nil
	}
	if st.Promote != nil {
		if err := promote(st.Promote, o.version, out); err != nil {
			return err
		}
	}
	if _, err := gitRun("tag", "-a", "v"+o.version, "-m", "Ghostman "+o.version); err != nil {
		return fmt.Errorf("git tag failed: %w", err)
	}
	if _, err := gitRun("push", "origin", "v"+o.version); err != nil {
		return fmt.Errorf("git push of the tag failed: %w", err)
	}
	fmt.Fprintf(out, "Tagged and pushed v%s.\n", o.version)
	if o.local {
		o.ci, o.local = false, true
		return publish(ctx, s, o, out)
	}
	if u := ActionsURL(remote); u != "" {
		fmt.Fprintln(out, "CI builds and publishes it:", u)
	}
	return nil
}

// promote writes the renamed changelog, commits it as "release <version>" and
// pushes main, so the tag points at a commit whose CHANGELOG.md has the section.
func promote(p *Promotion, version string, out io.Writer) error {
	if err := os.WriteFile(p.Path, []byte(p.Text), 0o644); err != nil {
		return fmt.Errorf("could not write %s: %w", p.Path, err)
	}
	if _, err := gitRun("add", p.Path); err != nil {
		return fmt.Errorf("git add %s failed: %w", p.Path, err)
	}
	if _, err := gitRun("commit", "-m", "release "+version); err != nil {
		return fmt.Errorf("git commit failed: %w", err)
	}
	if _, err := gitRun("push", "origin", "main"); err != nil {
		return fmt.Errorf("git push of main failed (the release commit is local; push it, then run again): %w", err)
	}
	fmt.Fprintf(out, "Renamed \"## Unreleased\" to %q, committed \"release %s\" and pushed main.\n", p.Heading, version)
	return nil
}

// mirror: the update server's release of o.version into o.out, verified with
// the key the app ships (pubB64), for the GitHub Release.
func mirror(ctx context.Context, o options, pubB64 string, out io.Writer) error {
	pub, err := updater.ParsePublicKey(pubB64)
	if err != nil {
		return fmt.Errorf("the release public key (internal/updater/pubkey.go): %w", err)
	}
	if err := os.MkdirAll(o.out, 0o755); err != nil {
		return err
	}
	c := updater.NewClientWith(o.server, &http.Client{Timeout: 10 * time.Minute})
	names, err := Mirror(ctx, c, o.version, pub, o.out)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Mirrored %s from %s: %s (+ SHA256SUMS, notes.md), verified.\n", o.version, o.server, strings.Join(names, ", "))
	return nil
}

// installer: the Windows installer for the GitHub Release (installer.go).
func installer(o options, pubB64 string, out io.Writer) error {
	pub, err := updater.ParsePublicKey(pubB64)
	if err != nil {
		return fmt.Errorf("the release public key (internal/updater/pubkey.go): %w", err)
	}
	key := func() (ed25519.PrivateKey, error) { return LoadSigningKey(os.Getenv("GHOSTMAN_SIGNING_KEY")) }
	res, err := PrepareInstaller(o.version, o.assetsDir, o.attached, o.out, key, pub)
	if err != nil {
		return err
	}
	summary := InstallerSummary(res)
	fmt.Fprint(out, strings.TrimLeft(summary, "\n"))
	if o.summary != "" {
		return appendFile(o.summary, summary)
	}
	return nil
}
