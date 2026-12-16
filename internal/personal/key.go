package personal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/luminyra/seal"

	"github.com/luminyra/weir/internal/domain/access"
	"github.com/luminyra/weir/internal/port/gateway"
)

var errInvalidKey = errors.New("invalid personal key file")

// LoadKey returns the personal API key kept at path, generating it on the
// first start. The key file is separate from the CLI and plugin logins
// and must stay private (0600).
func LoadKey(path string) (seal.APIKey, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return seal.APIKey{}, err
	}
	key, err := createKey(path)
	if errors.Is(err, os.ErrExist) {
		return readKey(path)
	}
	return key, err
}

// createKey writes a new key to path. It fails with [os.ErrExist] rather
// than replace a key that owns a workspace.
func createKey(path string) (seal.APIKey, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return seal.APIKey{}, err
	}
	raw, record, err := seal.GenerateAPIKey(gateway.KeyPrefix)
	if err == nil {
		_, err = fmt.Fprintln(f, raw)
	}
	return record, errors.Join(err, f.Close())
}

// readKey reads the key at path, which must be a private regular file.
func readKey(path string) (seal.APIKey, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return seal.APIKey{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return seal.APIKey{}, fmt.Errorf("expected a private key file (0600) at %s", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return seal.APIKey{}, err
	}
	return parseKey(strings.TrimSpace(string(data)))
}

// parseKey returns the record of a raw key, which the gateway's verifier
// must accept.
func parseKey(raw string) (seal.APIKey, error) {
	parts := strings.Split(raw, "_")
	if len(parts) != 3 || parts[0] != gateway.KeyPrefix {
		return seal.APIKey{}, errInvalidKey
	}
	record := seal.APIKey{Subject: "local", ID: parts[1], Hash: seal.HashAPIKey(raw)}
	v, err := seal.NewAPIKeyVerifier(seal.APIKeyConfig{Prefix: gateway.KeyPrefix, Store: seal.StaticAPIKeys(record)})
	if err != nil {
		return seal.APIKey{}, err
	}
	if _, err := v.Verify(context.Background(), raw); err != nil {
		return seal.APIKey{}, errInvalidKey
	}
	return record, nil
}

// previewKey returns the key at path for a preview, which creates
// nothing: none before the first start.
func previewKey(path string) (access.Key, error) {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return access.Key{}, nil
	} else if err != nil {
		return access.Key{}, err
	}
	record, err := readKey(path)
	if err != nil {
		return access.Key{}, err
	}
	return access.Key{ID: record.ID, Hash: record.Hash}, nil
}
