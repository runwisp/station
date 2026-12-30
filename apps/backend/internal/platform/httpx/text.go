package httpx

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"
)

// errNUL refuses a character Postgres stores in no text, and no script,
// argument or environment variable can hold.
var errNUL = errors.New(`text can't contain the NUL character (\u0000)`)

func validText(s string) bool { return utf8.ValidString(s) && !strings.Contains(s, "\x00") }

// ValidText answers 400 to a request whose path, query or Idempotency-Key is
// text the database can't store or compare: invalid UTF-8, or a NUL.
// UnmarshalJSON covers bodies.
func ValidText(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ok := validText(r.URL.Path) && validText(r.Header.Get("Idempotency-Key"))
		for k, vs := range r.URL.Query() {
			ok = ok && validText(k) && validText(strings.Join(vs, ""))
		}
		if !ok {
			WriteProblem(w, http.StatusBadRequest, "The address or a header has a character that isn't valid text.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// UnmarshalJSON is json.Unmarshal refusing strings with a NUL. Invalid UTF-8
// in them is replaced by the decoder, and a raw NUL isn't valid JSON.
func UnmarshalJSON(data []byte, v any) error {
	for i := 0; i < len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		if bytes.HasPrefix(data[i:], []byte(`\u0000`)) {
			return errNUL
		}
		i++ // the escaped character, which may be a backslash
	}
	return json.Unmarshal(data, v)
}

// WriteProblem answers with huma's application/problem+json error envelope,
// for middleware that runs outside huma.
func WriteProblem(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"title": http.StatusText(status), "status": status, "detail": detail,
	})
}
