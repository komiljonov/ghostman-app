package main

import (
	"log/slog"
	"path/filepath"
	"strings"

	"ghostman/internal/updater"
)

// Installed vs portable (CLAUDE.md "Windows installer"). The setup wizard
// (build/windows/installer/project.nsi) writes the per-user "Apps & features"
// entry HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\Ghostman with
// InstallLocation = the install folder. A Ghostman.exe running from that folder
// is the INSTALLED copy: it keeps the entry's DisplayVersion current (at startup
// and after an in-app update), so "Apps & features" shows the real version. Any
// other exe is PORTABLE and never touches the registry. Other OSes: neither.
//
// The rules are here (tested with a fake entry); install_windows.go reads and
// writes the real key, install_other.go has none.

const (
	InstallKindInstalled = "installed"
	InstallKindPortable  = "portable"
)

// uninstallEntry is the installer's "Apps & features" entry.
type uninstallEntry interface {
	// Values reads the entry: ok=false when there is none.
	Values() (e uninstallValues, ok bool, err error)
	SetDisplayVersion(version string) error
}

type uninstallValues struct {
	InstallLocation string
	UninstallString string // "C:\…\uninstall.exe" (quoted), the fallback for the folder
	DisplayVersion  string
}

// openUninstallEntry is the platform's entry (nil = this OS has no installer).
// Tests replace it.
var openUninstallEntry = platformUninstallEntry

// installDir is the folder the entry says Ghostman is installed in ("" = none).
func (v uninstallValues) installDir() string {
	if d := strings.TrimSpace(v.InstallLocation); d != "" {
		return d
	}
	u := strings.TrimSpace(v.UninstallString)
	if strings.HasPrefix(u, `"`) {
		if end := strings.Index(u[1:], `"`); end >= 0 {
			u = u[1 : end+1]
		}
	}
	if u == "" {
		return ""
	}
	return filepath.Dir(u)
}

// sameDir compares folders the Windows way: cleaned, case-insensitive, a
// trailing separator ignored.
func sameDir(a, b string) bool {
	clean := func(p string) string {
		return strings.TrimRight(filepath.Clean(strings.ReplaceAll(p, "/", `\`)), `\`)
	}
	return a != "" && b != "" && strings.EqualFold(clean(a), clean(b))
}

// installKind: installed when the entry exists and points at the folder of exe;
// portable otherwise (also when the registry can't be read); "" without an
// installer on this OS.
func installKind(e uninstallEntry, exe string) string {
	if e == nil {
		return ""
	}
	v, ok, err := e.Values()
	if err != nil {
		slog.Warn("install: could not read the uninstall entry", "err", err)
		return InstallKindPortable
	}
	if ok && sameDir(v.installDir(), filepath.Dir(exe)) {
		return InstallKindInstalled
	}
	return InstallKindPortable
}

// syncDisplayVersion writes version into the entry when this is the installed
// copy, the version is a release (not "dev") and the entry says otherwise.
// Reports whether it wrote.
func syncDisplayVersion(e uninstallEntry, kind, version string) bool {
	if e == nil || kind != InstallKindInstalled || version == "" || version == updater.DevVersion {
		return false
	}
	if v, ok, err := e.Values(); err == nil && ok && v.DisplayVersion == version {
		return false
	}
	if err := e.SetDisplayVersion(version); err != nil {
		slog.Warn("install: could not update the version in Apps & features", "err", err)
		return false
	}
	slog.Info("install: Apps & features shows", "version", version)
	return true
}

// initInstall works out installed / portable once at startup and brings the
// entry's DisplayVersion up to the running version.
func (u *updateRuntime) initInstall(version string) {
	u.uninstall = openUninstallEntry()
	exe, err := u.exe()
	if err != nil {
		return
	}
	u.installKind = installKind(u.uninstall, exe)
	syncDisplayVersion(u.uninstall, u.installKind, version)
}
