package platformrepo

import (
	"database/sql"
	"errors"
	"time"

	"github.com/runwisp/station-backend/internal/core"
)

// mapNotFound maps sql.ErrNoRows to core.ErrNotFound so service code can
// errors.Is against a transport-agnostic sentinel without importing
// database/sql.
func mapNotFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return core.ErrNotFound
	}
	return err
}

// epochMSToTime converts a wall-clock epoch-ms integer (the BIGINT the schema
// stores) into a time.Time. Used by every model
// converter.
func epochMSToTime(ms int64) time.Time {
	return time.UnixMilli(ms).UTC()
}

// nullableEpochMS converts a nullable epoch-ms pointer into a *time.Time.
// nil-in → nil-out.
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

// nullableTimeToEpochMS converts a *time.Time into a nullable epoch-ms
// pointer.
func nullableTimeToEpochMS(t *time.Time) *int64 {
	if t == nil {
		return nil
	}
	ms := t.UnixMilli()
	return &ms
}
