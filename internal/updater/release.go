// Package updater is the app's self-update: find a newer release for this
// os/arch on the UPDATE server (compiled in — never the user's configured API
// server), download it, verify its sha256 AND its ed25519 signature against the
// compiled-in public key, and swap the executable (minio/selfupdate, keeping
// the old binary for rollback). Dev builds ("dev") never update; nothing is
// ever downgraded; a platform without an asset (macOS today) is simply not
// offered anything.
//
// Server API (server README "App releases"): GET /api/v1/releases,
// /api/v1/releases/latest?os=&arch= (404 = none), and the asset download URL
// relative to the server.
package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/yuin/goldmark"
)

// DevVersion is what unversioned (development) builds report.
const DevVersion = "dev"

// Asset is one platform's binary of a release.
type Asset struct {
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature"` // base64 ed25519 over the file bytes
	URL       string `json:"url"`       // relative to the server
}

// Release is one published version.
type Release struct {
	Version     string  `json:"version"`
	PublishedAt string  `json:"published_at"`
	Notes       string  `json:"notes"`
	Yanked      bool    `json:"yanked"`
	Assets      []Asset `json:"assets"`
}

// Asset returns the release's asset for a platform.
func (r Release) Asset(goos, arch string) (Asset, bool) {
	for _, a := range r.Assets {
		if a.OS == goos && a.Arch == arch {
			return a, true
		}
	}
	return Asset{}, false
}

// ---- semver ----

// Semver is a strict MAJOR.MINOR.PATCH (the server's rule: no "v", no leading
// zeros, no pre-release suffix).
type Semver [3]int

// ParseSemver parses a strict MAJOR.MINOR.PATCH.
func ParseSemver(s string) (Semver, error) {
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return Semver{}, fmt.Errorf("%q is not a version like 1.4.0", s)
	}
	var v Semver
	for i, p := range parts {
		if p == "" || (len(p) > 1 && p[0] == '0') {
			return Semver{}, fmt.Errorf("%q is not a version like 1.4.0", s)
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || strings.ContainsAny(p, "+-") {
			return Semver{}, fmt.Errorf("%q is not a version like 1.4.0", s)
		}
		v[i] = n
	}
	return v, nil
}

// Compare returns -1, 0 or 1.
func (a Semver) Compare(b Semver) int {
	for i := range a {
		switch {
		case a[i] < b[i]:
			return -1
		case a[i] > b[i]:
			return 1
		}
	}
	return 0
}

// IsNewer reports whether candidate is a newer version than current. A dev
// build (or an unparsable current version) is never offered anything.
func IsNewer(candidate, current string) bool {
	cur, err := ParseSemver(current)
	if err != nil {
		return false
	}
	c, err := ParseSemver(candidate)
	return err == nil && c.Compare(cur) > 0
}

// ---- server client ----

// Client reads releases from the update server.
type Client struct {
	Base string // the update server, e.g. https://api.ghostman.uz
	HTTP *http.Client
	OS   string
	Arch string
}

// NewClient returns a client for this machine's platform.
func NewClient(base string) *Client {
	return &Client{Base: strings.TrimRight(base, "/"), HTTP: &http.Client{Timeout: 30 * time.Second}, OS: runtime.GOOS, Arch: runtime.GOARCH}
}

// NewClientWith uses the given HTTP client (nil = a default one).
func NewClientWith(base string, hc *http.Client) *Client {
	c := NewClient(base)
	if hc != nil {
		c.HTTP = hc
	}
	return c
}

// ErrNoRelease: the server has no release for this platform.
var ErrNoRelease = errors.New("no release for this platform")

// Latest returns the newest non-yanked release with an asset for this
// platform (ErrNoRelease when there is none).
func (c *Client) Latest(ctx context.Context) (Release, error) {
	q := url.Values{"os": {c.OS}, "arch": {c.Arch}}
	var r Release
	err := c.get(ctx, "/api/v1/releases/latest?"+q.Encode(), &r)
	return r, err
}

// List returns every release, newest first (yanked ones marked).
func (c *Client) List(ctx context.Context) ([]Release, error) {
	out := []Release{}
	err := c.get(ctx, "/api/v1/releases", &out)
	return out, err
}

// URL resolves a server-relative URL (an asset's).
func (c *Client) URL(rel string) string {
	if strings.HasPrefix(rel, "http://") || strings.HasPrefix(rel, "https://") {
		return rel
	}
	return c.Base + "/" + strings.TrimLeft(rel, "/")
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("could not reach the update server: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return ErrNoRelease
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("the update server answered %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("the update server sent an unreadable answer: %w", err)
	}
	return nil
}

// ---- release notes ----

var md = goldmark.New() // no html.WithUnsafe: raw HTML is dropped, javascript: & co. links are neutralized

// NotesHTML renders release notes (markdown) to SAFE HTML: raw HTML in the
// source is omitted and dangerous link schemes (javascript:, vbscript:, file:,
// data: other than images) are emptied by goldmark's default renderer.
func NotesHTML(markdown string) string {
	var b bytes.Buffer
	if err := md.Convert([]byte(markdown), &b); err != nil {
		return ""
	}
	return b.String()
}
