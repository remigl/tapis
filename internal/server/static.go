package server

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
)

// staticFile is a web-app file prepared once at startup: compressed and
// fingerprinted, so that the phone downloads it only once.
type staticFile struct {
	data, gz  []byte
	ctype     string
	etag      string
	versioned bool // referenced with ?v=<hash>: cached for a year
}

type staticSite struct{ files map[string]*staticFile }

var assetRef = regexp.MustCompile(`(href|src)="([a-zA-Z0-9._-]+\.(?:js|css|svg|png|webmanifest))"`)

func hashOf(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

func compress(b []byte) []byte {
	var buf bytes.Buffer
	w, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

// newStaticSite loads every file of the web app. index.html is rewritten
// to reference the other files with a content hash ("app.js?v=…"): those
// can then be cached forever, and only index.html is revalidated (a few
// hundred bytes when nothing changed).
func newStaticSite(fsys fs.FS) (*staticSite, error) {
	site := &staticSite{files: map[string]*staticFile{}}
	hashes := map[string]string{}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		ct := mime.TypeByExtension(path.Ext(p))
		switch path.Ext(p) {
		case ".webmanifest":
			ct = "application/manifest+json"
		case ".js":
			ct = "text/javascript; charset=utf-8"
		case ".svg":
			ct = "image/svg+xml"
		}
		if ct == "" {
			ct = "application/octet-stream"
		}
		hashes[p] = hashOf(b)
		site.files["/"+p] = &staticFile{data: b, ctype: ct}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for name, f := range site.files {
		if name == "/index.html" {
			f.data = assetRef.ReplaceAllFunc(f.data, func(m []byte) []byte {
				sub := assetRef.FindSubmatch(m)
				if h, ok := hashes[string(sub[2])]; ok {
					return []byte(string(sub[1]) + `="` + string(sub[2]) + "?v=" + h + `"`)
				}
				return m
			})
		} else {
			f.versioned = true
		}
		f.etag = `"` + hashOf(f.data) + `"`
		if !strings.HasPrefix(f.ctype, "image/png") {
			if gz := compress(f.data); len(gz) < len(f.data) {
				f.gz = gz
			}
		}
	}
	return site, nil
}

func (site *staticSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	name := r.URL.Path
	if name == "/" {
		name = "/index.html"
	}
	f, ok := site.files[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", f.ctype)
	h.Set("ETag", f.etag)
	h.Set("Vary", "Accept-Encoding")
	if f.versioned && r.URL.Query().Get("v") != "" {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache") // revalidated: answered with 304
	}
	if inm := r.Header.Get("If-None-Match"); inm != "" && strings.Contains(inm, f.etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body := f.data
	if f.gz != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		body = f.gz
	}
	if r.Method == http.MethodHead {
		return
	}
	w.Write(body)
}
