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

