// Package secret encrypts credentials stored at rest using AES-256-GCM with a
// dedicated 256-bit key loaded from CADENCE_CREDENTIAL_KEY or a mode-0600 key
// file in the config directory. Ciphertexts are versioned and key-ID tagged
// ("v1:<keyid>:<b64>") so wrong keys are detected before decryption and key
// rotation is atomic and idempotent.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/hkdf"
)

const (
	keyInfo               = "cadence/git-credential/v1"
	CredentialKeyEnv      = "CADENCE_CREDENTIAL_KEY"
	CredentialKeyFileName = "credential.key"
	CiphertextVersion     = "v1"
)

var (
	ErrNoKey                    = errors.New("secret: no credential encryption key available")
	ErrKeyMismatch              = errors.New("secret: ciphertext was encrypted with a different key")
	ErrUnknownCiphertextVersion = errors.New("secret: unknown ciphertext version")
)

// DeriveKey derives a 32-byte key deterministically via HKDF-SHA256.
func DeriveKey(masterSecret string) ([]byte, error) {
	if masterSecret == "" {
		return nil, ErrNoKey
	}
	key := make([]byte, 32)
	r := hkdf.New(sha256.New, []byte(masterSecret), nil, []byte(keyInfo))
	if _, err := io.ReadFull(r, key); err != nil {
		return nil, fmt.Errorf("secret: derive key: %w", err)
	}
	return key, nil
}

// EncodeKey renders a 32-byte key as raw base64url.
func EncodeKey(key []byte) string {
	return base64.RawURLEncoding.EncodeToString(key)
}

// DecodeKey parses a 32-byte key encoded as raw/padded base64url, standard
// base64 (e.g. `openssl rand -base64 32`), or 64-character hex (`openssl rand -hex 32`).
func DecodeKey(encoded string) ([]byte, error) {
	s := strings.TrimSpace(encoded)
	if s == "" {
		return nil, ErrNoKey
	}
	if len(s) == 64 {
		if raw, err := hex.DecodeString(s); err == nil && len(raw) == 32 {
			return raw, nil
		}
	}
	encodings := []*base64.Encoding{
		base64.RawURLEncoding,
		base64.URLEncoding,
		base64.StdEncoding,
		base64.RawStdEncoding,
	}
	var lastErr error
	for _, enc := range encodings {
		raw, err := enc.DecodeString(s)
		if err == nil {
			if len(raw) != 32 {
				return nil, fmt.Errorf("secret: key must be 32 bytes, got %d", len(raw))
			}
			return raw, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("secret: decode key: %w", lastErr)
}

// KeyID returns a non-secret 8-hex-char fingerprint of key (safe to log).
func KeyID(key []byte) string {
	sum := sha256.Sum256(key)
	return hex.EncodeToString(sum[:4])
}

// CiphertextKeyID reports the key ID embedded in a versioned ciphertext.
func CiphertextKeyID(encoded string) (id string, ok bool) {
	version, keyID, _, split := splitCiphertext(encoded)
	if !split || version != CiphertextVersion {
		return "", false
	}
	return keyID, true
}

func splitCiphertext(encoded string) (version, keyID, payload string, ok bool) {
	parts := strings.SplitN(encoded, ":", 3)
	if len(parts) != 3 {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

// LoadOrCreateKey resolves the encryption key:
//  1. CADENCE_CREDENTIAL_KEY env var
//  2. <configDir>/credential.key (0600)
//  3. Fresh CSPRNG 32-byte key atomically written to <configDir>/credential.key (0600).
func LoadOrCreateKey(configDir string) ([]byte, error) {
	if env := os.Getenv(CredentialKeyEnv); env != "" {
		return DecodeKey(env)
	}
	if configDir == "" {
		return nil, ErrNoKey
	}

	path := filepath.Join(configDir, CredentialKeyFileName)
	if data, err := os.ReadFile(path); err == nil {
		return DecodeKey(string(data))
	}

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("secret: generate key: %w", err)
	}
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return nil, fmt.Errorf("secret: create config dir: %w", err)
	}

	// Atomic write so another process never sees a truncated key file.
	tmp, err := os.CreateTemp(configDir, ".credential.key.*")
	if err != nil {
		return nil, fmt.Errorf("secret: create temp key file: %w", err)
	}
	tmpPath := tmp.Name()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("secret: chmod temp key file: %w", err)
	}
	if _, err := tmp.WriteString(EncodeKey(key)); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("secret: write temp key file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("secret: close temp key file: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("secret: rename key file: %w", err)
	}
	return key, nil
}

// Encrypt seals plaintext with AES-256-GCM as "v1:<keyid>:<b64>".
func Encrypt(plaintext string, key []byte) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	if len(key) != 32 {
		return "", errors.New("secret: key must be 32 bytes")
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("secret: new cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("secret: new gcm: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("secret: nonce: %w", err)
	}

	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return CiphertextVersion + ":" + KeyID(key) + ":" + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// Decrypt opens a value produced by Encrypt.
func Decrypt(encoded string, key []byte) (string, error) {
	if encoded == "" {
		return "", nil
	}
	if len(key) != 32 {
		return "", errors.New("secret: key must be 32 bytes")
	}

	payload := encoded
	if version, keyID, body, ok := splitCiphertext(encoded); ok {
		if version != CiphertextVersion {
			return "", fmt.Errorf("%w: %q", ErrUnknownCiphertextVersion, version)
		}
		if want := KeyID(key); keyID != want {
			return "", fmt.Errorf("%w (ciphertext key id %s, current key id %s)", ErrKeyMismatch, keyID, want)
		}
		payload = body
	}

	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return "", fmt.Errorf("secret: decode: %w", err)
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("secret: new cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("secret: new gcm: %w", err)
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("secret: ciphertext too short")
	}

	nonce, ciphertext := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("secret: decrypt: %w", err)
	}
	return string(plaintext), nil
}

// Reencrypt rotates ciphertext from oldKey to newKey idempotently.
func Reencrypt(encoded string, oldKey, newKey []byte) (string, bool, error) {
	if encoded == "" {
		return "", false, nil
	}
	if id, ok := CiphertextKeyID(encoded); ok && id == KeyID(newKey) {
		return encoded, false, nil
	}
	plaintext, err := Decrypt(encoded, oldKey)
	if err != nil {
		return "", false, err
	}
	out, err := Encrypt(plaintext, newKey)
	if err != nil {
		return "", false, err
	}
	return out, true, nil
}
