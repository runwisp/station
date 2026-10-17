package orgrepo

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// mapNotFound translates sql.ErrNoRows into core.ErrNotFound so service code
// can errors.Is against a transport-agnostic sentinel without importing
// database/sql. All other errors pass through unchanged.
func mapNotFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return core.ErrNotFound
	}
	return err
}

// mapConflict translates a unique violation (SQLSTATE 23505) into
// core.ErrConflict, wrapping the original for context.
func mapConflict(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return fmt.Errorf("%w: %s", core.ErrConflict, err.Error())
	}
	return err
}

// epochMSToTime converts the int64 epoch-ms the schema stores into time.Time.
func epochMSToTime(ms int64) time.Time {
	return time.UnixMilli(ms).UTC()
}

// nullableEpochMS converts a nullable epoch-ms pointer into *time.Time.
func nullableEpochMS(ms *int64) *time.Time {
	if ms == nil {
		return nil
	}
	t := time.UnixMilli(*ms).UTC()
	return &t
}

// timeToEpochMS converts a time.Time into the int64 epoch-ms the schema stores.
func timeToEpochMS(t time.Time) int64 {
	return t.UnixMilli()
}

// nullableTimeToEpochMS converts *time.Time into a nullable epoch-ms pointer.
func nullableTimeToEpochMS(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	ms := t.UnixMilli()
	return &ms
}

// boolToInt64 turns a Go bool into the int64 the schema uses for boolean
// columns (0/1).
func boolToInt64(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// boolToNullableInt64 stores a bool in a nullable INTEGER column as 0/1. Used
// for the service autostart flag, whose column is nullable but always written.
func boolToNullableInt64(b bool) *int64 {
	v := boolToInt64(b)
	return &v
}

// nullableBoolToInt64 / nullableInt64ToBool map a tri-state bool (nil =
// unknown) onto a nullable 0/1 INTEGER column.
func nullableBoolToInt64(b *bool) *int64 {
	if b == nil {
		return nil
	}
	return boolToNullableInt64(*b)
}

func nullableInt64ToBool(v *int64) *bool {
	if v == nil {
		return nil
	}
	b := *v != 0
	return &b
}

// serviceBackoffToString flattens the optional service restart-backoff enum
// onto the nullable text column. Nil means "use the daemon default".
func serviceBackoffToString(b *domain.ServiceRestartBackoff) *string {
	if b == nil {
		return nil
	}
	s := string(*b)
	return &s
}

// int64ToBool turns a 0/1 column into a bool. Anything non-zero is
// treated as true.
func int64ToBool(i int64) bool {
	return i != 0
}

// nullableIntToInt64 converts *int into a nullable *int64 (sqlc widens
// every column to int64).
func nullableIntToInt64(i *int) *int64 {
	if i == nil {
		return nil
	}
	v := int64(*i)
	return &v
}

// nullableInt64ToInt converts sqlc's *int64 into a domain *int.
func nullableInt64ToInt(i *int64) *int {
	if i == nil {
		return nil
	}
	v := int(*i)
	return &v
}

// nullableDurationToInt64MS converts a *time.Duration into the *int64 (epoch
// ms) sqlc expects for nullable INTEGER duration columns.
func nullableDurationToInt64MS(d *time.Duration) *int64 {
	if d == nil {
		return nil
	}
	ms := d.Milliseconds()
	return &ms
}

// nullableInt64MSToDuration converts a *int64 (ms) column into a
// *time.Duration domain value.
func nullableInt64MSToDuration(ms *int64) *time.Duration {
	if ms == nil {
		return nil
	}
	d := time.Duration(*ms) * time.Millisecond
	return &d
}

// jsonStringToMap unmarshals a TEXT-stored JSON object into a map[string]string.
// Empty input returns an empty map (the column is nullable as `*string`).
func jsonStringToMap(s *string) (map[string]string, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(*s), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// mapToJSONString marshals a string-keyed map to a JSON string. Nil maps
// emit nil so callers can pass *string through unchanged.
func mapToJSONString(m map[string]string) (*string, error) {
	if m == nil {
		return nil, nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	s := string(b)
	return &s, nil
}

// jsonStringToSlice unmarshals a TEXT-stored JSON array into a string slice.
func jsonStringToSlice(s *string) ([]string, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	var out []string
	if err := json.Unmarshal([]byte(*s), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// sliceToJSONString marshals a string slice into a JSON string.
func sliceToJSONString(v []string) (*string, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	s := string(b)
	return &s, nil
}

// rawJSONToString turns a non-empty json.RawMessage into a *string for
// TEXT-stored JSON columns.
func rawJSONToString(raw json.RawMessage) *string {
	if len(raw) == 0 {
		return nil
	}
	s := string(raw)
	return &s
}

// rawStringToJSON turns a TEXT-stored JSON column into a json.RawMessage
// (nil for NULL/empty).
func rawStringToJSON(s *string) json.RawMessage {
	if s == nil || *s == "" {
		return nil
	}
	return json.RawMessage(*s)
}

// jsonAnyToString marshals any value to a *string. Nil-in/empty-marshal
// produces nil-out so callers can pass *string through unchanged.
func jsonAnyToString(v any) (*string, error) {
	if v == nil {
		return nil, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if string(b) == "null" {
		return nil, nil
	}
	s := string(b)
	return &s, nil
}
