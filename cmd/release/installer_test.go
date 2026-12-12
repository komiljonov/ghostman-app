package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareInstaller(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
	const v = "1.4.0"
	name := InstallerFileName(v)
	exe := AssetFileName("windows", "amd64")
	keyLoads := 0
	key := func() (ed25519.PrivateKey, error) { keyLoads++; return priv, nil }

	// setup: dist = this run's build, out = the mirror of the update server.
	setup := func(t *testing.T, installer, built, published string) (string, string) {
		dist, out := t.TempDir(), t.TempDir()
		write := func(dir, n, data string) {
			if data != "" {
				if err := os.WriteFile(filepath.Join(dir, n), []byte(data), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		write(dist, name, installer)
		write(dist, exe, built)
		write(out, exe, published)
		write(out, "SHA256SUMS", "aaaa  "+exe+"\n")
		return dist, out
	}

	t.Run("wraps the published exe: signed, copied, summed", func(t *testing.T) {
		dist, out := setup(t, "SETUP", "EXE", "EXE")
		r, err := PrepareInstaller(v, dist, "", out, key, pub)
		if err != nil || r.Status != "attach" || r.Size != 5 || len(r.SHA256) != 64 {
			t.Fatalf("%+v %v", r, err)
		}
		if b, _ := os.ReadFile(filepath.Join(out, name)); string(b) != "SETUP" {
			t.Fatalf("copied %q", b)
		}
		sigText, _ := os.ReadFile(filepath.Join(out, name+".sig"))
		sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigText)))
		if err != nil || !ed25519.Verify(pub, []byte("SETUP"), sig) {
			t.Fatalf("signature %q does not verify: %v", sigText, err)
		}
		sums, _ := os.ReadFile(filepath.Join(out, "SHA256SUMS"))
		if string(sums) != "aaaa  "+exe+"\n"+r.SHA256+"  "+name+"\n" {
			t.Fatalf("SHA256SUMS:\n%s", sums)
		}
		s := InstallerSummary(r)
		if !strings.Contains(s, name) || !strings.Contains(s, r.SHA256) || !strings.Contains(s, "1 KB") || !strings.Contains(s, "attached to the GitHub Release") {
			t.Fatalf("summary:\n%s", s)
		}
	})

	cases := []struct {
		name, installer, built, published, status, says string
	}{
		{"a re-run: rebuilt exe differs from the published one", "SETUP", "EXE2", "EXE", "mismatch", "not the published one"},
		{"no installer built", "", "EXE", "EXE", "not_built", "was not built"},
		{"windows not on the update server", "SETUP", "EXE", "", "not_published", "not published"},
		{"installer without its exe in the artifact", "SETUP", "", "EXE", "mismatch", "not the published one"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dist, out := setup(t, c.installer, c.built, c.published)
			before := keyLoads
			r, err := PrepareInstaller(v, dist, "", out, key, pub)
			if err != nil || r.Status != c.status {
				t.Fatalf("%+v %v", r, err)
			}
			if keyLoads != before {
				t.Fatal("the signing key was loaded for an installer that is not attached")
			}
			if _, err := os.Stat(filepath.Join(out, name)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("an installer that is not attached was put into the release dir")
			}
			if sums, _ := os.ReadFile(filepath.Join(out, "SHA256SUMS")); strings.Contains(string(sums), name) {
				t.Fatalf("SHA256SUMS lists it:\n%s", sums)
			}
			if s := InstallerSummary(r); !strings.Contains(s, c.says) {
				t.Fatalf("summary:\n%s", s)
			}
		})
	}

	t.Run("already attached: checksum line only, no key", func(t *testing.T) {
		_, out := setup(t, "", "", "EXE")
		got := filepath.Join(out, name)
		_ = os.WriteFile(got, []byte("ATTACHED"), 0o644)
		before := keyLoads
		r, err := PrepareInstaller(v, "", got, out, key, pub)
		if err != nil || r.Status != "attached" || keyLoads != before {
			t.Fatalf("%+v %v loads=%d", r, err, keyLoads-before)
		}
		if sums, _ := os.ReadFile(filepath.Join(out, "SHA256SUMS")); !strings.Contains(string(sums), r.SHA256+"  "+name) {
			t.Fatalf("SHA256SUMS:\n%s", sums)
		}
		if s := InstallerSummary(r); !strings.Contains(s, "already attached") {
			t.Fatalf("summary:\n%s", s)
		}
	})

	t.Run("a signing key that is not the app's: refused, nothing written", func(t *testing.T) {
		dist, out := setup(t, "SETUP", "EXE", "EXE")
		_, err := PrepareInstaller(v, dist, "", out, key, otherPub)
		if err == nil || !strings.Contains(err.Error(), "not the release key") {
			t.Fatalf("err = %v", err)
		}
		if _, err := os.Stat(filepath.Join(out, name+".sig")); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("a .sig was written")
		}
	})

	t.Run("no key: the error", func(t *testing.T) {
		dist, out := setup(t, "SETUP", "EXE", "EXE")
		_, err := PrepareInstaller(v, dist, "", out, func() (ed25519.PrivateKey, error) { return LoadSigningKey("") }, pub)
		if err == nil || !strings.Contains(err.Error(), "GHOSTMAN_SIGNING_KEY") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestParseInstaller(t *testing.T) {
	for _, args := range [][]string{
		{"installer", "--version", "1.4.0", "--assets-dir", "dist"},                                  // no --out
		{"installer", "--version", "1.4.0", "--out", "o"},                                            // neither
		{"installer", "--version", "1.4.0", "--out", "o", "--assets-dir", "dist", "--attached", "x"}, // both
	} {
		if _, _, err := parse(args); err == nil {
			t.Fatalf("%v: accepted", args)
		}
	}
	cmd, o, err := parse([]string{"installer", "--version", "v1.4.0", "--out", "o", "--assets-dir", "dist"})
	if err != nil || cmd != "installer" || o.version != "1.4.0" || o.assetsDir != "dist" {
		t.Fatalf("%s %+v %v", cmd, o, err)
	}
	// The installer is never an update-server asset.
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, InstallerFileName("1.4.0")), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, InstallerFileName("1.4.0")+".sig"), []byte("x"), 0o644)
	if a, err := DiscoverAssets(dir); err != nil || len(a) != 0 {
		t.Fatalf("discovered %v %v", a, err)
	}
}
