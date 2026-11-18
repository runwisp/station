// Package logindextest writes archives the way the daemon does, for tests.
package logindextest

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"encoding/binary"
	"hash/crc32"
)

// Gzip compresses raw as one gzip member. With blockSize > 0 it cuts the
// stream into blocks at the first line end at or past blockSize bytes, each
// from a fresh flate.Writer, and records them in the RB extra subfield (see
// logindex.ParseHeader). With blockSize <= 0 it writes plain gzip.
func Gzip(raw []byte, blockSize int) []byte {
	var out bytes.Buffer
	if blockSize <= 0 {
		zw := gzip.NewWriter(&out)
		_, _ = zw.Write(raw)
		_ = zw.Close()
		return out.Bytes()
	}
	var body bytes.Buffer
	table := []byte{1}
	rest := raw
	for {
		cut := len(rest)
		if blockSize < len(rest) {
			if i := bytes.IndexByte(rest[blockSize-1:], '\n'); i >= 0 {
				cut = blockSize + i
			}
		}
		start := body.Len()
		fw, _ := flate.NewWriter(&body, flate.DefaultCompression)
		_, _ = fw.Write(rest[:cut])
		last := cut == len(rest)
		if last {
			_ = fw.Close()
		} else {
			_ = fw.Flush()
		}
		table = binary.AppendUvarint(table, uint64(body.Len()-start))
		table = binary.AppendUvarint(table, uint64(cut))
		rest = rest[cut:]
		if last {
			break
		}
	}
	// ID1 ID2 CM FLG(FEXTRA|FNAME) MTIME(4) XFL OS
	out.Write([]byte{0x1f, 0x8b, 8, 4 | 8, 0, 0, 0, 0, 0, 255})
	out.Write(binary.LittleEndian.AppendUint16(nil, uint16(4+len(table))))
	out.Write([]byte{'R', 'B'})
	out.Write(binary.LittleEndian.AppendUint16(nil, uint16(len(table))))
	out.Write(table)
	out.WriteString("run.log\x00")
	out.Write(body.Bytes())
	out.Write(binary.LittleEndian.AppendUint32(nil, crc32.ChecksumIEEE(raw)))
	out.Write(binary.LittleEndian.AppendUint32(nil, uint32(len(raw))))
	return out.Bytes()
}
