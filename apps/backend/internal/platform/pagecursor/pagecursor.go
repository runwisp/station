// Package pagecursor is the keyset paging contract every REST list shares: a
// page is the rows after a cursor, never an offset, so a later page costs the
// same index seek as the first.
//
// A cursor is opaque to clients: base64url JSON of the sort it was made for
// and the last row's sort key (its id last, as the tie-breaker). Decoding a
// cursor under another sort, or one a client made up, fails with ErrInvalid.
package pagecursor

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const (
	// DefaultLimit and MaxLimit bound a page.
	DefaultLimit = 50
	MaxLimit     = 200
	// CountCap bounds the first page's total: counting walks every matching
	// row, so past the cap a list answers "CountCap+" (TotalCapped).
	CountCap = 10_000
)

// ErrInvalid reports a cursor that is malformed or belongs to another sort.
var ErrInvalid = errors.New("pagecursor: invalid cursor")

// Params is the paging half of a list request; list inputs embed it.
type Params struct {
	Limit int    `query:"limit" minimum:"1" maximum:"200" default:"50" doc:"Rows per page"`
	After string `query:"after" maxLength:"1024" doc:"nextCursor of the previous page; omit for the first page"`
}

// Page is the paging half of a list response; list bodies embed it.
type Page struct {
	NextCursor  string `json:"nextCursor,omitempty" doc:"Pass as after for the next page; absent on the last page"`
	Total       *int   `json:"total,omitempty" doc:"Matching rows, counted up to 10,000; first page only"`
	TotalCapped bool   `json:"totalCapped,omitempty" doc:"More rows match than total says"`
}

// SetTotal fills the first page's total from a count capped at CountCap+1;
// nil (a later page) sets none.
func (p *Page) SetTotal(n *int) {
	if n != nil {
		p.Total, p.TotalCapped = new(min(*n, CountCap)), *n > CountCap
	}
}

type wire struct {
	S string            `json:"s"`
	K []json.RawMessage `json:"k"`
}

// Encode returns the cursor that resumes sort after the row whose sort key
// is keys.
func Encode(sort string, keys ...any) string {
	w := wire{S: sort, K: make([]json.RawMessage, len(keys))}
	for i, k := range keys {
		b, err := json.Marshal(k)
		if err != nil {
			panic(fmt.Sprintf("pagecursor: encode key %d: %v", i, err))
		}
		w.K[i] = b
	}
	b, _ := json.Marshal(w)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Decode fills keys (pointers, in Encode's order) from raw, which must have
// been made for sort. An empty raw is the first page: keys stay as they are.
func Decode(raw, sort string, keys ...any) error {
	if raw == "" {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return ErrInvalid
	}
	var w wire
	if err := json.Unmarshal(b, &w); err != nil || w.S != sort || len(w.K) != len(keys) {
		return ErrInvalid
	}
	for i, k := range keys {
		if err := json.Unmarshal(w.K[i], k); err != nil {
			return ErrInvalid
		}
	}
	return nil
}

// EncodeAt is Encode for the newest-first lists keyed by a time and an id.
func EncodeAt(sort string, at time.Time, id string) string {
	return Encode(sort, at.UnixMilli(), id)
}

// DecodeAt reads a cursor EncodeAt wrote.
func DecodeAt(raw, sort string) (time.Time, string, error) {
	var ms int64
	var id string
	if err := Decode(raw, sort, &ms, &id); err != nil {
		return time.Time{}, "", err
	}
	return time.UnixMilli(ms).UTC(), id, nil
}

// Trim cuts a page read with limit+1 rows down to limit and reports whether
// a next page exists.
func Trim[T any](rows []T, limit int) ([]T, bool) {
	if len(rows) > limit {
		return rows[:limit], true
	}
	return rows, false
}

// Read reads one page of limit rows: list is asked for limit+1, so more tells
// whether a next page exists, and on the first page count is asked for the
// total, capped at CountCap+1 (Page.SetTotal reports the excess as capped).
func Read[T any](limit int, first bool, list func(limit int) ([]T, error), count func(limit int) (int, error)) (rows []T, more bool, total *int, err error) {
	rows, err = list(limit + 1)
	if err != nil {
		return nil, false, nil, err
	}
	rows, more = Trim(rows, limit)
	if first {
		n, err := count(CountCap + 1)
		if err != nil {
			return nil, false, nil, err
		}
		total = &n
	}
	return rows, more, total, nil
}
