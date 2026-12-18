// Package ui serves the built web UI (architecture 7.1, D-11, D-42): the shell and the
// login page, which contain no data. Every file is read once at start; requests never touch
// the file system.
package ui

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rosdock/rosdock/internal/server/httpserver"
)

// Policy is the Content-Security-Policy of the UI (prompt 5.10, M-UI-01): only own files,
// no inline code, no eval, no framing. Trusted Types allow only two policies: the one of Vue
// for its static markup, and "rosdock-sw", which lets through exactly /sw.js. No other code
// can write HTML into the page or load a script. Images may also come from blob: URLs, which
// only the page itself can make: the export (D-140) draws its SVG into an image to turn it
// into a PNG.
const Policy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' blob:; font-src 'self'; " +
	"connect-src 'self'; manifest-src 'self'; worker-src 'self'; base-uri 'none'; form-action 'self'; " +
	"frame-ancestors 'none'; object-src 'none'; require-trusted-types-for 'script'; trusted-types vue rosdock-sw"

// maxFileBytes bounds one file of the UI; the build is checked at start.
const maxFileBytes = 8 << 20

// ErrNoUI means the program was built without the web UI.
var ErrNoUI = errors.New("ui: this build contains no web UI (index.html is missing); build it with \"npm run build\" in web/")

type file struct {
	body  []byte
	ctype string
	cache string
	etag  string
}

// Handler serves the UI.
type Handler struct {
	files     map[string]*file
	index     *file
	languages []string
}

// contentTypes are the types of the files a Vite build produces. A file of another type
// stops the start, so that nothing is served with a guessed type.
var contentTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".json":        "application/json",
	".webmanifest": "application/manifest+json",
	".svg":         "image/svg+xml",
	".png":         "image/png",
	".ico":         "image/x-icon",
	".woff2":       "font/woff2",
	".txt":         "text/plain; charset=utf-8",
}

var (
	langAttr = regexp.MustCompile(`<html lang="en"`)
	langMeta = regexp.MustCompile(`<meta name="rosdock-languages" content="([a-zA-Z,-]+)">`)
)

// New reads the UI from fsys. The default language replaces the language of index.html, so
// that it reaches the login page too (prompt 8); it must be one the UI has.
func New(fsys fs.FS, defaultLanguage string) (*Handler, error) {
	h := &Handler{files: map[string]*file{}}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p != "." && strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("ui: %s is not a regular file", p)
		}
		ctype, ok := contentTypes[path.Ext(p)]
		if !ok {
			return fmt.Errorf("ui: %s has no known content type", p)
		}
		body, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		if len(body) > maxFileBytes {
			return fmt.Errorf("ui: %s is larger than %d bytes", p, maxFileBytes)
		}
		h.files["/"+p] = &file{body: body, ctype: ctype, cache: cacheFor("/" + p)}
		return nil
	})
	if err != nil {
		return nil, err
	}
	index := h.files["/index.html"]
	if index == nil {
		return nil, ErrNoUI
	}
	m := langMeta.FindSubmatch(index.body)
	if m == nil || len(langAttr.FindAllIndex(index.body, -1)) != 1 {
		return nil, errors.New("ui: index.html lacks the language attribute or the list of languages; the UI build is broken")
	}
	h.languages = strings.Split(string(m[1]), ",")
	lang, ok := pick(h.languages, defaultLanguage)
	if !ok {
		return nil, fmt.Errorf("the UI has no language %q; available: %s", defaultLanguage, strings.Join(h.languages, ", "))
	}
	index.body = langAttr.ReplaceAll(index.body, []byte(`<html lang="`+lang+`"`))
	h.index = index
	for _, f := range h.files {
		sum := sha256.Sum256(f.body)
		f.etag = `"` + hex.EncodeToString(sum[:12]) + `"`
	}
	return h, nil
}

// pick returns lang if the UI has it, or else its base language ("de" for "de-AT").
func pick(available []string, lang string) (string, bool) {
	if slices.Contains(available, lang) {
		return lang, true
	}
	base, _, _ := strings.Cut(lang, "-")
	if slices.Contains(available, base) {
		return base, true
	}
	return "", false
}

// Languages returns the languages of the UI.
func (h *Handler) Languages() []string { return slices.Clone(h.languages) }

// cacheFor: files with a content hash in their name (Vite puts them under /assets/) are
// cached for good; the shell, the service worker and the manifest are checked every time,
// so that an update arrives at the next page change (prompt 9).
func cacheFor(p string) string {
	switch {
	case strings.HasPrefix(p, "/assets/"):
		return "public, max-age=31536000, immutable"
	case strings.HasPrefix(p, "/icons/"):
		return "public, max-age=86400"
	}
	return "no-cache"
}

// ServeHTTP answers a GET or HEAD: a file of the build, 404 for a missing file under
// /assets/ or /icons/, and the shell for every other path (D-42), so that the router of the
// UI can show its pages and its own "not found".
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	f := h.files[p]
	if f == nil || p == "/index.html" {
		if strings.HasPrefix(p, "/assets/") || strings.HasPrefix(p, "/icons/") {
			httpserver.WriteError(w, http.StatusNotFound, "http.not_found", nil)
			return
		}
		f = h.index
	}
	hd := w.Header()
	hd.Set("Content-Type", f.ctype)
	hd.Set("Cache-Control", f.cache)
	hd.Set("ETag", f.etag)
	// Also for sw.js: the policy of a worker comes from its own response.
	hd.Set("Content-Security-Policy", Policy)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.body))
}
