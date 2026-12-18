package ui

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

const testIndex = `<!doctype html><html lang="en"><head><meta name="rosdock-languages" content="de,en">` +
	`<script type="module" src="/assets/app-1a2b.js"></script></head><body><div id="app"></div></body></html>`

func testFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":           {Data: []byte(testIndex)},
		"assets/app-1a2b.js":   {Data: []byte("console.log(1)")},
		"assets/app-1a2b.css":  {Data: []byte("body{}")},
		"icons/icon-192.png":   {Data: []byte("\x89PNG")},
		"sw.js":                {Data: []byte("self.addEventListener('fetch',()=>{})")},
		"manifest.webmanifest": {Data: []byte("{}")},
		".vite/manifest.json":  {Data: []byte("{}")},
		".gitkeep":             {Data: nil},
	}
}

func get(h http.Handler, method, path string, hdr ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestServe(t *testing.T) {
	h, err := New(testFS(), "en")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(h.Languages(), ","); got != "de,en" {
		t.Errorf("languages = %s", got)
	}
	tests := []struct {
		path, ctype, cache string
		status             int
		index              bool
	}{
		{"/", "text/html; charset=utf-8", "no-cache", 200, true},
		{"/index.html", "text/html; charset=utf-8", "no-cache", 200, true},
		{"/audit", "text/html; charset=utf-8", "no-cache", 200, true},
		{"/settings/deep/link", "text/html; charset=utf-8", "no-cache", 200, true},
		{"/favicon.ico", "text/html; charset=utf-8", "no-cache", 200, true},
		{"/assets/app-1a2b.js", "text/javascript; charset=utf-8", "public, max-age=31536000, immutable", 200, false},
		{"/assets/app-1a2b.css", "text/css; charset=utf-8", "public, max-age=31536000, immutable", 200, false},
		{"/icons/icon-192.png", "image/png", "public, max-age=86400", 200, false},
		{"/sw.js", "text/javascript; charset=utf-8", "no-cache", 200, false},
		{"/manifest.webmanifest", "application/manifest+json", "no-cache", 200, false},
		{"/assets/missing.js", "application/json", "", 404, false},
		{"/icons/missing.png", "application/json", "", 404, false},
		{"/assets/../index.html", "application/json", "", 404, false},
		{"/.vite/manifest.json", "text/html; charset=utf-8", "no-cache", 200, true},
		{"/.gitkeep", "text/html; charset=utf-8", "no-cache", 200, true},
	}
	for _, tt := range tests {
		w := get(h, http.MethodGet, tt.path)
		if w.Code != tt.status || w.Header().Get("Content-Type") != tt.ctype {
			t.Errorf("%s: %d %q", tt.path, w.Code, w.Header().Get("Content-Type"))
			continue
		}
		if tt.status != 200 {
			continue
		}
		if w.Header().Get("Cache-Control") != tt.cache || w.Header().Get("Content-Security-Policy") != Policy || w.Header().Get("ETag") == "" {
			t.Errorf("%s: headers %v", tt.path, w.Header())
		}
		if isIndex := strings.Contains(w.Body.String(), `<div id="app">`); isIndex != tt.index {
			t.Errorf("%s: index = %v", tt.path, isIndex)
		}
	}

	w := get(h, http.MethodHead, "/")
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") == "0" {
		t.Errorf("HEAD: %d %d %q", w.Code, w.Body.Len(), w.Header().Get("Content-Length"))
	}
	etag := get(h, http.MethodGet, "/assets/app-1a2b.js").Header().Get("ETag")
	if w := get(h, http.MethodGet, "/assets/app-1a2b.js", "If-None-Match", etag); w.Code != http.StatusNotModified {
		t.Errorf("If-None-Match: %d", w.Code)
	}
}

// The policy allows nothing inline and nothing from elsewhere (M-UI-01). The one exception is
// blob: for images: such a URL can only be made by the page itself, and the export (D-140)
// needs it to turn its SVG into a PNG.
func TestPolicy(t *testing.T) {
	for _, bad := range []string{"unsafe-inline", "unsafe-eval", "unsafe-hashes", "data:", "*", "http:", "https:"} {
		if strings.Contains(Policy, bad) {
			t.Errorf("policy contains %s", bad)
		}
	}
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "frame-ancestors 'none'", "object-src 'none'",
		"base-uri 'none'", "require-trusted-types-for 'script'"} {
		if !strings.Contains(Policy, want) {
			t.Errorf("policy lacks %s", want)
		}
	}
	// Nothing from the internet (prompt 5.10, D-112): every source is the own origin or none,
	// so a host without a scheme such as fonts.googleapis.com cannot slip in either.
	for _, d := range strings.Split(Policy, ";") {
		f := strings.Fields(d)
		if len(f) < 2 {
			t.Errorf("directive without a source: %q", d)
			continue
		}
		for _, src := range f[1:] {
			ok := src == "'self'" || src == "'none'"
			switch f[0] {
			case "img-src":
				ok = ok || src == "blob:"
			case "require-trusted-types-for":
				ok = src == "'script'"
			case "trusted-types":
				ok = src == "vue" || src == "rosdock-sw"
			}
			if !ok {
				t.Errorf("%s allows %s", f[0], src)
			}
		}
	}
}

func TestLanguage(t *testing.T) {
	for lang, want := range map[string]string{"en": "en", "de": "de", "de-AT": "de"} {
		h, err := New(testFS(), lang)
		if err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		if body := get(h, http.MethodGet, "/").Body.String(); !strings.Contains(body, `<html lang="`+want+`"`) {
			t.Errorf("%s: %s", lang, body[:40])
		}
	}
	if _, err := New(testFS(), "fr"); err == nil || !strings.Contains(err.Error(), "de, en") {
		t.Errorf("unknown language: %v", err)
	}
}

func TestBrokenBuild(t *testing.T) {
	if _, err := New(fstest.MapFS{".gitkeep": {}}, "en"); !errors.Is(err, ErrNoUI) {
		t.Errorf("empty build: %v", err)
	}
	fsys := testFS()
	fsys["assets/x.exe"] = &fstest.MapFile{Data: []byte("MZ")}
	if _, err := New(fsys, "en"); err == nil {
		t.Error("unknown file type accepted")
	}
	for _, index := range []string{
		`<html lang="en"><body></body></html>`,
		`<html lang="de"><meta name="rosdock-languages" content="en"></html>`,
		`<html lang="en"><html lang="en"><meta name="rosdock-languages" content="en"></html>`,
	} {
		fsys := testFS()
		fsys["index.html"] = &fstest.MapFile{Data: []byte(index)}
		if _, err := New(fsys, "en"); err == nil {
			t.Errorf("broken index accepted: %s", index)
		}
	}
}
