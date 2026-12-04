package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/minio/selfupdate"
)

// ParsePublicKey decodes the compiled-in key (base64 of 32 bytes).
func ParsePublicKey(b64 string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("the release public key is missing or malformed")
	}
	return ed25519.PublicKey(raw), nil
}

// ErrVerify is every verification failure: nothing is replaced.
var ErrVerify = errors.New("the downloaded update failed verification — it was not installed")

// Verify checks a downloaded file against the release's sha256 and its ed25519
// signature (base64) made with the private half of pub.
func Verify(path, sha256Hex, sigB64 string, pub ed25519.PublicKey) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), strings.TrimSpace(sha256Hex)) {
		return fmt.Errorf("%w (checksum mismatch)", ErrVerify)
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sigB64))
	if err != nil || len(sig) != ed25519.SignatureSize || !ed25519.Verify(pub, data, sig) {
		return fmt.Errorf("%w (bad signature)", ErrVerify)
	}
	return nil
}

// Progress reports bytes downloaded of total (total 0 = unknown).
type Progress func(done, total int64)

// Download fetches an asset into a temp file (in dir; "" = the OS temp dir),
// reporting progress; ctx cancels. The caller removes the file.
func Download(ctx context.Context, hc *http.Client, url string, size int64, dir string, progress Progress) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", context.Canceled
		}
		return "", fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download failed: the server answered %d", resp.StatusCode)
	}
	total := resp.ContentLength
	if total <= 0 {
		total = size
	}
	f, err := os.CreateTemp(dir, "ghostman-update-*")
	if err != nil {
		return "", err
	}
	var done int64
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				_ = f.Close()
				_ = os.Remove(f.Name())
				return "", werr
			}
			done += int64(n)
			if progress != nil {
				progress(done, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
			if ctx.Err() != nil {
				return "", context.Canceled
			}
			return "", fmt.Errorf("download failed: %w", rerr)
		}
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// Writable reports whether the executable's directory can take the new binary
// (a system install on Linux, e.g. /usr/bin, cannot: "update it yourself").
func Writable(exe string) bool {
	f, err := os.CreateTemp(filepath.Dir(exe), ".ghostman-write-test-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// OldPath is where the replaced binary is kept (rollback).
func OldPath(exe string) string { return exe + ".old" }

// Apply swaps the executable at exe for the verified file at newPath; the old
// binary is kept at OldPath(exe) (on Windows the running exe can only be
// renamed, which selfupdate does). On failure selfupdate rolls back.
func Apply(exe, newPath string) error {
	f, err := os.Open(newPath)
	if err != nil {
		return err
	}
	defer f.Close()
	_ = os.Remove(OldPath(exe)) // a previous update's rollback copy (may still be locked on Windows: ignored)
	if err := selfupdate.Apply(f, selfupdate.Options{TargetPath: exe, OldSavePath: OldPath(exe)}); err != nil {
		if rerr := selfupdate.RollbackError(err); rerr != nil {
			return fmt.Errorf("the update failed and so did restoring the old version: %w", rerr)
		}
		return fmt.Errorf("the update could not be installed: %w", err)
	}
	return nil
}
