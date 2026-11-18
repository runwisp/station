package logobject

import (
	"testing"
	"time"
)

func TestLogObjectKey(t *testing.T) {
	frozen := time.Date(2026, 5, 17, 4, 0, 0, 0, time.UTC)
	got := LogObjectKey("org_abc", "exe_123", frozen)
	want := "org_abc/2026-05/exe_123.log.gz"
	if got != want {
		t.Errorf("LogObjectKey() = %q, want %q", got, want)
	}
}

func TestChunkKeys(t *testing.T) {
	prefix := ChunkPrefix("org_abc", "exe_123")
	if prefix != "org_abc/chunks/exe_123/" || !IsChunkPrefix(prefix) {
		t.Errorf("ChunkPrefix() = %q", prefix)
	}
	if got := ChunkKey("org_abc", "exe_123", 42); got != prefix+"000042.log.gz" {
		t.Errorf("ChunkKey() = %q", got)
	}
	if IsChunkPrefix(LogObjectKey("org_abc", "exe_123", time.Now())) {
		t.Error("an archive key is not a chunk prefix")
	}
}
