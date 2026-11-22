package notifymgmt

import (
	"context"
	"errors"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/memstate"
)

func TestRouteRejectsUnknownNotifier(t *testing.T) {
	svc := newService(t, newFakeRepo())
	_, err := svc.CreateRoute(context.Background(), RouteInput{
		OrgID:       "o",
		NotifierIDs: []string{"does-not-exist"},
	})
	if !errors.Is(err, ErrUnknownNotifier) {
		t.Fatalf("err = %v, want ErrUnknownNotifier", err)
	}
}

func TestRouteRejectsBadKind(t *testing.T) {
	svc := newService(t, newFakeRepo())
	_, err := svc.CreateRoute(context.Background(), RouteInput{
		OrgID: "o",
		Kinds: []string{"run.exploded"},
	})
	if !errors.Is(err, ErrInvalidKind) {
		t.Fatalf("err = %v, want ErrInvalidKind", err)
	}
}

func TestCreateRouteValidates(t *testing.T) {
	repo := newFakeRepo()
	svc := newService(t, repo)
	ctx := context.Background()
	n, _ := svc.CreateNotifier(ctx, CreateNotifierInput{OrgID: "o", Type: "inapp", Enabled: true})
	r, err := svc.CreateRoute(ctx, RouteInput{
		OrgID:       "o",
		Enabled:     true,
		Kinds:       []string{"run.failed"},
		MinSeverity: "warn",
		TaskGlob:    "deploy-*",
		NotifierIDs: []string{n.ID},
	})
	if err != nil {
		t.Fatalf("CreateRoute: %v", err)
	}
	if r.ID == "" || len(r.NotifierIDs) != 1 {
		t.Fatalf("route not persisted correctly: %+v", r)
	}
}

func TestInboxListPaginatesAndCountsUnread(t *testing.T) {
	repo := newFakeRepo()
	svc := newService(t, repo)
	ctx := context.Background()

	// Seed three unread rows with id-ordered keys (a<b<c).
	for _, id := range []string{"a", "b", "c"} {
		repo.notifications[id] = domain.Notification{ID: id}
	}

	page, err := svc.ListInbox(ctx, "o", "u", nil, 2, "")
	if err != nil {
		t.Fatalf("ListInbox: %v", err)
	}
	if len(page.Notifications) != 2 {
		t.Fatalf("page size = %d, want 2", len(page.Notifications))
	}
	if page.Notifications[0].ID != "c" || page.Notifications[1].ID != "b" {
		t.Fatalf("order = %v, want [c b]", []string{page.Notifications[0].ID, page.Notifications[1].ID})
	}
	if page.NextCursor != "b" {
		t.Fatalf("NextCursor = %q, want b", page.NextCursor)
	}
	if page.UnreadCount != 3 {
		t.Fatalf("UnreadCount = %d, want 3", page.UnreadCount)
	}

	// Second page exhausts the list (no further cursor).
	page2, err := svc.ListInbox(ctx, "o", "u", nil, 2, page.NextCursor)
	if err != nil {
		t.Fatalf("ListInbox page2: %v", err)
	}
	if len(page2.Notifications) != 1 || page2.Notifications[0].ID != "a" {
		t.Fatalf("page2 = %v, want [a]", page2.Notifications)
	}
	if page2.NextCursor != "" {
		t.Fatalf("page2 NextCursor = %q, want empty", page2.NextCursor)
	}
}

func TestInboxMarkReadUnreadAndAll(t *testing.T) {
	repo := newFakeRepo()
	svc := newService(t, repo)
	ctx := context.Background()
	for _, id := range []string{"a", "b"} {
		repo.notifications[id] = domain.Notification{ID: id}
	}

