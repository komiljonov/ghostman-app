package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fakeEntry is the installer's Apps & features entry in memory.
type fakeEntry struct {
	vals    uninstallValues
	exists  bool
	readErr error
	setErr  error
	sets    []string
}

func (f *fakeEntry) Values() (uninstallValues, bool, error) {
	return f.vals, f.exists, f.readErr
}

func (f *fakeEntry) SetDisplayVersion(v string) error {
	if f.setErr != nil {
		return f.setErr
	}
	f.sets = append(f.sets, v)
	f.vals.DisplayVersion = v
	return nil
}

func TestInstallKind(t *testing.T) {
	dir := `C:\Users\me\AppData\Local\Programs\Ghostman`
	exe := dir + `\Ghostman.exe`
	cases := []struct {
		name  string
		entry uninstallEntry
		exe   string
		want  string
	}{
		{"no installer on this OS", nil, exe, ""},
		{"no entry: portable", &fakeEntry{}, exe, InstallKindPortable},
		{"entry for this folder", &fakeEntry{exists: true, vals: uninstallValues{InstallLocation: dir}}, exe, InstallKindInstalled},
		{"case and trailing separator don't matter", &fakeEntry{exists: true,
			vals: uninstallValues{InstallLocation: `c:\users\ME\appdata\local\programs\ghostman\`}}, exe, InstallKindInstalled},
		{"forward slashes", &fakeEntry{exists: true,
			vals: uninstallValues{InstallLocation: "C:/Users/me/AppData/Local/Programs/Ghostman"}}, exe, InstallKindInstalled},
		{"entry for another folder: this exe is portable", &fakeEntry{exists: true,
			vals: uninstallValues{InstallLocation: dir}}, `C:\Users\me\Downloads\ghostman-windows-amd64.exe`, InstallKindPortable},
		{"a subfolder is not the install folder", &fakeEntry{exists: true,
			vals: uninstallValues{InstallLocation: dir}}, dir + `\sub\Ghostman.exe`, InstallKindPortable},
		{"no InstallLocation: the uninstaller's folder", &fakeEntry{exists: true,
			vals: uninstallValues{UninstallString: `"` + dir + `\uninstall.exe"`}}, exe, InstallKindInstalled},
		{"unquoted uninstall string", &fakeEntry{exists: true,
			vals: uninstallValues{UninstallString: dir + `\uninstall.exe`}}, exe, InstallKindInstalled},
		{"an entry without a folder", &fakeEntry{exists: true}, exe, InstallKindPortable},
		{"unreadable registry: portable", &fakeEntry{readErr: errors.New("access denied")}, exe, InstallKindPortable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := installKind(c.entry, c.exe); got != c.want {
				t.Fatalf("installKind = %q, want %q", got, c.want)
			}
		})
	}
}

func TestSyncDisplayVersion(t *testing.T) {
	installed := func(v string) *fakeEntry {
		return &fakeEntry{exists: true, vals: uninstallValues{InstallLocation: `C:\x`, DisplayVersion: v}}
	}
	e := installed("1.0.3")
	if !syncDisplayVersion(e, InstallKindInstalled, "1.0.4") || e.vals.DisplayVersion != "1.0.4" {
		t.Fatalf("installed, older entry: %+v", e)
	}
	if syncDisplayVersion(e, InstallKindInstalled, "1.0.4") || len(e.sets) != 1 {
		t.Fatalf("already current: wrote again %v", e.sets)
	}
	// Portable runs, dev builds and other OSes never write.
	p := installed("1.0.3")
	if syncDisplayVersion(p, InstallKindPortable, "1.0.4") || syncDisplayVersion(p, InstallKindInstalled, "dev") ||
		syncDisplayVersion(p, InstallKindInstalled, "") || syncDisplayVersion(nil, InstallKindInstalled, "1.0.4") ||
		syncDisplayVersion(p, "", "1.0.4") || len(p.sets) != 0 {
		t.Fatalf("must not write: %v", p.sets)
	}
	// A failed write is reported as not written (and logged), never a crash.
	f := installed("1.0.3")
	f.setErr = errors.New("denied")
	if syncDisplayVersion(f, InstallKindInstalled, "1.0.4") {
		t.Fatal("a failed write reported as written")
	}
}

// The installed copy brings Apps & features to its version at startup and to
// the new version right after an in-app update; a portable copy never writes.
func TestInstallStartupAndUpdate(t *testing.T) {
	pub, priv := keys(t)
	rs := newReleaseServer(t, "1.1.0", []byte("the new binary"), priv)
	dir := t.TempDir()
	exe := filepath.Join(dir, "Ghostman.exe")
	_ = os.WriteFile(exe, []byte("the old binary"), 0o755)

	entry := &fakeEntry{exists: true, vals: uninstallValues{InstallLocation: dir, DisplayVersion: "0.9.0"}}
	orig := openUninstallEntry
	t.Cleanup(func() { openUninstallEntry = orig })
	openUninstallEntry = func() uninstallEntry { return entry }

	a, _ := updateApp(t, "1.0.0", rs, pub) // initUpdates ran with the real exe: portable
	if a.GetUpdateInfo().InstallKind != InstallKindPortable || len(entry.sets) != 0 {
		t.Fatalf("the test binary is not the installed copy: %q %v", a.GetUpdateInfo().InstallKind, entry.sets)
	}
	a.updates.exe = func() (string, error) { return exe, nil }
	a.updates.initInstall(a.appVersion) // as at startup, from the install folder
	if a.GetUpdateInfo().InstallKind != InstallKindInstalled || entry.vals.DisplayVersion != "1.0.0" {
		t.Fatalf("startup: %q %+v", a.GetUpdateInfo().InstallKind, entry.vals)
	}
	a.CheckForUpdates()
	if r := a.ApplyUpdate(); r.Status != "installed" {
		t.Fatalf("apply: %+v", r)
	}
	if entry.vals.DisplayVersion != "1.1.0" {
		t.Fatalf("after the update: %+v", entry.vals)
	}
}
