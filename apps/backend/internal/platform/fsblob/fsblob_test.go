package fsblob

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/logobject"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	return New(t.TempDir(), "http://test", []byte("test-key"))
}

// reqFromSignedURL turns an issued URL into a request against the handler's
// mount (the handler reads r.URL.Path + query).
func reqFromSignedURL(t *testing.T, method, signed string, body io.Reader) *http.Request {
	t.Helper()
	u, err := url.Parse(signed)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	return httptest.NewRequest(method, u.RequestURI(), body)
}

// TestPutLimitsAndTempFiles: an oversized upload is rejected with 413 and
// leaves nothing behind; a good one leaves only the final file (no shared
// fixed-name temp for a concurrent upload to collide with).
func TestPutLimitsAndTempFiles(t *testing.T) {
	s := newTestStore(t)
	h := s.Handler()
	ctx := context.Background()
	defer func(old int64) { maxUploadBytes = old }(maxUploadBytes)
	maxUploadBytes = 8

	put := func(body string) int {
		putURL, err := s.LogPutURL(ctx, "org1", "exe1", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, reqFromSignedURL(t, http.MethodPut, putURL, strings.NewReader(body)))
		return rec.Code
	}
	path, _ := s.pathFor(s.Key("org1", "exe1"))
	dirEntries := func() []string {
		ents, _ := os.ReadDir(filepath.Dir(path))
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		return names
	}

	if code := put("123456789"); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized PUT status = %d, want 413", code)
	}
	if names := dirEntries(); len(names) != 0 {
		t.Fatalf("oversized PUT left files: %v", names)
	}
	if code := put("12345678"); code != http.StatusOK {
		t.Fatalf("PUT at the limit status = %d, want 200", code)
	}
	if names := dirEntries(); len(names) != 1 || names[0] != filepath.Base(path) {
		t.Fatalf("after PUT dir = %v, want only %s", names, filepath.Base(path))
	}
}

func TestPutThenGetRoundTrip(t *testing.T) {
	s := newTestStore(t)
	h := s.Handler()
	ctx := context.Background()

	putURL, err := s.LogPutURL(ctx, "org1", "exe1", time.Hour)
	if err != nil {
		t.Fatalf("LogPutURL: %v", err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, reqFromSignedURL(t, http.MethodPut, putURL, strings.NewReader("gzip-bytes")))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Download by the stored key (the path the dispatch payload would persist).
	key := s.Key("org1", "exe1")
	getURL, err := s.PresignGetByKey(ctx, key, time.Hour)
	if err != nil {
		t.Fatalf("PresignGetByKey: %v", err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, reqFromSignedURL(t, http.MethodGet, getURL, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status=%d", rec.Code)
	}
	if got := rec.Body.String(); got != "gzip-bytes" {
		t.Fatalf("GET body=%q want gzip-bytes", got)
	}
}

// A finished archive is never rewritten: a second PUT succeeds (a daemon retry)
// but keeps the first upload, and leaves no temp file behind.
func TestArchivePutFirstWriteWins(t *testing.T) {
	s := newTestStore(t)
	h := s.Handler()
	putURL, err := s.LogPutURL(context.Background(), "org1", "exe1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, reqFromSignedURL(t, http.MethodPut, putURL, strings.NewReader("first")))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, reqFromSignedURL(t, http.MethodPut, putURL, strings.NewReader("second")))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("repeat PUT status = %d, want 204", rec.Code)
	}
	path, _ := s.pathFor(s.Key("org1", "exe1"))
	if got, _ := os.ReadFile(path); string(got) != "first" {
		t.Fatalf("archive = %q, want first upload", got)
	}
	if tmps, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*.tmp")); len(tmps) != 0 {
		t.Fatalf("temp files left: %v", tmps)
	}
}

// The daemon's PUT URL is absolute (it dials publicBase from another host); the
// browser's GET URL is origin-relative so it resolves against whatever host the
// dashboard was reached on (no CORS, no dependence on a preconfigured host).
func TestPutIsAbsoluteGetIsRelative(t *testing.T) {
	s := newTestStore(t) // publicBase = "http://test"
	ctx := context.Background()

	putURL, err := s.LogPutURL(ctx, "org1", "exe1", time.Hour)
	if err != nil {
		t.Fatalf("LogPutURL: %v", err)
	}
	if !strings.HasPrefix(putURL, "http://test"+URLPathPrefix) {
		t.Fatalf("PUT url %q is not absolute under publicBase", putURL)
	}

	getByOrg, err := s.LogGetURL(ctx, "org1", "exe1", time.Hour)
	if err != nil {
		t.Fatalf("LogGetURL: %v", err)
	}
	getByKey, err := s.PresignGetByKey(ctx, s.Key("org1", "exe1"), time.Hour)
	if err != nil {
		t.Fatalf("PresignGetByKey: %v", err)
	}
	for name, got := range map[string]string{"LogGetURL": getByOrg, "PresignGetByKey": getByKey} {
		if !strings.HasPrefix(got, URLPathPrefix) {
			t.Errorf("%s = %q, want a path starting with %q", name, got, URLPathPrefix)
		}
		if strings.Contains(got, "http://test") {
			t.Errorf("%s = %q leaks publicBase; must be origin-relative", name, got)
		}
	}
}

func TestRejectsExpired(t *testing.T) {
	s := newTestStore(t)
	base := time.Unix(1_700_000_000, 0).UTC()
	s.clock = func() time.Time { return base }
	getURL, _ := s.PresignGetByKey(context.Background(), "org1/2026-06/exe.log.gz", time.Minute)

	// Advance the clock past the URL's expiry; the handler's verify() now rejects.
	s.clock = func() time.Time { return base.Add(2 * time.Minute) }
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, reqFromSignedURL(t, http.MethodGet, getURL, nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expired url status=%d want 403", rec.Code)
	}
}

func TestRejectsTamperedSignatureAndMethod(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	// A GET URL replayed as a PUT must fail (method is bound into the MAC).
	getURL, _ := s.LogGetURL(ctx, "org1", "exe1", time.Hour)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, reqFromSignedURL(t, http.MethodPut, getURL, strings.NewReader("x")))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("GET-url-as-PUT status=%d want 403", rec.Code)
	}

	// Tampered signature.
	bad := getURL + "0"
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, reqFromSignedURL(t, http.MethodGet, bad, nil))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("tampered sig status=%d want 403", rec.Code)
	}
}

