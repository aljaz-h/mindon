// Package secretbox encrypts small secrets (notification settings) with a key
// derived from the hub secret (MINDON_SECRET or /data/secret.key).
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

const prefix = "v1:"

// Box seals and opens values with AES-256-GCM.
type Box struct{ aead cipher.AEAD }

// New derives a key from the hub secret.
func New(secret []byte) (*Box, error) {
	if len(secret) == 0 {
		return nil, errors.New("secretbox: empty secret")
	}
	key := sha256.Sum256(append([]byte("mindon-secretbox-v1:"), secret...))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Seal encrypts plaintext into "v1:<base64(nonce|ciphertext)>".
func (b *Box) Seal(plain []byte) (string, error) {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := b.aead.Seal(nonce, nonce, plain, []byte(prefix))
	return prefix + base64.RawStdEncoding.EncodeToString(out), nil
}

// ErrWrongKey means the value was sealed with another secret.
var ErrWrongKey = errors.New("secretbox: cannot decrypt (was MINDON_SECRET or secret.key changed?)")

// Open decrypts a value produced by Seal.
func (b *Box) Open(sealed string) ([]byte, error) {
	if !strings.HasPrefix(sealed, prefix) {
		return nil, fmt.Errorf("secretbox: unknown format")
	}
	raw, err := base64.RawStdEncoding.DecodeString(sealed[len(prefix):])
	if err != nil {
		return nil, fmt.Errorf("secretbox: %w", err)
	}
	n := b.aead.NonceSize()
	if len(raw) < n {
		return nil, ErrWrongKey
	}
	plain, err := b.aead.Open(nil, raw[:n], raw[n:], []byte(prefix))
	if err != nil {
		return nil, ErrWrongKey
	}
	return plain, nil
}
