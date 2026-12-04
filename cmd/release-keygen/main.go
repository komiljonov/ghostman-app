// Command release-keygen creates the ed25519 keypair releases are signed with.
//
//	go run ./cmd/release-keygen -out C:\secure\ghostman-release.key
//
// It prints the PUBLIC key (paste it into internal/updater/pubkey.go) and writes
// the PRIVATE key (base64, 64 bytes) to -out, which must be outside any git
// repository and must not exist yet. Keep that file safe: it goes into the CI
// secret GHOSTMAN_SIGNING_KEY; if it is lost, installed apps can only be moved to
// a new key by a release signed with the OLD one (README "Releasing").
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	out := flag.String("out", "", "where to write the PRIVATE key (outside the repository)")
	flag.Parse()
	if err := run(*out); err != nil {
		fmt.Fprintln(os.Stderr, "release-keygen:", err)
		os.Exit(1)
	}
}

func run(out string) error {
	if out == "" {
		return errors.New("-out <path for the private key> is required (outside the repository)")
	}
	abs, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	if repo := gitRoot(filepath.Dir(abs)); repo != "" {
		return fmt.Errorf("%s is inside the git repository %s — keep the private key out of every repository", abs, repo)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	// O_EXCL: never overwrite an existing key.
	f, err := os.OpenFile(abs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("could not create %s (it must not exist yet): %w", abs, err)
	}
	if _, err := f.WriteString(base64.StdEncoding.EncodeToString(priv) + "\n"); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Println("Private key written to", abs, "— keep it secret, back it up, never commit it.")
	fmt.Println()
	fmt.Println("Public key (paste into internal/updater/pubkey.go, ReleasePublicKey):")
	fmt.Println(base64.StdEncoding.EncodeToString(pub))
	return nil
}

// gitRoot returns the repository containing dir ("" = none).
func gitRoot(dir string) string {
	for d := dir; ; {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		parent := filepath.Dir(d)
		if parent == d {
			return ""
		}
		d = parent
	}
}
