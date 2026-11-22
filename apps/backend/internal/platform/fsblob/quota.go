package fsblob

import (
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"sync"
)

// quota is the per-org cap on stored bytes (RUNWISP_STORAGE_ORG_QUOTA).
// Usage is counted from disk the first time an org uploads after boot and
// kept up to date by put and DeleteBatch, so it is rebuilt on restart. An
// upload is charged as it writes (quotaReader) and refused once the org is
// past the cap: checking only before it starts would let any number of
// concurrent uploads, each up to maxUploadBytes, pass the same check.
type quota struct {
	limit int64 // bytes; 0 = unlimited
	mu    sync.Mutex
	usage map[string]int64 // org id -> bytes, for orgs counted since boot
	// replace serializes reading a file's size with replacing or removing
	// it, so the refund matches the bytes that left the disk: unlocked, N
	// racing overwrites of one large chunk each refunded its size once.
	// ponytail: one lock for every org's replaces (a stat and a rename);
	// stripe it by key if it ever shows up in profiles.
	replace sync.Mutex
}

// SetOrgQuota caps each org's stored bytes (0 = unlimited).
func (s *Store) SetOrgQuota(bytes int64) {
	s.quota.mu.Lock()
	defer s.quota.mu.Unlock()
	s.quota.limit = max(bytes, 0)
	s.quota.usage = map[string]int64{}
}

// orgOf is the org segment of an object key ("" for a malformed key).
func orgOf(key string) string {
	org, _, ok := strings.Cut(key, "/")
	if !ok {
		return ""
	}
	return org
}

// overQuota reports whether org has reached its cap.
func (s *Store) overQuota(org string) bool {
	q := &s.quota
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.limit == 0 || org == "" {
		return false
	}
	used, ok := q.usage[org]
	if !ok {
		// The walk can take a while on a big tree: every org's uploads
		// share this lock, so it runs without it. Uploads landing meanwhile
		// are on disk for the walk or not counted at all (addUsage skips an
		// org not counted yet), so the first count to finish stands.
		q.mu.Unlock()
		walked := s.diskUsage(org)
		q.mu.Lock()
		if used, ok = q.usage[org]; !ok {
			used = walked
			q.usage[org] = used
		}
	}
	return used >= q.limit
}

// charge adds n bytes to org's counted usage and reports whether it is still
// within the cap. An org nobody capped is not counted.
func (s *Store) charge(org string, n int64) bool {
	q := &s.quota
	q.mu.Lock()
	defer q.mu.Unlock()
	used, ok := q.usage[org]
	if q.limit == 0 || org == "" || !ok {
		return true
	}
	q.usage[org] = used + n
	return used+n <= q.limit
}

// errOverQuota ends an upload that took its org past the cap.
var errOverQuota = errors.New("storage quota exceeded")

// quotaReader charges org for every byte read through it, failing the read
// that takes the org past its cap. charged is what it added, for a refund
// when the upload doesn't land.
type quotaReader struct {
	r       io.Reader
	s       *Store
	org     string
	charged int64
}

func (q *quotaReader) Read(p []byte) (int, error) {
	n, err := q.r.Read(p)
	if n > 0 {
		q.charged += int64(n)
		if !q.s.charge(q.org, int64(n)) {
			return n, errOverQuota
		}
	}
	return n, err
}

// addUsage moves org's counted usage by delta. An org not counted yet is left
// alone: its first overQuota walks the disk, which includes this change.
func (s *Store) addUsage(org string, delta int64) {
	q := &s.quota
	q.mu.Lock()
	defer q.mu.Unlock()
	if used, ok := q.usage[org]; ok {
		q.usage[org] = max(used+delta, 0)
	}
}

// diskUsage sums the files under org's tree, upload temp files included.
func (s *Store) diskUsage(org string) int64 {
	dir, err := s.pathFor(org)
	if err != nil {
		return 0
	}
	var total int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
