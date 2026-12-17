package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"ghostman/internal/session"
	"ghostman/internal/updater"
)

// In-app updates (rules: internal/updater). Releases come from the UPDATE
// server compiled into the build (main.updateURL) — never from the user's
// configured API server. A check runs at startup (in the background) and every
// 6 h while auto-check is on; network errors are logged, never shown. Applying
// downloads, verifies sha256 + ed25519 (main.releasePublicKey), swaps the
// executable (the old one kept as <exe>.old) and offers a restart through the
// usual save-on-quit handshake.

const (
	settingUpdateAutoCheck = "update_auto_check" // "0" = off (default on)
	settingUpdateSkipped   = "update_skipped"    // JSON ["1.4.0", …]

	UpdateAvailableEvent = "update:available" // ReleaseView
	UpdateProgressEvent  = "update:progress"  // UpdateProgress
	UpdateCheckEvery     = 6 * time.Hour
)

// Update states.
const (
	UpdateIdle        = "idle"
	UpdateDownloading = "downloading"
	UpdateReady       = "ready" // installed: restart to use it
)

// ReleaseView is one release as the UI shows it (notes rendered and sanitized in Go).
type ReleaseView struct {
	Version     string `json:"version"`
	PublishedAt string `json:"published_at"`
	NotesHTML   string `json:"notes_html"`
	Yanked      bool   `json:"yanked"`
	Installed   bool   `json:"installed"`    // the running version
	DownloadURL string `json:"download_url"` // this platform's asset ("" = none)
	Size        int64  `json:"size"`
}

// UpdateInfo is the About section + popup state.
type UpdateInfo struct {
	Version    string       `json:"version"`
	UpdateURL  string       `json:"update_url"`
	Dev        bool         `json:"dev"`         // a development build: never updates
	KeyMissing bool         `json:"key_missing"` // no release key compiled in: never updates
	AutoCheck  bool         `json:"auto_check"`
	Skipped    []string     `json:"skipped"`
	State      string       `json:"state"`
	Available  *ReleaseView `json:"available"` // a newer, not skipped release (nil = none)
	// Windows: "installed" (the setup wizard's copy) or "portable"; "" elsewhere (install.go).
	InstallKind string `json:"install_kind"`
}

// UpdateProgress is a download's progress.
type UpdateProgress struct {
	Done  int64 `json:"done"`
	Total int64 `json:"total"`
}

type updateRuntime struct {
	mu        sync.Mutex
	client    *updater.Client
	key       ed25519.PublicKey // nil: no key → no updates
	available *updater.Release
	state     string
	cancel    context.CancelFunc
	relaunch  bool
	exe       func() (string, error)
	writable  func(string) bool
	stop      context.CancelFunc

	uninstall   uninstallEntry // the installer's Apps & features entry (nil: no installer on this OS)
	installKind string         // installed | portable | "" (install.go)
}

func (a *App) initUpdates() {
	u := &updateRuntime{client: updater.NewClient(a.updateURL), state: UpdateIdle, exe: executablePath, writable: updater.Writable}
	if k, err := updater.ParsePublicKey(a.releaseKey); err == nil {
		u.key = k
	}
	u.initInstall(a.appVersion)
	a.updates = u
}

func executablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return exe, nil
}

// updatesEnabled: a versioned build with a release key.
func (a *App) updatesEnabled() bool {
	return a.appVersion != updater.DevVersion && a.updates != nil && a.updates.key != nil
}

