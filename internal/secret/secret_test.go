package secret

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestEncryptDecryptRotateAndKeyMismatch(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	k1, err := LoadOrCreateKey(dir)
	if err != nil {
		t.Fatalf("LoadOrCreateKey: %v", err)
	}
	info, err := os.Stat(filepath.Join(dir, CredentialKeyFileName))
	if err != nil {
		t.Fatalf("stat key file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected 0600 permissions, got %o", perm)
	}

	ct, err := Encrypt("ghp_supersecret", k1)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	pt, err := Decrypt(ct, k1)
	if err != nil || pt != "ghp_supersecret" {
		t.Fatalf("Decrypt got %q, err=%v", pt, err)
	}

	k2, err := DeriveKey("different-master-secret")
	if err != nil {
		t.Fatalf("DeriveKey: %v", err)
	}
	if _, err := Decrypt(ct, k2); !errors.Is(err, ErrKeyMismatch) {
		t.Fatalf("expected ErrKeyMismatch, got %v", err)
	}

	rotated, changed, err := Reencrypt(ct, k1, k2)
	if err != nil || !changed {
		t.Fatalf("Reencrypt failed: changed=%v err=%v", changed, err)
	}
	// Idempotent second run.
	rotated2, changed2, err := Reencrypt(rotated, k1, k2)
	if err != nil || changed2 || rotated2 != rotated {
		t.Fatalf("expected idempotent no-op, changed=%v err=%v", changed2, err)
	}
	pt2, err := Decrypt(rotated, k2)
	if err != nil || pt2 != "ghp_supersecret" {
		t.Fatalf("Decrypt after rotate got %q, err=%v", pt2, err)
	}
}

func TestDecodeKeyFormats(t *testing.T) {
	t.Parallel()
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(255 - i) // guarantees '+' and '/' in standard base64
	}
	cases := map[string]string{
		"raw_url": base64.RawURLEncoding.EncodeToString(raw),
		"pad_url": base64.URLEncoding.EncodeToString(raw),
		"std_pad": base64.StdEncoding.EncodeToString(raw),
		"std_raw": base64.RawStdEncoding.EncodeToString(raw),
		"hex_64":  hex.EncodeToString(raw),
	}
	for name, enc := range cases {
		got, err := DecodeKey("  " + enc + "\n")
		if err != nil {
			t.Fatalf("%s: DecodeKey failed: %v", name, err)
		}
		if !bytes.Equal(got, raw) {
			t.Fatalf("%s: decoded key mismatch", name)
		}
	}
	if _, err := DecodeKey("not-a-valid-key"); err == nil {
		t.Fatal("expected error for invalid key")
	}
	if _, err := DecodeKey(base64.StdEncoding.EncodeToString(raw[:16])); err == nil {
		t.Fatal("expected error for 16-byte key")
	}
}
