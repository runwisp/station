// Package webui embeds the built Svelte dashboard so the single self-hostable
// binary serves its own UI: one process, one port, same-origin cookies, no
// CORS, no separate web server. The dist/ tree is staged by
// scripts/embed-dash.sh (wired into the backend build/run moon tasks) from
// apps/dash's static build output. Only dist/.gitkeep is committed, so a plain
// `go build` compiles even when the dashboard has not been built: the handler
// then serves a short "not bundled" hint instead of the app.
package webui

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// all: is required: SvelteKit emits its assets under _app/, which a bare
// //go:embed would skip (leading-underscore paths).
//
//go:embed all:dist
var bundle embed.FS

// dist returns the bundled tree rooted at dist/. dist/ is always present
// (.gitkeep is committed), so Sub never fails in practice.
func dist() fs.FS {
	sub, err := fs.Sub(bundle, "dist")
	if err != nil {
		return bundle
	}
	return sub
}

// Bundled reports whether a real dashboard build is bundled (index.html
// present), as opposed to the committed .gitkeep placeholder in a UI-less
// build.
func Bundled() bool {
	_, err := fs.Stat(dist(), "index.html")
	return err == nil
}

// Handler serves the bundled dashboard as a single-page app: real files are
// served as-is (hashed _app/ assets cached immutably) and every other non-/api
// path falls back to index.html so client-side routes resolve on reload/deep
// link. When no UI is bundled it serves a short hint. Mount it as the API
// router's NotFound handler.
func Handler() http.Handler {
	ui := http.HandlerFunc(notBundled)
	if Bundled() {
		ui = spa(dist())
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The API router owns /api/*; a miss there is a genuine 404, never the
		// SPA shell or the hint (either would mask client bugs as HTML bodies).
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		// The dashboard is read-only files; answering a POST or DELETE with
		// the SPA shell would look like success to a misdirected client.
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
			return
		}
		ui(w, r)
	})
}

// spa serves fsys's files, falling back to its index.html for unknown paths.
func spa(fsys fs.FS) http.HandlerFunc {
	fileServer := http.FileServer(http.FS(fsys))
	index, _ := fs.ReadFile(fsys, "index.html")

	return func(w http.ResponseWriter, r *http.Request) {
		if p := strings.TrimPrefix(path.Clean(r.URL.Path), "/"); p != "" {
			if f, err := fsys.Open(p); err == nil {
				_ = f.Close()
				// SvelteKit fingerprints everything under _app/immutable: safe
				// to cache hard; a new build changes the hash, not the URL.
				if strings.HasPrefix(p, "_app/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}

		// Unknown path → SPA entrypoint; the client router resolves it. index
		// must never be cached or a deploy leaves stale asset references.
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(index)
	}
}

// notBundled explains that this binary was built without the dashboard staged
// in. Reached only when dist/ holds just .gitkeep.
func notBundled(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte(`<!doctype html><meta charset="utf-8">` +
		`<title>runwisp</title>` +
		`<body style="font:16px system-ui;max-width:40rem;margin:4rem auto;padding:0 1rem">` +
		`<h1>Dashboard not bundled</h1>` +
		`<p>This binary was built without the web UI. Build it with:</p>` +
		`<pre>bunx moon run backend:build-ui</pre>` +
		`<p>The API is running and reachable under <code>/api/v1</code>.</p>`))
}
