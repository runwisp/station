package fsblob

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/logobject"
)

func TestPutAndOpenRange(t *testing.T) {
	s := newTestStore(t)
	s.SetOrgQuota(16)
	ctx := context.Background()
	key := logobject.IndexKey("org1", time.Date(2026, 11, 25, 23, 0, 0, 0, time.UTC), "01SHARD")
	if key != "org1/index/2026-11-25/01SHARD.lx" {
		t.Fatalf("IndexKey = %q", key)
	}
	usage := func() int64 {
		s.quota.mu.Lock()
		defer s.quota.mu.Unlock()
		return s.quota.usage["org1"]
	}

	if err := s.Put(ctx, key, strings.NewReader("0123456789"), 10); err != nil {
		t.Fatal(err)
	}
	rc, err := s.OpenRange(ctx, key, 3, 4)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(got) != "3456" {
		t.Fatalf("OpenRange = %q, want 3456", got)
	}

	// A replacement refunds the old object; a short reader stores nothing.
	if err := s.Put(ctx, key, strings.NewReader("abcdef"), 6); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, key, strings.NewReader("xy"), 5); err == nil {
		t.Fatal("Put of a short reader succeeded")
	}
	if u := usage(); u != 6 {
		t.Fatalf("usage = %d, want 6", u)
	}
	if err := s.Put(ctx, key+"2", strings.NewReader(strings.Repeat("z", 11)), 11); !errors.Is(err, errOverQuota) {
		t.Fatalf("Put past the cap = %v, want errOverQuota", err)
	}
	if u, disk := usage(), s.diskUsage("org1"); u != 6 || disk != 6 {
		t.Fatalf("usage %d, disk %d after refused puts, want 6 (no temp file left)", u, disk)
	}

	// Index shards live under the org, so deleting the org wipes them.
	if err := s.DeleteOrg(ctx, "org1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.OpenKey(ctx, key); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("shard after DeleteOrg: %v", err)
	}
	if err := s.Put(ctx, key, strings.NewReader("x"), 1); err == nil {
		t.Fatal("Put for a deleted org succeeded")
	}
}
