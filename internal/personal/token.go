package personal

import (
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
)

// controlToken authorizes the local operator. The model API key is handed
// to agents; only the operator should be able to change which accounts
// receive their prompts. The token lives in a private file named after
// the port, where the CLI reads it, until a clean shutdown.
type controlToken struct{ file, value string }

func controlFile(home string, port int) string {
	return filepath.Join(home, ".weir", fmt.Sprintf("control-%d.key", port))
}

// newControlToken writes a fresh token for the server on port.
func newControlToken(home string, port int) (*controlToken, error) {
	t := &controlToken{file: controlFile(home, port), value: rand.Text()}
	if err := replacePrivate(t.file, []byte(t.value)); err != nil {
		return nil, err
	}
	return t, nil
}

// authorized reports whether r carries the token; a nil token authorizes
// nothing.
func (t *controlToken) authorized(r *http.Request) bool {
	return t != nil && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+t.value)) == 1
}

// remove deletes the token file, unless another server on the same port
// has replaced it since.
func (t *controlToken) remove() {
	if t == nil {
		return
	}
	if b, err := os.ReadFile(t.file); err == nil && string(b) == t.value {
		_ = os.Remove(t.file)
	}
}

// replacePrivate replaces path atomically with data, through a temporary
// file in its private directory.
func replacePrivate(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".weir-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
