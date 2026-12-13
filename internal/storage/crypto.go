package storage

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"strings"
	"sync"
)

type keyBox struct {
	mu  sync.RWMutex
	key [32]byte
}

func newKeyBox(secret []byte) *keyBox {
	kb := &keyBox{}
	kb.set(secret)
	return kb
}

func (kb *keyBox) set(secret []byte) {
	kb.mu.Lock()
	defer kb.mu.Unlock()
	kb.key = sha256.Sum256(secret)
}

func (kb *keyBox) get() [32]byte {
	kb.mu.RLock()
	defer kb.mu.RUnlock()
	return kb.key
}

func (kb *keyBox) seal(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	k := kb.get()
	block, err := aes.NewCipher(k[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return "v1:" + base64.StdEncoding.EncodeToString(ciphertext), nil
}

func (kb *keyBox) unseal(encoded string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	if !strings.HasPrefix(encoded, "v1:") {
		return "", errors.New("unsupported secret format")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, "v1:"))
	if err != nil {
		return "", err
	}
	k := kb.get()
	block, err := aes.NewCipher(k[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	ns := gcm.NonceSize()
	if len(raw) < ns {
		return "", errors.New("corrupted encrypted secret")
	}
	plain, err := gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}