// startUpdateChecks runs the startup check and the 6-hourly one (auto-check on).
func (a *App) startUpdateChecks(ctx context.Context) {
	if !a.updatesEnabled() {
		slog.Info("updates: off", "version", a.appVersion, "key", a.updates != nil && a.updates.key != nil)
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	a.updates.stop = cancel
	go func() {
		t := time.NewTicker(UpdateCheckEvery)
		defer t.Stop()
		for {
			if a.autoCheck() {
				a.backgroundCheck(ctx)
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}

func (a *App) stopUpdateChecks() {
	if a.updates != nil && a.updates.stop != nil {
		a.updates.stop()
	}
}

func (a *App) autoCheck() bool {
	v, ok := a.setting(settingUpdateAutoCheck)
	return !ok || v != "0"
}

func (a *App) skipped() []string {
	out := []string{}
	if v, ok := a.setting(settingUpdateSkipped); ok {
		_ = json.Unmarshal([]byte(v), &out)
	}
	return out
}

// backgroundCheck: a newer, not skipped release → the popup. Errors are only logged.
func (a *App) backgroundCheck(ctx context.Context) {
	r, err := a.updates.client.Latest(ctx)
	switch {
	case errors.Is(err, updater.ErrNoRelease):
		return // nothing for this platform (macOS today): not an error
	case err != nil:
		slog.Warn("updates: check failed", "err", err)
		return
	}
	if !updater.IsNewer(r.Version, a.appVersion) || slices.Contains(a.skipped(), r.Version) {
		return
	}
	a.updates.mu.Lock()
	a.updates.available = &r
	a.updates.mu.Unlock()
	a.emit(a.ctx, UpdateAvailableEvent, a.releaseView(r))
}

func (a *App) releaseView(r updater.Release) ReleaseView {
	v := ReleaseView{Version: r.Version, PublishedAt: r.PublishedAt, NotesHTML: updater.NotesHTML(r.Notes), Yanked: r.Yanked,
		Installed: r.Version == a.appVersion}
	if as, ok := r.Asset(a.updates.client.OS, a.updates.client.Arch); ok {
		v.DownloadURL, v.Size = a.updates.client.URL(as.URL), as.Size
	}
	return v
}

// ---- bound methods ----

// GetUpdateInfo returns the version, the settings and a pending update.
func (a *App) GetUpdateInfo() UpdateInfo {
	info := UpdateInfo{Version: a.appVersion, UpdateURL: a.updateURL, Dev: a.appVersion == updater.DevVersion,
		AutoCheck: a.autoCheck(), Skipped: a.skipped(), State: UpdateIdle}
	if a.updates == nil {
		return info
	}
	info.KeyMissing = a.updates.key == nil
	info.InstallKind = a.updates.installKind
	a.updates.mu.Lock()
	defer a.updates.mu.Unlock()
	info.State = a.updates.state
	if r := a.updates.available; r != nil && !slices.Contains(info.Skipped, r.Version) {
		v := a.releaseView(*r)
		info.Available = &v
	}
	return info
}

// UpdateCheckResult is a manual "Check for updates".
type UpdateCheckResult struct {
	Status  string       `json:"status"` // up_to_date | available | skipped | unsupported | dev | error
	Release *ReleaseView `json:"release"`
	Message string       `json:"message"`
}

// CheckForUpdates checks now (manual: a skipped version is still reported).
func (a *App) CheckForUpdates() UpdateCheckResult {
	switch {
	case a.appVersion == updater.DevVersion:
		return UpdateCheckResult{Status: "dev", Message: "This is a development build — it does not update."}
	case !a.updatesEnabled():
		return UpdateCheckResult{Status: "error", Message: "This build has no release key, so it cannot verify updates."}
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	r, err := a.updates.client.Latest(ctx)
	switch {
	case errors.Is(err, updater.ErrNoRelease):
		return UpdateCheckResult{Status: "unsupported", Message: "No releases for this platform yet."}
	case err != nil:
		return UpdateCheckResult{Status: "error", Message: err.Error()}
	case !updater.IsNewer(r.Version, a.appVersion):
		return UpdateCheckResult{Status: "up_to_date", Message: "Ghostman is up to date."}
	}
	v := a.releaseView(r)
	a.updates.mu.Lock()
	a.updates.available = &r
	a.updates.mu.Unlock()
	if slices.Contains(a.skipped(), r.Version) {
		return UpdateCheckResult{Status: "skipped", Release: &v, Message: "Ghostman " + r.Version + " is available (you skipped it)."}
	}
	return UpdateCheckResult{Status: "available", Release: &v, Message: "Ghostman " + r.Version + " is available."}
}

// UpdateApplyResult is the outcome of "Update now".
type UpdateApplyResult struct {
	Status      string `json:"status"` // installed | manual | cancelled | error
	Message     string `json:"message"`
	DownloadURL string `json:"download_url"`
}

// ApplyUpdate downloads, verifies and installs the pending update (progress via
// UpdateProgressEvent; CancelUpdate stops the download). Nothing is replaced
// unless both checks pass; never a downgrade.
func (a *App) ApplyUpdate() UpdateApplyResult {
	u := a.updates
	if !a.updatesEnabled() {
		return UpdateApplyResult{Status: "error", Message: "This build cannot update itself."}
	}
	u.mu.Lock()
	r := u.available
	if r == nil || u.state != UpdateIdle {
		u.mu.Unlock()
		return UpdateApplyResult{Status: "error", Message: "There is no update to install."}
	}
	if !updater.IsNewer(r.Version, a.appVersion) {
		u.mu.Unlock()
		return UpdateApplyResult{Status: "error", Message: "Ghostman never installs an older version."}
	}
	asset, ok := r.Asset(u.client.OS, u.client.Arch)
	if !ok {
		u.mu.Unlock()
		return UpdateApplyResult{Status: "error", Message: "This release has no build for this platform."}
	}
	exe, err := u.exe()
	if err != nil {
		u.mu.Unlock()
		return UpdateApplyResult{Status: "error", Message: "Could not find the running program: " + err.Error()}
	}
	url := u.client.URL(asset.URL)
	if !u.writable(exe) {
		u.mu.Unlock()
		return UpdateApplyResult{Status: "manual", DownloadURL: url,
			Message: "Ghostman can't update itself here (" + filepath.Dir(exe) + " is not writable). Download the new version instead."}
	}
	ctx, cancel := context.WithCancel(a.ctx)
	u.cancel, u.state = cancel, UpdateDownloading
	u.mu.Unlock()
	fail := func(status, msg string) UpdateApplyResult {
		u.mu.Lock()
		u.state, u.cancel = UpdateIdle, nil
		u.mu.Unlock()
		return UpdateApplyResult{Status: status, Message: msg}
	}

	var last time.Time
	path, err := updater.Download(ctx, u.client.HTTP, url, asset.Size, "", func(done, total int64) {
		if time.Since(last) > 100*time.Millisecond || done == total {
			last = time.Now()
			a.emit(a.ctx, UpdateProgressEvent, UpdateProgress{Done: done, Total: total})
		}
	})
	cancel()
	if errors.Is(err, context.Canceled) {
		return fail("cancelled", "The download was cancelled.")
	}
	if err != nil {
		return fail("error", err.Error())
	}
	defer os.Remove(path)
	if err := updater.Verify(path, asset.SHA256, asset.Signature, u.key); err != nil {
		slog.Warn("updates: verification failed", "version", r.Version, "err", err)
		return fail("error", err.Error())
	}
	if err := updater.Apply(exe, path); err != nil {
		return fail("error", err.Error())
	}
	slog.Info("updates: installed", "version", r.Version, "rollback", updater.OldPath(exe))
	// An installed copy: Apps & features shows the new version right away (the
	// restarted app would do it too — this covers "restart later").
	syncDisplayVersion(u.uninstall, u.installKind, r.Version)
	u.mu.Lock()
	u.state, u.cancel = UpdateReady, nil
	u.mu.Unlock()
	return UpdateApplyResult{Status: "installed", Message: "Ghostman " + r.Version + " is installed. Restart to use it."}
}

// CancelUpdate stops a running download.
func (a *App) CancelUpdate() {
	if a.updates == nil {
		return
	}
	a.updates.mu.Lock()
	defer a.updates.mu.Unlock()
	if a.updates.cancel != nil {
		a.updates.cancel()
	}
}

// SkipUpdateVersion stops offering a version (a manual check still reports it).
func (a *App) SkipUpdateVersion(version string) EmptyResult {
	list := a.skipped()
	if !slices.Contains(list, version) {
		list = append(list, version)
	}
	b, _ := json.Marshal(list)
	return a.putSetting(settingUpdateSkipped, string(b))
}

// SetUpdateAutoCheck turns the startup / 6-hourly check on or off.
func (a *App) SetUpdateAutoCheck(on bool) EmptyResult {
	v := "1"
	if !on {
		v = "0"
	}
	return a.putSetting(settingUpdateAutoCheck, v)
}

// RestartToUpdate quits through the usual save-on-quit handshake, then
// relaunches the (already replaced) executable.
func (a *App) RestartToUpdate() {
	if a.updates == nil {
		return
	}
	a.updates.mu.Lock()
	ready := a.updates.state == UpdateReady
	a.updates.relaunch = ready
	a.updates.mu.Unlock()
	if ready {
		runtime.Quit(a.ctx)
	}
}

// wantsRelaunch: after the window closed, start the new binary (main.go).
func (a *App) wantsRelaunch() bool {
	if a.updates == nil {
		return false
	}
	a.updates.mu.Lock()
	defer a.updates.mu.Unlock()
	return a.updates.relaunch
}

// ReleaseListResult is the release notes tab.
type ReleaseListResult struct {
	Data  []ReleaseView    `json:"data"`
	Error *session.Problem `json:"error,omitempty"`
}

// ListReleases returns every release (newest first) from the update server.
func (a *App) ListReleases() ReleaseListResult {
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	list, err := a.updates.client.List(ctx)
	if err != nil {
		return ReleaseListResult{Data: []ReleaseView{}, Error: &session.Problem{Kind: session.KindUnreachable, Message: err.Error()}}
	}
	out := make([]ReleaseView, 0, len(list))
	for _, r := range list {
		out = append(out, a.releaseView(r))
	}
	return ReleaseListResult{Data: out}
}
