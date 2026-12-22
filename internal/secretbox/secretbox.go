// Package secretbox encrypts small secrets (SMTP password, TOTP seeds) at rest
// with AES-256-GCM.
//
// The key comes from DRIVESTEAD_SECRET_KEY(_FILE) or, if unset, from
// <data>/secret.key, generated on first start with mode 0600. Ciphertexts are
// "v1:" + base64(nonce || ciphertext). The associated data binds each
// ciphertext to its purpose so a value can't be swapped into another field.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Box encrypts and decrypts with one key.
type Box struct {
	aead   cipher.AEAD
	macKey []byte
}

// KeyFileName is the auto-generated key file inside the data dir.
const KeyFileName = "secret.key"

// Load returns a Box using explicit (hex or any string, hashed to 32 bytes)
// key material, or the key file in dataDir, creating it if needed.
func Load(explicit, dataDir string) (*Box, error) {
	var key []byte
	if explicit != "" {
		if len(explicit) < 32 {
			return nil, errors.New("DRIVESTEAD_SECRET_KEY must be at least 32 characters")
		}
		k := sha256.Sum256([]byte(explicit))
		key = k[:]
	} else {
		path := filepath.Join(dataDir, KeyFileName)
		b, err := os.ReadFile(path) // #nosec G304 -- path comes from operator config or is validated/constructed server-side
		switch {
		case errors.Is(err, fs.ErrNotExist):
			raw := make([]byte, 32)
			if _, err := rand.Read(raw); err != nil {
				return nil, err
			}
			f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- path comes from operator config or is validated/constructed server-side
			if err != nil {
				return nil, fmt.Errorf("create %s: %w", path, err)
			}
			if _, err := f.WriteString(hex.EncodeToString(raw) + "\n"); err != nil {
				f.Close()
				return nil, err
			}
			if err := f.Close(); err != nil {
				return nil, err
			}
			key = raw
		case err != nil:
			return nil, err
		default:
			raw, err := hex.DecodeString(strings.TrimSpace(string(b)))
			if err != nil || len(raw) != 32 {
				return nil, fmt.Errorf("%s is not a 64-character hex key", path)
			}
			key = raw
		}
	}
	return New(key)
}

// New builds a Box from a 32-byte key.
func New(key []byte) (*Box, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// A separate key for MAC, so the encryption key is used for one thing.
	h := hmac.New(sha256.New, key)
	h.Write([]byte("vet mac key"))
	return &Box{aead: aead, macKey: h.Sum(nil)}, nil
}

// MAC returns a tag that only this key can produce for data and purpose.
func (b *Box) MAC(purpose, data string) string {
	h := hmac.New(sha256.New, b.macKey)
	h.Write([]byte(purpose + "\x00" + data))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// Seal encrypts plaintext for the given purpose.
func (b *Box) Seal(purpose, plaintext string) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := b.aead.Seal(nonce, nonce, []byte(plaintext), []byte(purpose))
	return "v1:" + base64.RawStdEncoding.EncodeToString(ct), nil
}

// Open decrypts a value produced by Seal with the same purpose.
func (b *Box) Open(purpose, sealed string) (string, error) {
	raw, ok := strings.CutPrefix(sealed, "v1:")
	if !ok {
		return "", errors.New("unknown ciphertext version")
	}
	ct, err := base64.RawStdEncoding.DecodeString(raw)
	if err != nil {
		return "", err
	}
	ns := b.aead.NonceSize()
	if len(ct) < ns {
		return "", errors.New("ciphertext too short")
	}
	pt, err := b.aead.Open(nil, ct[:ns], ct[ns:], []byte(purpose))
	if err != nil {
		return "", errors.New("decryption failed (wrong DRIVESTEAD_SECRET_KEY or secret.key?)")
	}
	return string(pt), nil
}
