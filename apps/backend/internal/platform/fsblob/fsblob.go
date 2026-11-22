// Package fsblob is the log-archive blob store: archives are local files,
// served over HTTP via HMAC-signed URLs. Its surface
// (Key/LogPutURL/LogGetURL/PresignGetByKey/PresignPutByKey + DeleteBatch/ListKeys) is what the
// dispatch, download, and retention call sites consume; OpenKey/OpenRange/Put
// serve log search and the log index.
//
// The daemon still uploads directly via a signed PUT URL and the dashboard
// downloads via a signed GET URL, both pointing at this process's own
// Handler. The PUT URL is publicBase + the signed path when a base is
// configured, and path-only otherwise: the hub then completes it with the
// origin the receiving daemon dialled, so a daemon on another host uploads to
// the address it already reaches the station on. The GET URL is origin-relative, because the
// only consumer is the dashboard browser and the Handler is served by this
// same process: a relative Location resolves against whatever host the browser
// used to reach the API (localhost, 127.0.0.1, a LAN IP, a domain), so it never
// trips CORS or points at an address the browser can't reach. The object key
// layout is shared via internal/logobject (LogObjectKey).
package fsblob

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/logobject"
)

// Store is the filesystem-backed signed-URL issuer. root is the blob tree;
// publicBase, when non-empty, is the origin baked into the daemon's PUT URL
// (empty: path-only, completed by the hub); key is the HMAC signing secret.
type Store struct {
	root       string
	publicBase string
	key        []byte
	clock      func() time.Time
	quota      quota // per-org cap on stored bytes, see SetOrgQuota
	// purged holds the orgs DeleteOrg removed since boot: their signed PUT
	// URLs live on for up to a day and would recreate the folder. Org ids
	// are never reused, so the set only grows, by one per deleted org.
	purged sync.Map
	// puts counts each org's uploads in flight (see maxOrgPuts).
	putsMu sync.Mutex
	puts   map[string]int
}

// New builds a Store. publicBase is an optional origin for the PUT URLs (see
// Store); root is created lazily on first write. Upload temp files a crash
// left behind are swept here.
func New(root, publicBase string, hmacKey []byte) *Store {
	s := &Store{
		root:       root,
		publicBase: publicBase,
		key:        hmacKey,
		clock:      func() time.Time { return time.Now().UTC() },
	}
	s.removeStaleTemps()
	return s
}

// staleTempAge is how old an upload temp file must be before the boot sweep
// removes it: far past any upload still in flight.
const staleTempAge = time.Hour

// removeStaleTemps deletes the "*.tmp" files put creates, renames away on
// success and removes on failure, which only a crash mid-upload leaves
// behind. Once per boot, not a loop: nothing else creates them. Best-effort;
// a missing root (no upload yet) or an unreadable entry is skipped.
func (s *Store) removeStaleTemps() {
	cutoff := s.clock().Add(-staleTempAge)
	_ = filepath.WalkDir(s.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".tmp") {
			return nil
		}
		if info, err := d.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(path)
		}
		return nil
	})
}

// URLPathPrefix is the path under publicBase the Handler is mounted at and the
// issued URLs point to.
const URLPathPrefix = "/_obj/"

// Key mirrors signedurls.Issuer.Key: the canonical object key using the
// issuer's clock for the yyyy-mm bucket.
func (s *Store) Key(orgID, executionID string) string {
	return logobject.LogObjectKey(orgID, executionID, s.clock())
}

// LogPutURL returns a signed PUT URL for the daemon's archive upload:
// publicBase-prefixed, or path-only when no base is configured.
func (s *Store) LogPutURL(_ context.Context, orgID, executionID string, ttl time.Duration) (string, error) {
	if orgID == "" || executionID == "" {
		return "", errors.New("fsblob: missing org or execution id")
	}
	return s.publicBase + s.signPath("PUT", s.Key(orgID, executionID), ttl), nil
}

// LogGetURL returns a signed, origin-relative GET URL computed from the same
// clock as PUT. Callers holding the stored key should prefer PresignGetByKey.
func (s *Store) LogGetURL(_ context.Context, orgID, executionID string, ttl time.Duration) (string, error) {
	if orgID == "" || executionID == "" {
		return "", errors.New("fsblob: missing org or execution id")
	}
	return s.signPath("GET", s.Key(orgID, executionID), ttl), nil
}

// PresignGetByKey returns a signed, origin-relative GET URL for an explicit
// stored key (the download endpoint path, where log_path preserves the dispatch
// month). It is returned to the dashboard browser as a 302 Location, so it omits
// scheme+host and resolves against whatever origin the browser used: no CORS,
// no dependence on a preconfigured host.
func (s *Store) PresignGetByKey(_ context.Context, key string, ttl time.Duration) (string, error) {
	if !canonicalKey(key) {
		return "", errors.New("fsblob: invalid key")
	}
	return s.signPath("GET", key, ttl), nil
}

// PresignPutByKey returns a signed PUT URL for an explicit key, shaped like
// LogPutURL's.
func (s *Store) PresignPutByKey(_ context.Context, key string, ttl time.Duration) (string, error) {
	if !canonicalKey(key) {
		return "", errors.New("fsblob: invalid key")
	}
	return s.publicBase + s.signPath("PUT", key, ttl), nil
}

// signPath builds the origin-relative signed path {prefix}{key}?exp=…&method=…&sig=….
// The signature binds method+key+expiry so a GET URL cannot be replayed as a PUT
// and an expired URL cannot be reused; it does NOT bind the host, so the same
// signed path is valid on every origin this binary answers on (which is exactly
// what lets the browser-facing GET be relative, and the hub complete a
// path-only PUT with whichever origin the daemon dialled).
func (s *Store) signPath(method, key string, ttl time.Duration) string {
	if ttl <= 0 {
		ttl = time.Minute
	}
	exp := s.clock().Add(ttl).Unix()
	sig := s.mac(method, key, exp)
	q := url.Values{
		"exp":    {strconv.FormatInt(exp, 10)},
		"method": {method},
		"sig":    {sig},
	}
	// key segments are already path-safe (orgID/yyyy-mm/exe.log.gz); escape each
	// so an unusual id can't break the path.
	return URLPathPrefix + escapeKey(key) + "?" + q.Encode()
}

func (s *Store) mac(method, key string, exp int64) string {
	mac := hmac.New(sha256.New, s.key)
	fmt.Fprintf(mac, "%s\n%s\n%d", method, key, exp)
	return hex.EncodeToString(mac.Sum(nil))
}

// verify checks method, expiry, and signature for a request. now is injected so
// the Handler and tests share one clock.
func (s *Store) verify(method, key, expStr, sig string, now time.Time) error {
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil {
		return errors.New("bad exp")
	}
	if now.Unix() > exp {
		return errors.New("url expired")
	}
	want := s.mac(method, key, exp)
	if !hmac.Equal([]byte(want), []byte(sig)) {
		return errors.New("bad signature")
	}
	return nil
}

func escapeKey(key string) string {
	return (&url.URL{Path: key}).EscapedPath()
}
