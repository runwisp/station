package notifymgmt

import (
	"context"
	"errors"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// Inbox page sizing. The DB list is cursor-paginated by id (DESC); a request
// for more than maxInboxLimit rows is clamped rather than rejected.
const (
	defaultInboxLimit = 50
	maxInboxLimit     = 200
)

// InboxPage is one page of inbox rows plus the caller's unread total. NextCursor
// is the id to pass as `before` for the following page; empty when the page is
// the last one.
type InboxPage struct {
	Notifications []domain.Notification
	UnreadCount   int64
	NextCursor    string
}

// ListInbox returns a page of the inbox rows scope lets the caller read and
// filter keeps (newest first) with userID's read state, and userID's unread
// count over every row scope lets them read (the bell's count, unfiltered). before is an exclusive id cursor (empty = newest page). limit is
// clamped to (0, maxInboxLimit].
func (s *Service) ListInbox(ctx context.Context, orgID, userID string, scope *domain.NotificationScope, filter domain.NotificationFilter, limit int, before string) (InboxPage, error) {
	if limit <= 0 || limit > maxInboxLimit {
		limit = defaultInboxLimit
	}
	repo, closeFn, err := s.open(ctx, orgID)
	if err != nil {
		return InboxPage{}, err
	}
	defer closeFn()

	// Over-fetch one row to detect whether a further page exists without a
	// second COUNT query.
	rows, err := repo.ListNotifications(ctx, userID, scope, filter, limit+1, before)
	if err != nil {
		return InboxPage{}, err
	}
	page := InboxPage{}
	if len(rows) > limit {
		rows = rows[:limit]
		page.NextCursor = rows[len(rows)-1].ID
	}
	page.Notifications = rows

	count, err := repo.CountUnreadNotifications(ctx, userID, scope)
	if err != nil {
		return InboxPage{}, err
	}
	page.UnreadCount = count
	return page, nil
}

// UnreadCount returns the number of inbox rows in scope userID hasn't read.
func (s *Service) UnreadCount(ctx context.Context, orgID, userID string, scope *domain.NotificationScope) (int64, error) {
	repo, closeFn, err := s.open(ctx, orgID)
	if err != nil {
		return 0, err
	}
	defer closeFn()
	return repo.CountUnreadNotifications(ctx, userID, scope)
}

// MarkRead marks one row read for userID. ErrNotificationNotFound when the
// row is absent or out of scope.
func (s *Service) MarkRead(ctx context.Context, orgID, userID string, scope *domain.NotificationScope, id string) error {
	repo, closeFn, err := s.open(ctx, orgID)
	if err != nil {
		return err
	}
	defer closeFn()
	if err := repo.MarkNotificationRead(ctx, userID, scope, id, s.now()); err != nil {
		return mapNotificationNotFound(err)
	}
	return nil
}

// MarkUnread clears userID's read flag on one row. ErrNotificationNotFound
// when gone or out of scope.
func (s *Service) MarkUnread(ctx context.Context, orgID, userID string, scope *domain.NotificationScope, id string) error {
	repo, closeFn, err := s.open(ctx, orgID)
	if err != nil {
		return err
	}
	defer closeFn()
	if err := repo.MarkNotificationUnread(ctx, userID, scope, id); err != nil {
		return mapNotificationNotFound(err)
	}
	return nil
}

// MarkAllRead marks every row in scope read for userID.
func (s *Service) MarkAllRead(ctx context.Context, orgID, userID string, scope *domain.NotificationScope) error {
	repo, closeFn, err := s.open(ctx, orgID)
	if err != nil {
		return err
	}
	defer closeFn()
	return repo.MarkAllNotificationsRead(ctx, userID, scope, s.now())
}

func mapNotificationNotFound(err error) error {
	if errors.Is(err, core.ErrNotFound) {
		return ErrNotificationNotFound
	}
	return err
}
