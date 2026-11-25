package webui

import (
	"crypto/sha256"
	"encoding/base64"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
)

// inlineScript matches the attribute-less <script> blocks SvelteKit and
// app.html put into index.html (the theme bootstrap and the kit starter).
var inlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)

// assetsOrigin matches the origin of a dashboard built with DASH_ASSETS_URL,
// which prefixes every _app/ file in index.html.
var assetsOrigin = regexp.MustCompile(`(https?://[A-Za-z0-9.-]+(?::[0-9]+)?)/_app/`)

// contentSecurityPolicy allows only same-origin resources, plus the assets
// origin when the dashboard was built to load its files from one. Inline
// scripts are pinned by hash (computed from the bundled index.html, so a
// rebuild keeps working); inline styles stay allowed because Svelte sets
// style attributes. Avatars come from Gravatar.
func contentSecurityPolicy(index []byte) string {
	self := "'self'"
	if m := assetsOrigin.FindSubmatch(index); m != nil {
		self += " " + string(m[1])
	}
	scripts := []string{self}
	for _, m := range inlineScript.FindAllSubmatch(index, -1) {
		sum := sha256.Sum256(m[1])
		scripts = append(scripts, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}
	return strings.Join([]string{
		"default-src " + self,
		"script-src " + strings.Join(scripts, " "),
		"style-src " + self + " 'unsafe-inline'",
		"img-src " + self + " data: https://gravatar.com",
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'self'",
		"frame-ancestors 'none'",
	}, "; ")
}

// SecurityHeaders sets the browser hardening headers on every response: no
// framing, no MIME sniffing, no cross-origin referrers, and a CSP that fits
// the bundled dashboard. A request isHTTPS says arrived over HTTPS also gets
// HSTS, so the browser never sends the session cookie over plain HTTP again.
// Without includeSubDomains: the operator's other hosts are not ours to pin.
func SecurityHeaders(next http.Handler, isHTTPS func(*http.Request) bool) http.Handler {
	index, _ := fs.ReadFile(dist(), "index.html")
	csp := contentSecurityPolicy(index)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		if isHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}