func TestDeleteBatch(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	putURL, _ := s.LogPutURL(ctx, "org1", "exe1", time.Hour)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, reqFromSignedURL(t, http.MethodPut, putURL, strings.NewReader("data")))

	key := s.Key("org1", "exe1")
	if err := s.DeleteBatch(ctx, []string{key}); err != nil {
		t.Fatalf("DeleteBatch: %v", err)
	}
	// Deleting a missing key is a no-op (best-effort retention).
	if err := s.DeleteBatch(ctx, []string{key}); err != nil {
		t.Fatalf("DeleteBatch idempotent: %v", err)
	}
	getURL, _ := s.PresignGetByKey(ctx, key, time.Hour)
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, reqFromSignedURL(t, http.MethodGet, getURL, nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("GET after delete status=%d want 404", rec.Code)
	}
}

func TestPathTraversalRejected(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.pathFor("../../etc/passwd"); err == nil {
		t.Fatal("traversal key accepted")
	}
	if _, err := s.pathFor("/abs/key"); err == nil {
		t.Fatal("absolute key accepted")
	}
	if _, err := s.pathFor("org1/2026-06/exe.log.gz"); err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	// Stays under root once cleaned, but lands in another org's folder.
	for _, key := range []string{"org1/chunks/../../org2/2026-06/", "org1/./x", "org1//x"} {
		if _, err := s.pathFor(key); err == nil {
			t.Errorf("non-canonical key %q accepted", key)
		}
		if _, err := s.PresignGetByKey(context.Background(), key, time.Minute); err == nil {
			t.Errorf("GET signed for non-canonical key %q", key)
		}
		if _, err := s.PresignPutByKey(context.Background(), key, time.Minute); err == nil {
			t.Errorf("PUT signed for non-canonical key %q", key)
		}
	}
}

// TestChunkPutAndList: chunks PUT by key land under their prefix and list back
// in key order; a prefix nothing was uploaded to lists empty.
func TestChunkPutAndList(t *testing.T) {
	s := newTestStore(t)
	h := s.Handler()
	ctx := context.Background()
	for _, seq := range []int{1, 0} {
		putURL, err := s.PresignPutByKey(ctx, logobject.ChunkKey("org1", "exe1", seq), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, reqFromSignedURL(t, http.MethodPut, putURL, strings.NewReader("x")))
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT chunk %d: %d", seq, rec.Code)
		}
	}
	keys, err := s.ListKeys(ctx, logobject.ChunkPrefix("org1", "exe1"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{logobject.ChunkKey("org1", "exe1", 0), logobject.ChunkKey("org1", "exe1", 1)}
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Errorf("ListKeys = %v, want %v", keys, want)
	}
	if keys, err := s.ListKeys(ctx, logobject.ChunkPrefix("org1", "nope")); err != nil || len(keys) != 0 {
		t.Errorf("ListKeys(missing) = %v, %v", keys, err)
	}
	if err := s.DeleteBatch(ctx, want); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.root, "org1", "chunks", "exe1")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("chunk dir left behind after deleting its chunks: %v", err)
	}
}

// TestNewRemovesStaleTemps: a temp file a crashed upload left behind is gone
// once the store is opened; a fresh one (an upload that may still be running
// in another process's lifetime) and real archives stay.
func TestNewRemovesStaleTemps(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "org1", "2026-10")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, "exe1.log.gz.123.tmp")
	fresh := filepath.Join(dir, "exe2.log.gz.456.tmp")
	archive := filepath.Join(dir, "exe3.log.gz")
	for _, p := range []string{stale, fresh, archive} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-2 * time.Hour)
	for _, p := range []string{stale, archive} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	New(root, "http://test", []byte("test-key"))

	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("stale temp still there (err %v)", err)
	}
	for _, p := range []string{fresh, archive} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s removed: %v", filepath.Base(p), err)
		}
	}
}
