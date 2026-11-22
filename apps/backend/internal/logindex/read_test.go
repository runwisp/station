package logindex_test

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/runwisp/station-backend/internal/logindex"
	"github.com/runwisp/station-backend/internal/logindex/bloomshard"
	"github.com/runwisp/station-backend/internal/logindex/logindextest"
	"github.com/runwisp/station-backend/internal/logquery"
)

// ranges serves ranged reads of one object and counts them.
type ranges struct {
	data  []byte
	reads int
}

func (r *ranges) OpenRange(_ context.Context, _ string, off, n int64) (io.ReadCloser, error) {
	r.reads++
	return io.NopCloser(bytes.NewReader(r.data[off : off+n])), nil
}

func TestShardCandidates(t *testing.T) {
	ix := &bloomshard.Index{}
	var entries []logindex.Entry
	for _, e := range []struct{ run, task, text string }{
		{"r1", "t1", "deploy started\n"}, {"r2", "t2", "payment declined\n"}, {"r3", "t3", "payment settled\n"},
	} {
		arc := bytes.NewReader(logindextest.Gzip([]byte(e.text), 0))
		_, blocks, err := logindex.ParseHeader(arc)
		if err != nil {
			t.Fatal(err)
		}
		sk, err := ix.Build(t.Context(), arc, blocks)
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, logindex.Entry{RunID: e.run, TaskID: e.task, Blocks: blocks, Sketch: sk})
	}
	data, err := ix.Pack(entries)
	if err != nil {
		t.Fatal(err)
	}
	q, err := logquery.Parse("payment", false)
	if err != nil {
		t.Fatal(err)
	}
	store := &ranges{data: data}
	shard := logindex.Shard{Key: "org/index/2026-11-25/s.lx", Bytes: int64(len(data))}
	got, err := logindex.ShardCandidates(t.Context(), ix, store, shard, q, logindex.Filter{TaskIDs: []string{"t2"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Entry.RunID != "r2" || store.reads < 2 {
		t.Fatalf("candidates %+v after %d reads; want r2 through ranged reads", got, store.reads)
	}
}
