package fsblob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Handler serves signed PUT (upload) and GET (download) requests against the
// local blob tree. Mount it at URLPathPrefix on the binary's HTTP server. It is
// the only network surface fsblob exposes; deletes happen in-process via
// DeleteBatch (logobject.DeleteArchives), never over HTTP.
func (s *Store) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(URLPathPrefix, s.serve)
	return mux
}

func (s *Store) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPut {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	key := strings.TrimPrefix(r.URL.Path, URLPathPrefix)
	q := r.URL.Query()
	if err := s.verify(r.Method, key, q.Get("exp"), q.Get("sig"), s.clock()); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	path, err := s.pathFor(key)
	if err != nil {
		http.Error(w, "bad key", http.StatusBadRequest)
		return
	}
	// Archives can be large and the link slow: the API server's 30s
	// read/write timeouts would cut the transfer off. Past the signature
	// check the deadline is an idle one instead, pushed out while bytes move,
	// so a slow link finishes but a trickle of a byte a minute (thousands of
	// signed URLs held open at once) doesn't, and none outlives maxTransfer
	// however it trickles. A writer without deadline support (tests) just
	// keeps none.
	rc := http.NewResponseController(w)
	end := time.Now().Add(maxTransfer)
	if r.Method == http.MethodPut {
		r.Body = idleReader{ReadCloser: r.Body, rc: rc, end: end}
		_ = rc.SetReadDeadline(idleDeadline(end))
		_ = rc.SetWriteDeadline(time.Time{})
		s.put(w, r, key, path)
		return
	}
	_ = rc.SetWriteDeadline(idleDeadline(end))
	s.get(idleWriter{ResponseWriter: w, rc: rc, end: end}, r, path)
}

// transferIdle is how long an upload or download may go without moving a
// byte before its connection is cut, and maxTransfer how long one may take
// at all: a gigabyte at well under 1 MB/s. Vars so tests can shorten them.
var (
	transferIdle = time.Minute
	maxTransfer  = 30 * time.Minute
)

// idleDeadline is the next deadline of a transfer that must end by end.
func idleDeadline(end time.Time) time.Time {
	if idle := time.Now().Add(transferIdle); idle.Before(end) {
		return idle
	}
	return end
}

// idleReader pushes the read deadline out on every read that got bytes.
type idleReader struct {
	io.ReadCloser
	rc  *http.ResponseController
	end time.Time
}

func (r idleReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if n > 0 {
		_ = r.rc.SetReadDeadline(idleDeadline(r.end))
	}
	return n, err
}

// idleWriter pushes the write deadline out before every write.
type idleWriter struct {
	http.ResponseWriter
	rc  *http.ResponseController
	end time.Time
}

func (w idleWriter) Write(p []byte) (int, error) {
	_ = w.rc.SetWriteDeadline(idleDeadline(w.end))
	return w.ResponseWriter.Write(p)
}

