package testutil

import (
	"context"
	"errors"
	"maps"
	"strconv"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// Sessions is an in-memory core.SessionStore.
type Sessions struct {
	mu      sync.Mutex
	byID    map[string]core.Session
	created map[string]int // by user
}

// NewSessions returns a store holding byID (nil for none).
func NewSessions(byID map[string]core.Session) *Sessions {
	if byID == nil {
		byID = map[string]core.Session{}
	}
	return &Sessions{byID: byID, created: map[string]int{}}
}

// Put stores sess under its ID.
func (s *Sessions) Put(sess core.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.byID[sess.ID] = sess
}

// All returns the live sessions by ID.
func (s *Sessions) All() map[string]core.Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.byID)
}

// Create names a user's first session "<user id>.s" and numbers the later
// ones, so no ID comes back after a Revoke.
func (s *Sessions) Create(_ context.Context, u domain.User, orgID, ip, ua string, perms []string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := u.ID + ".s"
	s.created[u.ID]++
	if n := s.created[u.ID]; n > 1 {
		id += strconv.Itoa(n)
	}
	now := time.Now().UTC()
	s.byID[id] = core.Session{
		ID:          id,
		UserID:      u.ID,
		ActiveOrgID: orgID,
		Permissions: append([]string(nil), perms...),
		IP:          ip,
		UserAgent:   ua,
		CreatedAt:   now,
		ExpiresAt:   now.Add(time.Hour),
	}
	return id, nil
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

func (s *Sessions) RevokeAllForUser(_ context.Context, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.byID, func(_ string, v core.Session) bool { return v.UserID == userID })
	return nil
}

func (s *Sessions) RevokeOthers(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.byID, func(k string, v core.Session) bool { return v.UserID == s.byID[id].UserID && k != id })
	return nil
}

func (s *Sessions) RefreshPermissionsForOrg(_ context.Context, userID, orgID string, perms []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, v := range s.byID {
		if v.UserID == userID && v.ActiveOrgID == orgID {
			v.Permissions = append([]string(nil), perms...)
			s.byID[id] = v
		}
	}
	return nil
}

func (s *Sessions) UpdateActiveOrg(_ context.Context, id, orgID string, perms []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.byID[id]
	if !ok {
		return errors.New("session not found")
	}
	v.ActiveOrgID = orgID
	v.Permissions = append([]string(nil), perms...)
	s.byID[id] = v
	return nil
}

var _ core.SessionStore = (*Sessions)(nil)
