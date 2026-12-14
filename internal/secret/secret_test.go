package secret

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func ring(t *testing.T, primary string, ids ...string) *Keyring {
	t.Helper()
	keys := map[string][]byte{}
	for i, id := range ids {
		keys[id] = bytes.Repeat([]byte{byte(i + 1)}, 32)
	}
	k, err := NewKeyring(primary, keys)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSealOpen(t *testing.T) {
	k := ring(t, "a", "a")
	v := k.Seal("sk-123", "owner")
	if !strings.HasPrefix(v, "wenc1:a:") || strings.Contains(v, "sk-123") {
		t.Fatalf("sealed = %q", v)
	}
	got, err := k.Open(v, "owner")
	if err != nil || got != "sk-123" {
		t.Fatalf("Open = %q, %v", got, err)
	}
	if v2 := k.Seal("sk-123", "owner"); v2 == v {
		t.Fatal("nonce reused")
	}
	if _, err := k.Open(v, "other"); !errors.Is(err, ErrOpen) {
		t.Fatalf("other owner: %v", err)
	}
	if k.Seal("", "o") != "" {
		t.Fatal("empty plaintext")
	}
	if got, err := k.Open("", "o"); got != "" || err != nil {
		t.Fatal("empty value")
	}
}

func TestRotation(t *testing.T) {
	old := ring(t, "a", "a")
	v := old.Seal("secret", "o")
	rotated := ring(t, "b", "a", "b")
	if got, err := rotated.Open(v, "o"); err != nil || got != "secret" {
		t.Fatalf("Open after rotation = %q, %v", got, err)
	}
	if !rotated.Stale(v) || rotated.Stale(rotated.Seal("x", "o")) || !rotated.Stale("plain") || rotated.Stale("") {
		t.Fatal("Stale")
	}
}

func TestOpenRejects(t *testing.T) {
	k := ring(t, "a", "a")
	v := k.Seal("secret", "o")
	for _, bad := range []string{"plain", "wenc1:a", "wenc1:z:" + v[len("wenc1:a:"):], "wenc1:a:!!!", "wenc1:a:AAAA", v[:len(v)-2] + "AA"} {
		if _, err := k.Open(bad, "o"); !errors.Is(err, ErrOpen) {
			t.Errorf("Open(%q) = %v", bad, err)
		}
	}
}

func TestNewKeyring(t *testing.T) {
	good := bytes.Repeat([]byte{1}, 32)
	for name, c := range map[string]struct {
		primary string
		keys    map[string][]byte
	}{
		"no primary": {"x", map[string][]byte{"a": good}},
		"short key":  {"a", map[string][]byte{"a": good[:16]}},
		"bad id":     {"a:b", map[string][]byte{"a:b": good}},
		"empty id":   {"", map[string][]byte{"": good}},
	} {
		if _, err := NewKeyring(c.primary, c.keys); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestParseKey(t *testing.T) {
	k := NewKey()
	if b, err := ParseKey(k); err != nil || len(b) != 32 {
		t.Fatalf("ParseKey(NewKey()) = %v", err)
	}
	if _, err := ParseKey("not base64 at all!"); err == nil {
		t.Fatal("accepted garbage")
	}
	if _, err := ParseKey("AAAA"); err == nil {
		t.Fatal("accepted a short key")
	}
}