func (w idleWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// maxUploadBytes caps one archive upload. Real log archives are far smaller;
// the cap only keeps a signed-URL holder from filling the disk. A var so tests
// can lower it.
var maxUploadBytes int64 = 1 << 30 // 1 GiB

func (s *Store) put(w http.ResponseWriter, r *http.Request, key, path string) {
	org := orgOf(key)
	if _, gone := s.purged.Load(org); gone {
		http.Error(w, "organization deleted", http.StatusGone)
		return
	}
	if s.overQuota(org) {
		http.Error(w, "storage quota exceeded", http.StatusInsufficientStorage)
		return
	}
	if !s.startPut(org) {
		http.Error(w, "too many uploads in flight", http.StatusTooManyRequests)
		return
	}
	defer s.endPut(org)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		http.Error(w, "mkdir", http.StatusInternalServerError)
		return
	}
	// Write to a uniquely named temp sibling then rename, so a half-uploaded
	// archive is never visible to a concurrent download and two uploads of the
	// same key (a daemon retry racing its first attempt) never share a file.
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		http.Error(w, "create", http.StatusInternalServerError)
		return
	}
	tmp := f.Name()
	body := &quotaReader{r: http.MaxBytesReader(w, r.Body, maxUploadBytes), s: s, org: org}
	// fail drops the temp file and refunds what the upload was charged.
	fail := func(msg string, code int) {
		_ = f.Close()
		_ = os.Remove(tmp)
		s.addUsage(org, -body.charged)
		http.Error(w, msg, code)
	}
	if _, err := io.Copy(f, body); err != nil {
		var tooBig *http.MaxBytesError
		switch {
		case errors.As(err, &tooBig):
			fail("archive too large", http.StatusRequestEntityTooLarge)
		case errors.Is(err, errOverQuota):
			fail("storage quota exceeded", http.StatusInsufficientStorage)
		default:
			fail("write", http.StatusInternalServerError)
		}
		return
	}
	if err := f.Close(); err != nil {
		fail("close", http.StatusInternalServerError)
		return
	}
	if isChunkKey(key) {
		// A chunk is overwritten: a retried chunk is longer than the first
		// attempt, and the daemon advances by the length it last sent.
		if err := s.replace(org, tmp, path); err != nil {
			fail("rename", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	}
	// An archive is final: the first complete upload wins, so the holder of
	// a long-lived PUT URL can't rewrite a finished run's log. A repeat (the
	// daemon retrying an upload that landed) still succeeds.
	err = os.Link(tmp, path)
	_ = os.Remove(tmp)
	switch {
	case errors.Is(err, os.ErrExist):
		s.addUsage(org, -body.charged)
		w.WriteHeader(http.StatusNoContent)
	case err != nil:
		s.addUsage(org, -body.charged)
		http.Error(w, "link", http.StatusInternalServerError)
	default:
		w.WriteHeader(http.StatusOK)
	}
}

// isChunkKey reports whether key is a streamed-log chunk (logobject.ChunkKey)
// rather than a terminal archive.
func isChunkKey(key string) bool {
	return strings.Contains(key, "/chunks/")
}

func (s *Store) get(w http.ResponseWriter, r *http.Request, path string) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		http.Error(w, "open", http.StatusInternalServerError)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.Error(w, "stat", http.StatusInternalServerError)
		return
	}
	// Archives are gzip.
	w.Header().Set("Content-Type", "application/gzip")
	http.ServeContent(w, r, filepath.Base(path), st.ModTime(), f)
}

// DeleteBatch removes the given keys' files. Missing files are ignored (the
// retention path is best-effort).
func (s *Store) DeleteBatch(_ context.Context, keys []string) error {
	for _, key := range keys {
		path, err := s.pathFor(key)
		if err != nil {
			continue
		}
		s.quota.replace.Lock()
		st, statErr := os.Stat(path)
		err = os.Remove(path)
		if err == nil && statErr == nil {
			s.addUsage(orgOf(key), -st.Size())
		}
		s.quota.replace.Unlock()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		// Drop the parent once empty, so a streamed run's chunk dir goes with
		// its last chunk; a non-empty dir just fails. Writes recreate dirs.
		_ = os.Remove(filepath.Dir(path))
	}
	return nil
}

// DeleteOrg removes every object stored for orgID: the whole "{orgID}/"
// folder, so an object no row points to (a chunk of a run the station never
// recorded, an upload it never heard back about) goes too.
func (s *Store) DeleteOrg(_ context.Context, orgID string) error {
	if strings.Contains(orgID, "/") {
		return errors.New("invalid org id")
	}
	dir, err := s.pathFor(orgID + "/")
	if err != nil {
		return err
	}
	s.purged.Store(orgID, struct{}{})
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	s.quota.mu.Lock()
	delete(s.quota.usage, orgID)
	s.quota.mu.Unlock()
	return nil
}

// ListKeys returns the keys of the files directly under prefix (a directory
// in the blob tree), sorted. In-flight upload temp files are skipped. A missing
// directory is an empty list.
func (s *Store) ListKeys(_ context.Context, prefix string) ([]string, error) {
	dir, err := s.pathFor(prefix)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	keys := []string{}
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		keys = append(keys, prefix+e.Name())
	}
	return keys, nil // os.ReadDir sorts by name
}

