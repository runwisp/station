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
	"github.com/runwisp/station-backend/internal/platform/ptr"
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
	return ptr.Map(ms, epochMSToTime)
}

// timeToEpochMS converts a time.Time into the int64 epoch-ms the schema stores.
func timeToEpochMS(t time.Time) int64 {
	return t.UnixMilli()
}

// nullableTimeToEpochMS converts *time.Time into a nullable epoch-ms pointer.
func nullableTimeToEpochMS(t *time.Time) *int64 {
	return ptr.Map(t, timeToEpochMS)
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
	return new(boolToInt64(b))
}

// nullableBoolToInt64 / nullableInt64ToBool map a tri-state bool (nil =
// unknown) onto a nullable 0/1 INTEGER column.
func nullableBoolToInt64(b *bool) *int64 {
	return ptr.Map(b, boolToInt64)
}

func nullableInt64ToBool(v *int64) *bool {
	return ptr.Map(v, int64ToBool)
}

// serviceBackoffToString flattens the optional service restart-backoff enum
// onto the nullable text column. Nil means "use the daemon default".
func serviceBackoffToString(b *domain.ServiceRestartBackoff) *string {
	return ptr.Map(b, func(b domain.ServiceRestartBackoff) string { return string(b) })
}

// int64ToBool turns a 0/1 column into a bool. Anything non-zero is
// treated as true.
func int64ToBool(i int64) bool {
	return i != 0
}

// nullableIntToInt64 converts *int into a nullable *int64 (sqlc widens
// every column to int64).
func nullableIntToInt64(i *int) *int64 {
	return ptr.Map(i, func(i int) int64 { return int64(i) })
}

// nullableInt64ToInt converts sqlc's *int64 into a domain *int.
func nullableInt64ToInt(i *int64) *int {
	return ptr.Map(i, func(i int64) int { return int(i) })
}

// nullableDurationToInt64MS converts a *time.Duration into the *int64 (epoch
// ms) sqlc expects for nullable INTEGER duration columns.
func nullableDurationToInt64MS(d *time.Duration) *int64 {
	return ptr.Map(d, time.Duration.Milliseconds)
}

// nullableInt64MSToDuration converts a *int64 (ms) column into a
// *time.Duration domain value.
func nullableInt64MSToDuration(ms *int64) *time.Duration {
	return ptr.Map(ms, func(ms int64) time.Duration { return time.Duration(ms) * time.Millisecond })
}

// fromJSON decodes a nullable TEXT-stored JSON column; T's zero value for NULL
// or empty.
func fromJSON[T any](s *string) (T, error) {
	var out T
	if s == nil || *s == "" {
		return out, nil
	}
	err := json.Unmarshal([]byte(*s), &out)
	return out, err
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

// toJSON encodes v for a nullable TEXT-stored JSON column; NULL for a nil v,
// map or slice.
func toJSON(v any) (*string, error) {
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return nil, err
	}
	return new(string(b)), nil
}

// idsJSON encodes ids (or names) as the JSON array the *_json query arguments
// and the NOT NULL list columns take; nil is [].
func idsJSON(ids []string) string {
	b, _ := json.Marshal(ptr.OrEmpty(ids)) // a []string always encodes
	return string(b)
}

// requireRow is err, or core.ErrNotFound when a write matched no row.
func requireRow(n int64, err error) error {
	if err == nil && n == 0 {
		return core.ErrNotFound
	}
	return err
}
