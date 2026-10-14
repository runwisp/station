// Package wire is the message codec (msgpack, honoring the `json:"…"` struct
// tag). Modules exchange encoded payloads over the event bus: each subscriber
// decodes its own copy, so no mutable value is shared across a module
// boundary, and handlers can be tested from raw bytes. The payload structs in
// internal/msg and the generated daemon types in internal/protocol/daemon
// round-trip through this codec.
//
// Keeping the codec here (rather than inside the event bus) lets a consumer
// decode a payload without importing the bus.
package wire

import (
	"bytes"
	"fmt"

	"github.com/vmihailenco/msgpack/v5"
)

// Encode marshals v as msgpack with json-tag awareness. Callers apply this
// explicitly before publishing.
func Encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := msgpack.NewEncoder(&buf)
	enc.SetCustomStructTag("json")
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("wire: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// Decode unmarshals msgpack data into v with json-tag awareness matching
// Encode.
func Decode(data []byte, v any) error {
	dec := msgpack.NewDecoder(bytes.NewReader(data))
	dec.SetCustomStructTag("json")
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("wire: decode: %w", err)
	}
	return nil
}
