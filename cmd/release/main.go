// Command release publishes Ghostman releases to the update server
// (README "Releasing"). Cross-platform Go: no shell steps.
//
//	CI:     go run ./cmd/release --ci --version 1.4.0 --assets-dir dist
//	Local:  go run ./cmd/release --local --version 1.4.0      (builds this OS, then the same)
//	Tag:    go run ./cmd/release tag --version 1.4.0 [--local] [--dry-run]   (task new_release)
//
// Publishing reads the notes from CHANGELOG.md ("## 1.4.0 — YYYY-MM-DD"),
// signs every asset with GHOSTMAN_SIGNING_KEY (ed25519; the key or a path to
// it) and uploads them in ONE request with GHOSTMAN_RELEASE_TOKEN. Re-running
// for a version only adds the platforms it lacks.
package main

import (
	"context"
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
	server, changelog  string
	apiServer, keyB64  string // local builds: the app's default API server; a test-only release key override
}

func parse(args []string) (string, options, error) {
	cmd := "publish"
	if len(args) > 0 && args[0] == "tag" {
		cmd, args = "tag", args[1:]
	}
	fs := flag.NewFlagSet("release", flag.ContinueOnError)
	var o options
	fs.BoolVar(&o.ci, "ci", false, "CI mode: publish the assets in --assets-dir (no building)")
	fs.BoolVar(&o.local, "local", false, "local mode: build this OS, then publish (tag: publish locally instead of CI)")
	fs.BoolVar(&o.dryRun, "dry-run", false, "tag: run the checks, print what would happen, change nothing")
	fs.StringVar(&o.version, "version", "", "the version, e.g. 1.4.0")
	fs.StringVar(&o.assetsDir, "assets-dir", "", "CI: directory with ghostman-<os>-<arch>[.exe]")
	fs.StringVar(&o.server, "server", envOr("GHOSTMAN_UPDATE_URL", defaultUpdateURL), "the update server (releases API)")
	fs.StringVar(&o.changelog, "changelog", "CHANGELOG.md", "the changelog")
	fs.StringVar(&o.apiServer, "api-server", defaultUpdateURL, "local builds: the app's default API server")
	fs.StringVar(&o.keyB64, "test-release-key", "", "local builds, TESTS ONLY: a throwaway release public key compiled in instead of the real one")
	if err := fs.Parse(args); err != nil {
		return "", o, err
	}
	o.version = strings.TrimPrefix(strings.TrimSpace(o.version), "v")
	if o.version == "" {
		return "", o, errors.New("--version is required")
	}
	if _, err := updater.ParseSemver(o.version); err != nil {
		return "", o, err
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
	if cmd == "tag" {
		return tag(ctx, s, o, out)
	}
	return publish(ctx, s, o, out)
}

// publish: CI (assets given) or local (build this OS first).
func publish(ctx context.Context, s Server, o options, out io.Writer) error {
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
	assets, err := DiscoverAssets(dir)
	if err != nil {
		return err
	}
	res, err := PublishAll(ctx, s, o.version, string(changelog), assets, key)
	if err != nil {
		return err
	}
	report(out, o.version, res)
	return nil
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
		st.ChangelogError = err
	}
	return st
}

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
	check(st.ChangelogError == nil, "CHANGELOG.md has a section for "+o.version)
	if len(problems) > 0 {
		return fmt.Errorf("not releasing:\n  - %s", strings.Join(problems, "\n  - "))
	}
	remote, _ := gitRun("remote", "get-url", "origin")
	if o.dryRun {
		fmt.Fprintf(out, "DRY RUN — would create and push tag v%s", o.version)
		if o.local {
			fmt.Fprintf(out, ", then build and publish this OS locally")
		}
		fmt.Fprintln(out, ".")
		return nil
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
