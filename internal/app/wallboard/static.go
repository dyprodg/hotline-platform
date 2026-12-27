package wallboard

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// webCSP is the content security policy of the front end. Everything comes
// from this server. 'wasm-unsafe-eval' lets the browser compile DuckDB-WASM;
// it does not allow eval() of JavaScript. DuckDB runs single-threaded, so no
// cross-origin isolation (COOP/COEP) is needed.
const webCSP = "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; worker-src 'self'; " +
	"style-src 'self'; img-src 'self' data:; connect-src 'self' wss://api.elevenlabs.io; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// pages are the client-side routes; each one is answered with index.html.
// They are the routes api.AllowedRoutesFor hands to an administrator.
var pages = []string{
	"/", "/wallboard", "/flow", "/crm", "/catalog", "/queues", "/agents", "/call-lab",
	"/report", "/wfm", "/inbox", "/portal", "/workspace", "/voice", "/finops", "/admin/users",
	// v4 control room
	"/monitor", "/routing", "/flows", "/integrations", "/adherence",
	// v4.5 flex showpieces
	"/warroom", "/twin",
}

// eduPages are the pages of the edu suite. They need a session like every
// page, but they are a site of their own (web/src/edu): the shell does not
// list them, so they are not part of a role's allowed routes. Every role may
// practise; crm-service decides who may edit training packs.
var eduPages = []string{"/edu", "/edu/workspace", "/edu/desk", "/edu/quests", "/edu/transcripts", "/edu/board", "/edu/studio"}

// eduWBT are the permalinks of the lessons: /edu/wbt/{pack}/{wbt} and
// /edu/wbt/{wbt}, with ids in the format of a pack. The page itself says when
// a lesson does not exist.
var eduWBT = regexp.MustCompile(`^/edu/wbt/[a-z][a-z0-9_]{1,63}(/[a-z][a-z0-9_]{1,63})?$`)

// staffPage reports a page behind the login.
func staffPage(p string) bool {
	return slices.Contains(pages, p) || slices.Contains(eduPages, p) || eduWBT.MatchString(p)
}

// encodings are the precompressed variants the web build writes next to a
// file, best first.
var encodings = []struct{ name, suffix string }{{"br", ".br"}, {"gzip", ".gz"}}

var contentTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8",
	".wasm": "application/wasm", ".parquet": "application/vnd.apache.parquet", ".svg": "image/svg+xml",
	".txt": "text/plain; charset=utf-8", ".json": "application/json",
}

type asset struct {
	file        string
	contentType string
	etag        string            // empty for immutable files
	variants    map[string]string // encoding -> file
}

// static serves the built front end from disk. The set of files is fixed at
// start, so a request can never reach anything else, and the kernel sends
// the files without copying them through the process.
type static map[string]asset

// loadStatic indexes dir. A missing directory is not an error: the service
// then offers the API only.
func loadStatic(dir string) (static, error) {
	out := static{}
	if dir == "" {
		return out, nil
	}
	err := filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		for _, e := range encodings {
			if strings.HasSuffix(file, e.suffix) {
				return nil // found through the original
			}
		}
		rel, err := filepath.Rel(dir, file)
		if err != nil {
			return err
		}
		url := "/" + filepath.ToSlash(rel)
		a := asset{file: file, contentType: contentTypes[path.Ext(url)], variants: map[string]string{}}
		if a.contentType == "" {
			a.contentType = mime.TypeByExtension(path.Ext(url))
		}
		if a.contentType == "" {
			a.contentType = "application/octet-stream"
		}
		// Vite puts a content hash into every name below /assets/.
		if !strings.HasPrefix(url, "/assets/") {
			if a.etag, err = hashFile(file); err != nil {
				return err
			}
		}
		for _, e := range encodings {
			if _, err := os.Stat(file + e.suffix); err == nil {
				a.variants[e.name] = file + e.suffix
			}
		}
		out[url] = a
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return static{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("web directory: %w", err)
	}
	if index, ok := out["/index.html"]; ok {
		for _, p := range slices.Concat(pages, eduPages) {
			out[p] = index
		}
		delete(out, "/index.html")
	}
	return out, nil
}

func hashFile(file string) (string, error) {
	f, err := os.Open(file) //nolint:gosec // below the configured web directory
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil))[:32], nil
}

func (s static) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if eduWBT.MatchString(p) {
		p = "/edu"
	}
	a, ok := s[p]
	if !ok {
		http.NotFound(w, r)
		return
	}
	s.serve(w, r, a, webCSP)
}

// serve sends one file of the index under a content security policy.
func (s static) serve(w http.ResponseWriter, r *http.Request, a asset, csp string) {
	h := w.Header()
	h.Set("Content-Security-Policy", csp)
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Permissions-Policy", "camera=(), geolocation=(), microphone=(self)")
	h.Set("Content-Type", a.contentType)

	file, tag := a.file, a.etag
	if len(a.variants) > 0 {
		h.Add("Vary", "Accept-Encoding")
		// A range counts bytes of the encoded form, so ranges get the original.
		if r.Header.Get("Range") == "" {
			for _, e := range encodings {
				if v, ok := a.variants[e.name]; ok && accepts(r.Header.Get("Accept-Encoding"), e.name) {
					h.Set("Content-Encoding", e.name)
					file, tag = v, tag+"-"+e.name
					break
				}
			}
		}
	}
	if a.etag == "" {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
		h.Set("ETag", `"`+tag+`"`)
	}

	f, err := os.Open(file) //nolint:gosec // taken from the index, not from the request
	if err != nil {
		http.Error(w, "file unavailable", http.StatusInternalServerError)
		return
	}
	defer func() { _ = f.Close() }()
	http.ServeContent(w, r, "", time.Time{}, f)
}

// accepts reports whether an Accept-Encoding header allows an encoding.
func accepts(header, encoding string) bool {
	for part := range strings.SplitSeq(header, ",") {
		name, params, _ := strings.Cut(part, ";")
		if strings.EqualFold(strings.TrimSpace(name), encoding) {
			q := strings.TrimSpace(params)
			return q != "q=0" && !strings.HasPrefix(q, "q=0.0")
		}
	}
	return false
}
