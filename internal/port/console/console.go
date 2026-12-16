// Package console serves weir's web console: a single-page application
// whose source is in web/ and whose build is in dist/, both in this
// package. The build is embedded in the binary, so that serving it needs
// neither Node.js nor files on disk. The console holds no
// authority of its own. It signs in with a key the admin API already
// takes, or in personal mode with the control key, and calls the same
// APIs the command line does.
package console

import (
	"embed"
	"encoding/json/v2"
	"io/fs"
	"net/http"
	"path"
	"runtime/debug"
	"strings"
)

// Prefix is the path the console is served under.
const Prefix = "/console/"

//go:embed dist
var dist embed.FS

// Mode tells the console which APIs it talks to.
type Mode string

const (
	// Team is weir serve: the admin API, with admin or member keys.
	Team Mode = "team"
	// Personal is weir personal: the account pool's control API and the
	// private admin API, with the control key.
	Personal Mode = "personal"
)

// Handler returns the console for mode, to be mounted at [Prefix]. It
// also redirects /console to /console/.
func Handler(mode Mode) http.Handler {
	root, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // the embedded tree is fixed at build time
	}
	index, err := fs.ReadFile(root, "index.html")
	if err != nil {
		panic(err)
	}
	config, err := json.Marshal(map[string]string{"mode": string(mode), "version": version()})
	if err != nil {
		panic(err)
	}
	assets := http.FileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		secure(w.Header())
		name, ok := strings.CutPrefix(r.URL.Path, Prefix)
		switch {
		case !ok:
			http.Redirect(w, r, Prefix, http.StatusMovedPermanently)
		case name == "config.json":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(config)
		case name == "" || name == "index.html":
			// The page names its assets by content hash; it must itself
			// be fetched again so a new release is picked up.
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			_, _ = w.Write(index)
		case strings.HasPrefix(name, "assets/") && path.Clean(name) == name:
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/" + name
			assets.ServeHTTP(w, r2)
		default:
			http.NotFound(w, r)
		}
	})
}

// secure sets the headers that keep the console to itself: no framing, no
// script or style from elsewhere, and no referrer that could carry a
// fragment-borne key.
func secure(h http.Header) {
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
}

// version is the module version of the running binary, as the console
// shows it.
func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "devel"
}
