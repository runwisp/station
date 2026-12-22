// Package testutil holds the test fakes and helpers several packages share.
package testutil

import (
	"context"
	"encoding/json"
	"math"
	"sync"
	"testing"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/memstate"
)

// Sessions is an in-memory core.SessionStore over a fixed session map. Its
// writes other than Revoke are no-ops.
type Sessions struct {
	mu   sync.Mutex
	byID map[string]core.Session
}

// NewSessions returns a store holding byID (nil for none).
func NewSessions(byID map[string]core.Session) *Sessions {
	if byID == nil {
		byID = map[string]core.Session{}
	}
	return &Sessions{byID: byID}
}

// Put stores sess under its ID.
func (s *Sessions) Put(sess core.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.byID[sess.ID] = sess
}

func (s *Sessions) Create(context.Context, domain.User, string, string, string, []string) (string, error) {
	return "", nil
}

func (s *Sessions) Lookup(_ context.Context, id string) (core.Session, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.byID[id]
	return v, ok, nil
}

func (s *Sessions) Revoke(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byID, id)
	return nil
}

func (s *Sessions) RevokeAllForUser(context.Context, string) error             { return nil }
func (s *Sessions) RefreshPermissions(context.Context, string, []string) error { return nil }
func (s *Sessions) RefreshPermissionsForOrg(context.Context, string, string, []string) error {
	return nil
}
func (s *Sessions) UpdateActiveOrg(context.Context, string, string, []string) error { return nil }

var _ core.SessionStore = (*Sessions)(nil)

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
