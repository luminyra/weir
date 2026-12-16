package console

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func serve(h http.Handler, method, path string) *http.Response {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w.Result()
}

func TestHandler(t *testing.T) {
	h := Handler(Team)
	body := func(r *http.Response) string {
		b, _ := io.ReadAll(r.Body)
		return string(b)
	}

	r := serve(h, "GET", "/console")
	if r.StatusCode != http.StatusMovedPermanently || r.Header.Get("Location") != Prefix {
		t.Errorf("/console: %d %q", r.StatusCode, r.Header.Get("Location"))
	}

	r = serve(h, "GET", "/console/")
	page := body(r)
	if r.StatusCode != 200 || !strings.Contains(page, `<div id="root">`) || r.Header.Get("Cache-Control") != "no-cache" {
		t.Fatalf("index: %d %q %s", r.StatusCode, r.Header.Get("Cache-Control"), page)
	}
	for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy", "X-Frame-Options"} {
		if r.Header.Get(h) == "" {
			t.Errorf("index without %s", h)
		}
	}

	r = serve(h, "GET", "/console/config.json")
	if got := body(r); r.StatusCode != 200 || !strings.Contains(got, `"mode":"team"`) || !strings.Contains(got, `"version"`) {
		t.Errorf("config: %d %s", r.StatusCode, got)
	}
	if r := serve(Handler(Personal), "GET", "/console/config.json"); !strings.Contains(body(r), `"mode":"personal"`) {
		t.Error("personal config")
	}

	// The page's assets are named by content hash and cached for good.
	start := strings.Index(page, "assets/")
	if start < 0 {
		t.Fatal("index names no asset")
	}
	asset := page[start : start+strings.IndexAny(page[start:], `"'`)]
	r = serve(h, "GET", Prefix+asset)
	if r.StatusCode != 200 || !strings.Contains(r.Header.Get("Cache-Control"), "immutable") || r.Header.Get("Content-Type") == "" {
		t.Errorf("%s: %d %v", asset, r.StatusCode, r.Header)
	}

	for _, path := range []string{"/console/missing", "/console/assets/missing.js", "/console/assets/../index.html", "/console/assets/./x.js"} {
		if r := serve(h, "GET", path); r.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", path, r.StatusCode)
		}
	}
	if r := serve(h, "POST", "/console/"); r.StatusCode != http.StatusMethodNotAllowed || r.Header.Get("Allow") == "" {
		t.Errorf("POST: %d", r.StatusCode)
	}
	if r := serve(h, "HEAD", "/console/"); r.StatusCode != 200 {
		t.Errorf("HEAD: %d", r.StatusCode)
	}
}
