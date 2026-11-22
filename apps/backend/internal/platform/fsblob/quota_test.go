package fsblob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/logobject"
)

// An org at its quota gets 507 on its next upload; another org and the org
// after a delete can upload again. An upload that would take the org past the
// cap is cut off with 507 and refunded, so concurrent uploads can't overshoot.
func TestOrgQuota(t *testing.T) {
	s := newTestStore(t)
	s.SetOrgQuota(10)
	h := s.Handler()
	ctx := context.Background()
	put := func(org, exec, body string) int {
		t.Helper()
		u, err := s.LogPutURL(ctx, org, exec, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, reqFromSignedURL(t, http.MethodPut, u, strings.NewReader(body)))
		return rec.Code
	}
	if code := put("org1", "e0", "0123456789ab"); code != http.StatusInsufficientStorage {
		t.Fatalf("upload past the cap = %d, want 507", code)
	}
	if code := put("org1", "e1", "0123456789"); code != http.StatusOK {
		t.Fatalf("upload up to the cap = %d (the refused one must be refunded)", code)
	}
	if code := put("org1", "e2", "x"); code != http.StatusInsufficientStorage {
		t.Fatalf("over quota = %d, want 507", code)
	}
	if code := put("org2", "e3", "x"); code != http.StatusOK {
		t.Fatalf("other org = %d", code)
	}
	if err := s.DeleteBatch(ctx, []string{s.Key("org1", "e1")}); err != nil {
		t.Fatal(err)
	}
	if code := put("org1", "e2", "x"); code != http.StatusOK {
		t.Fatalf("after delete = %d", code)
	}
}

// Racing overwrites of one chunk refund the replaced file's size once, not
// once per upload: the counted usage stays what the disk holds, so an org
// can't overwrite its way past the quota.
func TestChunkOverwriteRaceKeepsQuotaHonest(t *testing.T) {
	s := newTestStore(t)
	s.SetOrgQuota(1 << 20)
	h := s.Handler()
	ctx := context.Background()
	key := logobject.ChunkKey("org1", "exe1", 0)
	put := func(body string) {
		u, err := s.PresignPutByKey(ctx, key, time.Hour)
		if err != nil {
			t.Error(err)
			return
		}
		h.ServeHTTP(httptest.NewRecorder(), reqFromSignedURL(t, http.MethodPut, u, strings.NewReader(body)))
	}
	put(strings.Repeat("x", 4096))
	var wg sync.WaitGroup
	for range 64 {
		wg.Go(func() { put("y") })
	}
	wg.Wait()
	s.quota.mu.Lock()
	counted := s.quota.usage["org1"]
	s.quota.mu.Unlock()
	if disk := s.diskUsage("org1"); counted != disk {
		t.Fatalf("counted usage %d, disk holds %d", counted, disk)
	}
}

// A signed upload that stops sending is cut off once it has been idle for
// transferIdle, instead of holding its connection open for good.
func TestStalledUploadIsCutOff(t *testing.T) {
	old := transferIdle
	transferIdle = 200 * time.Millisecond
	defer func() { transferIdle = old }()
	s := newTestStore(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	u, err := s.LogPutURL(context.Background(), "org1", "e1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	pu, _ := url.Parse(u)
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintf(c, "PUT %s HTTP/1.1\r\nHost: x\r\nContent-Length: 100\r\n\r\nx", pu.RequestURI())
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	start := time.Now()
	_, _ = io.Copy(io.Discard, c) // returns once the server gives up
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("stalled upload held its connection for %v", took)
	}
}

// An upload signed before its org was deleted can't recreate the org's
// folder after the purge; other orgs upload as before.
func TestUploadAfterOrgPurgeRefused(t *testing.T) {
	s := newTestStore(t)
	h := s.Handler()
	ctx := context.Background()
	gone, err := s.LogPutURL(ctx, "org1", "e1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	kept, _ := s.LogPutURL(ctx, "org2", "e2", time.Hour)
	if err := s.DeleteOrg(ctx, "org1"); err != nil {
		t.Fatal(err)
	}
	for u, want := range map[string]int{gone: http.StatusGone, kept: http.StatusOK} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, reqFromSignedURL(t, http.MethodPut, u, strings.NewReader("x")))
		if rec.Code != want {
			t.Fatalf("PUT %s = %d, want %d", u, rec.Code, want)
		}
	}
	if _, err := os.Stat(filepath.Join(s.root, "org1")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("purged org's folder came back: %v", err)
	}
}

// An upload that trickles a byte just inside transferIdle is still cut off
// at maxTransfer.
func TestTricklingUploadIsCutOff(t *testing.T) {
	oldIdle, oldMax := transferIdle, maxTransfer
	transferIdle, maxTransfer = 300*time.Millisecond, 600*time.Millisecond
	defer func() { transferIdle, maxTransfer = oldIdle, oldMax }()
	s := newTestStore(t)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	u, err := s.LogPutURL(context.Background(), "org1", "e1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	pu, _ := url.Parse(u)
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprintf(c, "PUT %s HTTP/1.1\r\nHost: x\r\nContent-Length: 1000\r\n\r\n", pu.RequestURI())
	done := make(chan time.Duration, 1)
	start := time.Now()
	go func() {
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, _ = io.Copy(io.Discard, c) // returns once the server gives up
		done <- time.Since(start)
	}()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case took := <-done:
			if took > 3*time.Second {
				t.Fatalf("trickling upload held its connection for %v", took)
			}
			return
		case <-tick.C:
			_, _ = c.Write([]byte("x"))
		}
	}
}

// One org's uploads in flight stop at maxOrgPuts; other orgs still upload.
func TestUploadsInFlightCappedPerOrg(t *testing.T) {
	s := newTestStore(t)
	h := s.Handler()
	ctx := context.Background()
	var wg sync.WaitGroup
	writers := make([]*io.PipeWriter, 0, maxOrgPuts)
	for i := range maxOrgPuts {
		u, err := s.LogPutURL(ctx, "org1", fmt.Sprintf("e%d", i), time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		pr, pw := io.Pipe()
		writers = append(writers, pw)
		req := reqFromSignedURL(t, http.MethodPut, u, pr)
		wg.Go(func() { h.ServeHTTP(httptest.NewRecorder(), req) })
		_, _ = pw.Write([]byte("x")) // returns once the upload is reading
	}
	put := func(org string) int {
		u, _ := s.LogPutURL(ctx, org, "late", time.Hour)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, reqFromSignedURL(t, http.MethodPut, u, strings.NewReader("x")))
		return rec.Code
	}
	if code := put("org1"); code != http.StatusTooManyRequests {
		t.Errorf("upload past the cap = %d, want 429", code)
	}
	if code := put("org2"); code != http.StatusOK {
		t.Errorf("another org's upload = %d, want 200", code)
	}
	for _, pw := range writers {
		_ = pw.Close()
	}
	wg.Wait()
	if code := put("org1"); code != http.StatusOK {
		t.Errorf("upload after the others finished = %d, want 200", code)
	}
}
