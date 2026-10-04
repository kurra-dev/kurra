// Package credential seals and opens the secrets kurra stores at rest and
// has to present again later: upstream credentials, and a tenant bucket's
// static access key. AES-256-GCM under one deployment-wide key; see
// SetEncryptionKey.
package credential

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"sync"
)

var (
	keyMu sync.Mutex
	key   []byte
)

// SetEncryptionKey sets the AES-256-GCM key Seal/Open use to encrypt
// credential secrets at rest. Call once at startup, before serving
// requests — cmd/kurra does this from
// config.CredentialEncryptionKey, mirroring internal/registry/terraform's
// SetSigningKey exactly. In a highly-available deployment (multiple
// instances behind a load balancer), every instance must be given the
// *same* key, or a credential sealed by one instance can't be opened by
// another. If never called, a random key is generated on first use —
// fine for a single instance, not for more than one.
func SetEncryptionKey(k []byte) {
	keyMu.Lock()
	defer keyMu.Unlock()
	key = k
}

func getKey() []byte {
	keyMu.Lock()
	defer keyMu.Unlock()
	if key == nil {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			panic("credential: generate encryption key: " + err.Error())
		}
	}
	return key
}

// Seal encrypts secret for storage. The returned bytes are safe to persist
// as-is (the nonce is prepended) — pass them to Open to recover secret.
func Seal(secret string) ([]byte, error) {
	gcm, err := newGCM()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("credential: generate nonce: %w", err)
	}
	return gcm.Seal(nonce, nonce, []byte(secret), nil), nil
}

// Open decrypts a value produced by Seal.
func Open(ciphertext []byte) (string, error) {
	gcm, err := newGCM()
	if err != nil {
		return "", err
	}
	if len(ciphertext) < gcm.NonceSize() {
		return "", errors.New("credential: ciphertext too short")
	}
	nonce, encrypted := ciphertext[:gcm.NonceSize()], ciphertext[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, encrypted, nil)
	if err != nil {
		return "", fmt.Errorf("credential: decrypt: %w", err)
	}
	return string(plain), nil
}

func newGCM() (cipher.AEAD, error) {
	block, err := aes.NewCipher(getKey())
	if err != nil {
		return nil, fmt.Errorf("credential: new cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("credential: new gcm: %w", err)
	}
	return gcm, nil
}
