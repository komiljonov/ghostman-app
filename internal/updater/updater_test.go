package updater

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSemver(t *testing.T) {
	for _, bad := range []string{"", "1.4", "v1.4.0", "1.04.0", "1.4.0-rc1", "1.4.0+b", "a.b.c", "1..0", "dev", "+1.2.3"} {
		if _, err := ParseSemver(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	cases := []struct {
		cand, cur string
		newer     bool
	}{
		{"1.10.0", "1.9.0", true}, {"1.4.1", "1.4.0", true}, {"2.0.0", "1.99.99", true},
		{"1.4.0", "1.4.0", false}, {"1.3.9", "1.4.0", false}, // never downgrade
		{"9.9.9", DevVersion, false}, // dev builds are never offered anything
		{"bogus", "1.0.0", false},
	}
	for _, c := range cases {
		if got := IsNewer(c.cand, c.cur); got != c.newer {
			t.Errorf("IsNewer(%q, %q) = %v", c.cand, c.cur, got)
		}
	}
}

func signed(t *testing.T, data []byte) (pub ed25519.PublicKey, sha, sig string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return pub, hex.EncodeToString(sum[:]), base64.StdEncoding.EncodeToString(ed25519.Sign(priv, data))
}

func TestVerify(t *testing.T) {
	data := bytes.Repeat([]byte("ghostman binary "), 1000)
	pub, sha, sig := signed(t, data)
	dir := t.TempDir()
	good := filepath.Join(dir, "good")
	_ = os.WriteFile(good, data, 0o600)
	if err := Verify(good, sha, sig, pub); err != nil {
		t.Fatalf("good file: %v", err)
	}
	// One tampered byte: the checksum fails (the hosted file was changed).
	bad := append([]byte(nil), data...)
	bad[500] ^= 1
	tampered := filepath.Join(dir, "tampered")
	_ = os.WriteFile(tampered, bad, 0o600)
	if err := Verify(tampered, sha, sig, pub); !errors.Is(err, ErrVerify) || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("tampered: %v", err)
	}
	// The sha matches a tampered file but the signature does not (both were replaced).
	sum := sha256.Sum256(bad)
	if err := Verify(tampered, hex.EncodeToString(sum[:]), sig, pub); !errors.Is(err, ErrVerify) || !strings.Contains(err.Error(), "signature") {
		t.Fatalf("tampered + matching sha: %v", err)
	}
	// Signed with another key.
	other, _, _ := signed(t, data)
	if err := Verify(good, sha, sig, other); !errors.Is(err, ErrVerify) {
		t.Fatalf("wrong key: %v", err)
	}
	if _, err := ParsePublicKey(""); err == nil {
		t.Fatal("an empty key must be refused")
	}
	if k, err := ParsePublicKey(base64.StdEncoding.EncodeToString(pub)); err != nil || !bytes.Equal(k, pub) {
		t.Fatal("round trip")
	}
}

// Apply against a temp copy of a dummy executable: swapped, rollback kept.
func TestApplySwapsAndKeepsRollback(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "ghostman.exe")
	_ = os.WriteFile(exe, []byte("old version"), 0o755)
	newFile := filepath.Join(dir, "download")
	_ = os.WriteFile(newFile, []byte("new version"), 0o600)
	if !Writable(exe) {
		t.Fatal("a temp dir is writable")
	}
	if err := Apply(exe, newFile); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "new version" {
		t.Fatalf("exe = %q", b)
	}
	if b, _ := os.ReadFile(OldPath(exe)); string(b) != "old version" {
		t.Fatalf("rollback = %q", b)
	}
	// A second update replaces the previous rollback copy.
	_ = os.WriteFile(newFile, []byte("newer"), 0o600)
	if err := Apply(exe, newFile); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(OldPath(exe)); string(b) != "new version" {
		t.Fatalf("rollback after second update = %q", b)
	}
}

func TestUnwritableLocation(t *testing.T) {
	if Writable(filepath.Join(t.TempDir(), "missing-dir", "ghostman")) {
		t.Fatal("a directory that cannot take files is not writable")
	}
}

func TestClientLatestAndDownload(t *testing.T) {
	data := []byte("binary-bytes")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/releases/latest" && r.URL.Query().Get("os") == "windows":
			_, _ = w.Write([]byte(`{"version":"1.2.0","notes":"hi","assets":[{"os":"windows","arch":"amd64","size":12,"url":"/api/v1/releases/1.2.0/download/windows/amd64"}]}`))
		case r.URL.Path == "/api/v1/releases/latest":
			w.WriteHeader(http.StatusNotFound) // no asset for this platform (macOS today)
		case strings.HasSuffix(r.URL.Path, "/download/windows/amd64"):
			_, _ = w.Write(data)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL)
	c.OS, c.Arch = "darwin", "arm64"
	if _, err := c.Latest(context.Background()); !errors.Is(err, ErrNoRelease) {
		t.Fatalf("darwin: %v", err)
	}
	c.OS, c.Arch = "windows", "amd64"
	r, err := c.Latest(context.Background())
	if err != nil || r.Version != "1.2.0" {
		t.Fatalf("latest: %+v %v", r, err)
	}
	a, _ := r.Asset("windows", "amd64")
	var last int64
	path, err := Download(context.Background(), c.HTTP, c.URL(a.URL), a.Size, t.TempDir(), func(done, _ int64) { last = done })
	if err != nil || last != 12 {
		t.Fatalf("download: %v (progress %d)", err, last)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, data) {
		t.Fatal("content")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Download(ctx, c.HTTP, c.URL(a.URL), 0, t.TempDir(), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestNotesHTMLIsSanitized(t *testing.T) {
	out := NotesHTML("## 1.4.0\n\n- **Faster** sends\n\n<script>alert(1)</script>\n\n<img src=x onerror=alert(1)>\n\n[docs](https://ghostman.uz) [bad](javascript:alert(1))")
	for _, bad := range []string{"<script", "onerror", "javascript:", "<img"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q survived:\n%s", bad, out)
		}
	}
	for _, want := range []string{"<h2>1.4.0</h2>", "<strong>Faster</strong>", `<a href="https://ghostman.uz">docs</a>`} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}
