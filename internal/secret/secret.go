// Package secret encrypts provider credentials at rest with AES-256-GCM.
//
// A sealed value is "wenc1:<key id>:<base64url(nonce || ciphertext)>". The
// key ID names the key that sealed it, so a keyring that holds the current
// key and the previous ones opens values sealed before a rotation, and
// [Keyring.Stale] finds the values to seal again. The additional data binds
// a value to its owner, such as a provider's ID, so a value copied to
// another row does not open.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

const prefix = "wenc1:"

// ErrOpen reports a value that does not open: malformed, sealed with an
// unknown key, tampered with, or bound to another owner.
var ErrOpen = errors.New("secret: cannot open the value")

// Keyring seals with its primary key and opens with any of its keys.
type Keyring struct {
	primary string
	aeads   map[string]cipher.AEAD
}

// NewKeyring returns a keyring whose primary key is keys[primary]. Each key
// must be 32 bytes. Key IDs must not contain ':'.
func NewKeyring(primary string, keys map[string][]byte) (*Keyring, error) {
	if _, ok := keys[primary]; !ok {
		return nil, fmt.Errorf("secret: no key with the primary ID %q", primary)
	}
	k := &Keyring{primary: primary, aeads: make(map[string]cipher.AEAD, len(keys))}
	for id, key := range keys {
		if id == "" || strings.Contains(id, ":") {
			return nil, fmt.Errorf("secret: invalid key ID %q", id)
		}
		if len(key) != 32 {
			return nil, fmt.Errorf("secret: key %q has %d bytes, want 32", id, len(key))
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			return nil, err
		}
		k.aeads[id] = aead
	}
	return k, nil
}

// ParseKey decodes a base64 key, standard or URL alphabet, padded or not.
func ParseKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			if len(b) != 32 {
				return nil, fmt.Errorf("secret: key has %d bytes, want 32", len(b))
			}
			return b, nil
		}
	}
	return nil, errors.New("secret: key is not base64")
}

// NewKey returns a random key, base64 encoded, for configuration.
func NewKey() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

// Seal encrypts plaintext for owner with the primary key. An empty
// plaintext seals to the empty string.
func (k *Keyring) Seal(plaintext, owner string) string {
	if plaintext == "" {
		return ""
	}
	aead := k.aeads[k.primary]
	nonce := make([]byte, aead.NonceSize(), aead.NonceSize()+len(plaintext)+aead.Overhead())
	_, _ = rand.Read(nonce)
	sealed := aead.Seal(nonce, nonce, []byte(plaintext), []byte(owner))
	return prefix + k.primary + ":" + base64.RawURLEncoding.EncodeToString(sealed)
}

// Open decrypts a value sealed for owner. The empty string opens to the
// empty string.
func (k *Keyring) Open(value, owner string) (string, error) {
	if value == "" {
		return "", nil
	}
	rest, ok := strings.CutPrefix(value, prefix)
	if !ok {
		return "", ErrOpen
	}
	id, data, ok := strings.Cut(rest, ":")
	aead := k.aeads[id]
	if !ok || aead == nil {
		return "", ErrOpen
	}
	sealed, err := base64.RawURLEncoding.DecodeString(data)
	if err != nil || len(sealed) < aead.NonceSize()+aead.Overhead() {
		return "", ErrOpen
	}
	plain, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], []byte(owner))
	if err != nil {
		return "", ErrOpen
	}
	return string(plain), nil
}

// Stale reports whether value was sealed with a key other than the primary.
func (k *Keyring) Stale(value string) bool {
	rest, ok := strings.CutPrefix(value, prefix)
	if !ok {
		return value != ""
	}
	id, _, _ := strings.Cut(rest, ":")
	return id != k.primary
}
