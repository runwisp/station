package logobject

import (
	"testing"
	"time"
)

func TestOwnsKey(t *testing.T) {
	cases := []struct {
		name  string
		org   string
		key   string
		wants bool
	}{
		{"archive", "acme", LogObjectKey("acme", "exe-1", time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)), true},
		{"chunk prefix", "acme", ChunkPrefix("acme", "exe-1"), true},
		{"chunk object", "acme", ChunkKey("acme", "exe-1", 7), true},
		{"other org", "acme", LogObjectKey("other", "exe-1", time.Now()), false},
		{"bare prefix", "acme", "acme/", false},
		{"empty", "acme", "", false},
		{"empty org", "", "acme/x", false},
		{"traversal", "acme", "acme/../other/2026-01/exe.log.gz", false},
		{"hidden traversal", "acme", "acme/x/../../other/f.log.gz", false},
		{"empty segment", "acme", "acme//f.log.gz", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := OwnsKey(c.org, c.key); got != c.wants {
				t.Errorf("OwnsKey(%q, %q) = %v, want %v", c.org, c.key, got, c.wants)
			}
		})
	}
}

func TestValidArchiveKey(t *testing.T) {
	cases := []struct {
		name, org, exec, key string
		want                 bool
	}{
		{"canonical", "acme", "exe-1", "acme/2026-05/exe-1.log.gz", true},
		{"another month", "acme", "exe-1", "acme/2025-12/exe-1.log.gz", true},
		{"other org", "acme", "exe-1", "other/2026-05/exe-1.log.gz", false},
		{"other execution", "acme", "exe-1", "acme/2026-05/exe-2.log.gz", false},
		{"wrong suffix", "acme", "exe-1", "acme/2026-05/exe-1.log", false},
		{"bad month", "acme", "exe-1", "acme/2026-13/exe-1.log.gz", false},
		{"short month", "acme", "exe-1", "acme/26-05/exe-1.log.gz", false},
		{"extra path", "acme", "exe-1", "acme/2026-05/x/exe-1.log.gz", false},
		{"chunk prefix is not an archive", "acme", "exe-1", ChunkPrefix("acme", "exe-1"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ValidArchiveKey(c.org, c.exec, c.key); got != c.want {
				t.Errorf("ValidArchiveKey(%q, %q, %q) = %v, want %v", c.org, c.exec, c.key, got, c.want)
			}
		})
	}
}

func TestOwnsExecutionKey(t *testing.T) {
	archive := LogObjectKey("acme", "exe-1", time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC))
	if !OwnsExecutionKey("acme", "exe-1", archive) {
		t.Error("own archive key rejected")
	}
	if !OwnsExecutionKey("acme", "exe-1", ChunkPrefix("acme", "exe-1")) {
		t.Error("own chunk prefix rejected")
	}
	if OwnsExecutionKey("acme", "exe-1", ChunkPrefix("acme", "exe-2")) {
		t.Error("another execution's chunk prefix accepted")
	}
	// A daemon-chosen ID that climbs out of the org: its chunk prefix equals
	// itself, so only vetting the ID and the key's segments stops it.
	for _, id := range []string{"../../other/2026-05", "..", ".", "a/b"} {
		if OwnsExecutionKey("acme", id, ChunkPrefix("acme", id)) {
			t.Errorf("chunk prefix of execution ID %q accepted", id)
		}
	}
}
