package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"ghostman/internal/updater"
)

// releaseServer hosts one release (version, a signed windows/amd64 + linux/amd64
// asset) like the server's /releases API; tamper flips a byte of what it serves.
type releaseServer struct {
	srv     *httptest.Server
	mu      sync.Mutex
	version string
	body    []byte
	tamper  bool
	hasOS   bool
}

func newReleaseServer(t *testing.T, version string, body []byte, priv ed25519.PrivateKey) *releaseServer {
	t.Helper()
	rs := &releaseServer{version: version, body: body, hasOS: true}
	sum := sha256.Sum256(body)
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, body))
	rs.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rs.mu.Lock()
		defer rs.mu.Unlock()
		switch {
		case r.URL.Path == "/api/v1/releases/latest":
			if !rs.hasOS {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			fmt.Fprintf(w, `{"version":%q,"notes":"## %s\n\n- better","assets":[{"os":%q,"arch":%q,"size":%d,"sha256":%q,"signature":%q,"url":"/api/v1/releases/%s/download/x/y"}]}`,
				rs.version, rs.version, r.URL.Query().Get("os"), r.URL.Query().Get("arch"), len(rs.body), hex.EncodeToString(sum[:]), sig, rs.version)
		case strings.Contains(r.URL.Path, "/download/"):
			b := append([]byte(nil), rs.body...)
			if rs.tamper {
				b[0] ^= 1
			}
			_, _ = w.Write(b)
		}
	}))
	t.Cleanup(rs.srv.Close)
	return rs
}

func updateApp(t *testing.T, version string, rs *releaseServer, pub ed25519.PublicKey) (*App, *[]string) {
	t.Helper()
	a := newTestApp(t, true, nil)
	var events []string
	var mu sync.Mutex
	a.emit = func(_ context.Context, name string, _ ...any) {
		mu.Lock()
		events = append(events, name)
		mu.Unlock()
	}
	a.appVersion, a.updateURL, a.releaseKey = version, rs.srv.URL, base64.StdEncoding.EncodeToString(pub)
	a.initUpdates()
	return a, &events
}

func keys(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func TestUpdateCheckRules(t *testing.T) {
	pub, priv := keys(t)
	rs := newReleaseServer(t, "1.1.0", []byte("new"), priv)

	dev, _ := updateApp(t, updater.DevVersion, rs, pub)
	if r := dev.CheckForUpdates(); r.Status != "dev" {
		t.Fatalf("dev: %+v", r)
	}
	nokey, _ := updateApp(t, "1.0.0", rs, nil)
	nokey.releaseKey = ""
	nokey.initUpdates()
	if r := nokey.CheckForUpdates(); r.Status != "error" || !strings.Contains(r.Message, "no release key") {
		t.Fatalf("no key: %+v", r)
	}

	a, events := updateApp(t, "1.0.0", rs, pub)
	a.backgroundCheck(context.Background())
	if len(*events) != 1 || (*events)[0] != UpdateAvailableEvent {
		t.Fatalf("events = %v", *events)
	}
	info := a.GetUpdateInfo()
	if info.Available == nil || info.Available.Version != "1.1.0" || !strings.Contains(info.Available.NotesHTML, "<h2>1.1.0</h2>") {
		t.Fatalf("info: %+v", info)
	}
	// Skip: no popup any more (also after a restart: the setting persists), but a
	// manual check still reports it.
	a.SkipUpdateVersion("1.1.0")
	*events = nil
	a.backgroundCheck(context.Background())
	if len(*events) != 0 || a.GetUpdateInfo().Available != nil {
		t.Fatalf("skipped still offered: %v", *events)
	}
	if r := a.CheckForUpdates(); r.Status != "skipped" || r.Release.Version != "1.1.0" {
		t.Fatalf("manual check: %+v", r)
	}
	// Up to date / nothing for this platform.
	b, _ := updateApp(t, "1.1.0", rs, pub)
	if r := b.CheckForUpdates(); r.Status != "up_to_date" {
		t.Fatalf("same version: %+v", r)
	}
	rs.hasOS = false
	c, ev := updateApp(t, "1.0.0", rs, pub)
	c.backgroundCheck(context.Background())
	if r := c.CheckForUpdates(); r.Status != "unsupported" || len(*ev) != 0 {
		t.Fatalf("no asset: %+v %v", r, *ev)
	}
	// Auto-check setting.
	if !a.autoCheck() || a.SetUpdateAutoCheck(false).Error != nil || a.autoCheck() || a.GetUpdateInfo().AutoCheck {
		t.Fatal("auto-check toggle")
	}
}

func TestApplyUpdate(t *testing.T) {
	pub, priv := keys(t)
	rs := newReleaseServer(t, "1.1.0", []byte("the new binary"), priv)
	a, events := updateApp(t, "1.0.0", rs, pub)
	exe := filepath.Join(t.TempDir(), "ghostman.exe")
	_ = os.WriteFile(exe, []byte("the old binary"), 0o755)
	a.updates.exe = func() (string, error) { return exe, nil }

	// Unwritable location: nothing downloaded, a link to download it by hand.
	a.CheckForUpdates()
	a.updates.writable = func(string) bool { return false }
	if r := a.ApplyUpdate(); r.Status != "manual" || !strings.HasSuffix(r.DownloadURL, "/api/v1/releases/1.1.0/download/x/y") ||
		!strings.Contains(r.Message, "can't update itself here") {
		t.Fatalf("unwritable: %+v", r)
	}
	a.updates.writable = updater.Writable

	// Tampered download: verification fails, the old binary stays.
	rs.tamper = true
	if r := a.ApplyUpdate(); r.Status != "error" || !strings.Contains(r.Message, "failed verification") {
		t.Fatalf("tampered: %+v", r)
	}
	if b, _ := os.ReadFile(exe); string(b) != "the old binary" {
		t.Fatal("a failed verification must replace nothing")
	}
	// Good download: swapped, rollback kept, progress reported, restart offered.
	rs.tamper = false
	*events = nil
	if r := a.ApplyUpdate(); r.Status != "installed" {
		t.Fatalf("apply: %+v", r)
	}
	if b, _ := os.ReadFile(exe); string(b) != "the new binary" {
		t.Fatalf("exe = %q", b)
	}
	if b, _ := os.ReadFile(exe + ".old"); string(b) != "the old binary" {
		t.Fatalf("rollback = %q", b)
	}
	if len(*events) == 0 || (*events)[len(*events)-1] != UpdateProgressEvent || a.GetUpdateInfo().State != UpdateReady {
		t.Fatalf("events %v state %s", *events, a.GetUpdateInfo().State)
	}
	// Installed: a second apply is refused (nothing pending in idle state).
	if r := a.ApplyUpdate(); r.Status != "error" {
		t.Fatalf("second apply: %+v", r)
	}
}
