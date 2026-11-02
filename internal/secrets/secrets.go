// Package secrets provides reversible encryption for user-supplied provider
// credentials. Keys are never derived from user passwords; they come from
// APP_SECRET or a generated key file in the data directory.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const keySize = 32

// Box encrypts and decrypts small secrets with AES-256-GCM.
type Box struct {
	key     []byte
	version int
}

// Open loads a key from encodedKey when supplied, otherwise from
// <dataDir>/secret.key. A missing key file is generated with 0600 permissions.
func Open(dataDir, encodedKey string) (*Box, error) {
	if key, ok, err := decodeKey(encodedKey); err != nil {
		return nil, err
	} else if ok {
		return &Box{key: key, version: 1}, nil
	}
	path := filepath.Join(dataDir, "secret.key")
	key, err := os.ReadFile(path)
	if err == nil {
		trimmed := strings.TrimSpace(string(key))
		if decoded, ok, derr := decodeKey(trimmed); derr == nil && ok {
			return &Box{key: decoded, version: 1}, nil
		}
		if len(key) == keySize {
			return &Box{key: key, version: 1}, nil
		}
		return nil, fmt.Errorf("secret key %s is not a 32-byte key", path)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read secret key: %w", err)
	}
	key = make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate secret key: %w", err)
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return Open(dataDir, "")
		}
		return nil, fmt.Errorf("create secret key: %w", err)
	}
	if _, err := f.Write(key); err != nil {
		f.Close()
		os.Remove(path)
		return nil, fmt.Errorf("write secret key: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(path)
		return nil, fmt.Errorf("close secret key: %w", err)
	}
	return &Box{key: key, version: 1}, nil
}

func decodeKey(value string) ([]byte, bool, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, false, nil
	}
	for _, decoder := range []func(string) ([]byte, error){
		base64.StdEncoding.DecodeString,
		base64.RawStdEncoding.DecodeString,
		hex.DecodeString,
	} {
		if b, err := decoder(value); err == nil && len(b) == keySize {
			return b, true, nil
		}
	}
	if len(value) == keySize {
		return []byte(value), true, nil
	}
	return nil, false, errors.New("APP_SECRET must be a 32-byte value encoded as base64 or hex")
}

// Version reports the key version used for newly encrypted values.
func (b *Box) Version() int { return b.version }

// Encrypt returns ciphertext and a random nonce.
func (b *Box) Encrypt(plaintext []byte) (ciphertext, nonce []byte, err error) {
	block, err := aes.NewCipher(b.key)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	nonce = make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	return gcm.Seal(nil, nonce, plaintext, nil), nonce, nil
}

// Decrypt opens a value produced by Encrypt.
func (b *Box) Decrypt(ciphertext, nonce []byte) ([]byte, error) {
	block, err := aes.NewCipher(b.key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, errors.New("invalid nonce")
	}
	return gcm.Open(nil, nonce, ciphertext, nil)
}
