// Package testutil holds the test fakes and helpers several packages share.
package testutil

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/memstate"
)

// License is a license of Kind, "community" being none in force. A test may
// switch Kind, as a key lapsing or arriving would. It takes no keys.
type License struct {
	core.License
	Kind string
}

func (l *License) Status() core.LicenseStatus { return core.LicenseStatus{Kind: l.Kind} }

// PageExecutions is the keyset page of all (already in list order) that f's
// cursor and limit select.
func PageExecutions(all []domain.Execution, f domain.ExecutionListFilter) []domain.Execution {
	start := 0
	if f.After != nil {
		for i, e := range all {
			if e.ID == f.After.ID {
				start = i + 1
				break
			}
		}
	}
	if start >= len(all) {
		return []domain.Execution{}
	}
	return append([]domain.Execution(nil), all[start:min(start+f.Limit, len(all))]...)
}

// MustJSON marshals v, failing the test on error.
func MustJSON(t testing.TB, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Bumped reports whether org was put on the wake index since the last call,
// then parks it out of reach so the next call starts clean.
func Bumped(w *memstate.WakeIndex, org string) bool {
	at, ok := w.Score(org)
	_ = w.Schedule(context.Background(), org, math.MaxInt64)
	return ok && at != math.MaxInt64
}
