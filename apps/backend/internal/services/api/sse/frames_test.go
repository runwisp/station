package sse

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWriteJSONErrorIsValidJSON(t *testing.T) {
	// A control byte reaches this function from a client-supplied fromLine; Go
	// quoting would emit \x01, which JSON does not accept.
	rec := httptest.NewRecorder()
	writeJSONError(rec, http.StatusBadRequest, "bad fromLine: \x01")
	if !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("body is not JSON: %q", rec.Body.String())
	}
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got["error"] != "bad fromLine: \x01" {
		t.Errorf("error = %q", got["error"])
	}
}
