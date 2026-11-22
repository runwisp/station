package logindex

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"testing"

	"github.com/runwisp/station-backend/internal/logindex/logindextest"
)

func testLog(lines int) []byte {
	var b bytes.Buffer
	for i := range lines {
		fmt.Fprintf(&b, "2026-11-25T10:00:%02d INFO line %d order %010d\n", i%60, i, i*7919)
	}
	return b.Bytes()
}

func TestParseHeaderBlockTable(t *testing.T) {
	raw := testLog(5000)
	arc := logindextest.Gzip(raw, 64<<10)

	zr, err := gzip.NewReader(bytes.NewReader(arc))
	if err != nil {
		t.Fatal(err)
	}
	whole, err := io.ReadAll(zr)
	if err != nil || !bytes.Equal(whole, raw) {
		t.Fatalf("gzip read back %d bytes, err %v; want the %d raw bytes", len(whole), err, len(raw))
	}

	r := bytes.NewReader(arc)
	start, blocks, err := ParseHeader(r)
	if err != nil {
		t.Fatal(err)
	}
	if got := int64(len(arc)) - int64(r.Len()); got != start {
		t.Fatalf("ParseHeader consumed %d bytes, reported deflateStart %d", got, start)
	}
	if len(blocks) < 3 {
		t.Fatalf("got %d blocks, want several", len(blocks))
	}
	var got []byte
	for i, b := range blocks {
		if !b.Seekable {
			t.Fatalf("block %d not seekable", i)
		}
		part, err := io.ReadAll(OpenBlock(io.NewSectionReader(bytes.NewReader(arc), b.Offset, b.CompLen), b))
		if err != nil {
			t.Fatalf("block %d: %v", i, err)
		}
		if int64(len(part)) != b.RawLen || part[len(part)-1] != '\n' {
			t.Fatalf("block %d: %d bytes, want %d ending at a line end", i, len(part), b.RawLen)
		}
		got = append(got, part...)
	}
	if !bytes.Equal(got, raw) {
		t.Fatal("blocks don't add up to the log")
	}
}

func TestParseHeaderWithoutTable(t *testing.T) {
	raw := testLog(100)
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Name, zw.Comment, zw.Extra = "run.log", "a comment", []byte{'X', 'Y', 2, 0, 1, 2}
	_, _ = zw.Write(raw)
	_ = zw.Close()
	arc := buf.Bytes()

	r := bytes.NewReader(arc)
	start, blocks, err := ParseHeader(r)
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(10 + 2 + 6 + len("run.log") + 1 + len("a comment") + 1); start != want {
		t.Fatalf("deflateStart = %d, want %d", start, want)
	}
	if len(blocks) != 1 || blocks[0].Seekable || blocks[0].Offset != start {
		t.Fatalf("blocks = %+v, want one non-seekable block at %d", blocks, start)
	}
	got, err := io.ReadAll(OpenBlock(r, blocks[0]))
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("OpenBlock read %d bytes, err %v", len(got), err)
	}
}

func TestParseHeaderRejects(t *testing.T) {
	if _, _, err := ParseHeader(bytes.NewReader([]byte("plain text log"))); err == nil {
		t.Fatal("plain text: want an error")
	}
	bad := []byte{0x1f, 0x8b, 8, 4, 0, 0, 0, 0, 0, 255, 7, 0, 'R', 'B', 3, 0, 1, 0x80, 0x80}
	if _, _, err := ParseHeader(bytes.NewReader(bad)); err == nil {
		t.Fatal("truncated table varint: want an error")
	}
}
