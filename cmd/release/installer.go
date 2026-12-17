package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ---- Windows installer (GitHub Release only) ----
//
// The setup wizard (build/windows/installer/project.nsi) is built by the Windows
// build job from the SAME ghostman.exe it uploads, and lands in the build
// artifact as Ghostman-Setup-<version>.exe. It is never sent to the update server
// (DiscoverAssets ignores the name) and the updater never downloads it. The
// publish job attaches it to the GitHub Release next to the mirrored files, with
// a detached ed25519 signature (.sig: base64, the same key and format as the
// update server's signatures) — but only when the exe inside it IS the
// published one: a re-run rebuilds Windows, and a rebuilt exe is not
// byte-identical to the one an earlier run published.

// InstallerFileName is the installer's name for a version.
func InstallerFileName(version string) string { return "Ghostman-Setup-" + version + ".exe" }

// InstallerResult is what happened to the installer in this run.
type InstallerResult struct {
	Name   string
	Size   int64
	SHA256 string
	Status string // attach | attached | not_built | not_published | mismatch
}

// PrepareInstaller decides about this run's installer and, when it is to be
// attached, puts it + its .sig into out and its line into out/SHA256SUMS.
//
//   - attached != "": the installer is already on the GitHub Release (downloaded
//     to that path): only its checksum line (SHA256SUMS is rewritten each run).
//   - else dist holds the build: dist/<installer> and dist/ghostman-windows-amd64.exe
//     (this run's exe), out holds the mirror (the update server's exe). Equal →
//     sign (key loaded only then), verify the signature with pub (the key the app
//     ships: a wrong secret fails here, not later), copy, sum.
func PrepareInstaller(version, dist, attached, out string, key func() (ed25519.PrivateKey, error), pub ed25519.PublicKey) (InstallerResult, error) {
	name := InstallerFileName(version)
	res := InstallerResult{Name: name}
	sum := func(data []byte) error {
		h := sha256.Sum256(data)
		res.Size, res.SHA256 = int64(len(data)), hex.EncodeToString(h[:])
		return appendFile(filepath.Join(out, "SHA256SUMS"), res.SHA256+"  "+name+"\n")
	}
	if attached != "" {
		data, err := os.ReadFile(attached)
		if err != nil {
			return res, err
		}
		res.Status = "attached"
		return res, sum(data)
	}
	data, err := os.ReadFile(filepath.Join(dist, name))
	if errors.Is(err, os.ErrNotExist) {
		res.Status = "not_built"
		return res, nil
	}
	if err != nil {
		return res, err
	}
	exeName := AssetFileName("windows", "amd64")
	published, err := os.ReadFile(filepath.Join(out, exeName))
	if errors.Is(err, os.ErrNotExist) {
		res.Status = "not_published"
		return res, nil
	}
	if err != nil {
		return res, err
	}
	built, err := os.ReadFile(filepath.Join(dist, exeName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return res, err
	}
	if !bytes.Equal(built, published) {
		res.Status = "mismatch"
		return res, nil
	}
	k, err := key()
	if err != nil {
		return res, err
	}
	sig := ed25519.Sign(k, data)
	if !ed25519.Verify(pub, data, sig) {
		return res, errors.New("GHOSTMAN_SIGNING_KEY is not the release key the app ships (internal/updater/pubkey.go) — the installer was not signed")
	}
	if err := os.WriteFile(filepath.Join(out, name), data, 0o644); err != nil {
		return res, err
	}
	if err := os.WriteFile(filepath.Join(out, name+".sig"), []byte(base64.StdEncoding.EncodeToString(sig)+"\n"), 0o644); err != nil {
		return res, err
	}
	res.Status = "attach"
	return res, sum(data)
}

// InstallerSummary renders the installer's line for the job summary.
func InstallerSummary(r InstallerResult) string {
	var b strings.Builder
	b.WriteString("\n#### Windows installer\n\n")
	switch r.Status {
	case "attach", "attached":
		what := "attached to the GitHub Release (+ .sig)"
		if r.Status == "attached" {
			what = "already attached — left untouched"
		}
		fmt.Fprintf(&b, "| File | Size | SHA-256 |\n| --- | --- | --- |\n| %s | %s | `%s` |\n\n%s.\n",
			r.Name, humanSize(r.Size), r.SHA256, what)
	case "not_built":
		fmt.Fprintf(&b, "%s was not built (see the Windows build job) — not attached.\n", r.Name)
	case "not_published":
		fmt.Fprintf(&b, "%s not attached: Windows is not published on the update server for this version.\n", r.Name)
	case "mismatch":
		fmt.Fprintf(&b, "%s not attached: this run's ghostman.exe is not the published one (Windows was published by an earlier run, "+
			"and a rebuild is never byte-identical) — the installer must wrap the published binary.\n", r.Name)
	}
	return b.String()
}

func humanSize(n int64) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", (n+1023)/1024)
}