// OpenKey opens a stored object for reading, for server-side log search.
func (s *Store) OpenKey(_ context.Context, key string) (io.ReadCloser, error) {
	path, err := s.pathFor(key)
	if err != nil {
		return nil, err
	}
	return os.Open(path)
}

// OpenRange opens n bytes of a stored object from offset off.
func (s *Store) OpenRange(_ context.Context, key string, off, n int64) (io.ReadCloser, error) {
	path, err := s.pathFor(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{io.NewSectionReader(f, off, n), f}, nil
}

// Put stores an object the station writes itself (log index shards) at key,
// size bytes read from r. Like an upload it lands whole through a temp file
// and a rename, replacing what was there, and counts against the org's quota.
func (s *Store) Put(_ context.Context, key string, r io.Reader, size int64) error {
	path, err := s.pathFor(key)
	if err != nil {
		return err
	}
	org := orgOf(key)
	if _, gone := s.purged.Load(org); gone {
		return errors.New("fsblob: organization deleted")
	}
	if s.overQuota(org) {
		return errOverQuota
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	body := &quotaReader{r: r, s: s, org: org}
	n, err := io.Copy(f, body)
	if err == nil && n != size {
		err = fmt.Errorf("read %d bytes, want %d", n, size)
	}
	if err = errors.Join(err, f.Close()); err == nil {
		err = s.replace(org, tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
		s.addUsage(org, -body.charged)
		return fmt.Errorf("fsblob: put %s: %w", key, err)
	}
	return nil
}

// replace renames tmp over path and refunds the bytes of the file it
// replaced.
func (s *Store) replace(org, tmp, path string) error {
	s.quota.replace.Lock()
	defer s.quota.replace.Unlock()
	var old int64
	if st, err := os.Stat(path); err == nil {
		old = st.Size()
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	s.addUsage(org, -old)
	return nil
}

// canonicalKey reports whether key names its path as written: relative, with
// no empty, "." or ".." segment (a trailing slash is allowed, for a ListKeys
// prefix). Such keys are refused rather than cleaned: cleaning resolves
// "acme/chunks/../../other/2026-05/" into another org's folder while the key
// still starts with "acme/" for whoever checked it.
func canonicalKey(key string) bool {
	trimmed := strings.TrimSuffix(key, "/")
	if trimmed == "" {
		return false
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// pathFor maps an object key to a filesystem path under root, rejecting any
// non-canonical key (path traversal).
func (s *Store) pathFor(key string) (string, error) {
	if !canonicalKey(key) {
		return "", errors.New("invalid key")
	}
	path := filepath.Join(s.root, filepath.FromSlash(key))
	// Defense in depth: ensure the joined path is still under root.
	rootAbs, err := filepath.Abs(s.root)
	if err != nil {
		return "", err
	}
	pathAbs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if pathAbs != rootAbs && !strings.HasPrefix(pathAbs, rootAbs+string(filepath.Separator)) {
		return "", errors.New("key escapes root")
	}
	return path, nil
}

// maxOrgPuts bounds one org's uploads in flight, each holding a connection
// and a file for up to maxTransfer: an org's signed URLs can't take every
// connection the server has. Runners upload a run's log once, and stream
// one chunk at a time, so only a flood waits.
const maxOrgPuts = 64

// startPut counts an upload of org's in, or reports false at maxOrgPuts.
func (s *Store) startPut(org string) bool {
	s.putsMu.Lock()
	defer s.putsMu.Unlock()
	if s.puts[org] >= maxOrgPuts {
		return false
	}
	if s.puts == nil {
		s.puts = map[string]int{}
	}
	s.puts[org]++
	return true
}

func (s *Store) endPut(org string) {
	s.putsMu.Lock()
	defer s.putsMu.Unlock()
	if s.puts[org]--; s.puts[org] <= 0 {
		delete(s.puts, org)
	}
}
