package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKeygen(t *testing.T) {
	// Inside a repository: refused.
	repo := t.TempDir()
	_ = os.Mkdir(filepath.Join(repo, ".git"), 0o755)
	if err := run(filepath.Join(repo, "sub", "k.key")); err == nil || !strings.Contains(err.Error(), "inside the git repository") {
		t.Fatalf("in repo: %v", err)
	}
	out := filepath.Join(t.TempDir(), "release.key")
	if err := run(out); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		t.Fatalf("key file: %v %d", err, len(raw))
	}
	// Never overwritten.
	if err := run(out); err == nil {
		t.Fatal("an existing key must not be overwritten")
	}
}
