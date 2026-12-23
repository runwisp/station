package notifymgmt

import (
	"context"
	"errors"
	"testing"

	"github.com/runwisp/station-backend/internal/testutil/orgfake"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/memstate"
)

func TestRouteRejectsUnknownNotifier(t *testing.T) {
	svc := newService(t, orgfake.NewNotifyRepo())
	_, err := svc.CreateRoute(context.Background(), RouteInput{
		OrgID:       "o",
		NotifierIDs: []string{"does-not-exist"},
	})
	if !errors.Is(err, ErrUnknownNotifier) {
		t.Fatalf("err = %v, want ErrUnknownNotifier", err)
	}
}

func TestRouteRejectsBadKind(t *testing.T) {
	svc := newService(t, orgfake.NewNotifyRepo())
	_, err := svc.CreateRoute(context.Background(), RouteInput{
		OrgID: "o",
		Kinds: []string{"run.exploded"},
	})
	if !errors.Is(err, ErrInvalidKind) {
		t.Fatalf("err = %v, want ErrInvalidKind", err)
	}
}

func TestCreateRouteValidates(t *testing.T) {
	repo := orgfake.NewNotifyRepo()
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
	repo := orgfake.NewNotifyRepo()
	svc := newService(t, repo)
	ctx := context.Background()

	// Seed three unread rows with id-ordered keys (a<b<c).
	for _, id := range []string{"a", "b", "c"} {
		repo.Notifications[id] = domain.Notification{ID: id}
	}

	page, err := svc.ListInbox(ctx, "o", "u", nil, domain.NotificationFilter{}, 2, "")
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
	page2, err := svc.ListInbox(ctx, "o", "u", nil, domain.NotificationFilter{}, 2, page.NextCursor)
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
	repo := orgfake.NewNotifyRepo()
	svc := newService(t, repo)
	ctx := context.Background()
	for _, id := range []string{"a", "b"} {
		repo.Notifications[id] = domain.Notification{ID: id}
	}

	if err := svc.MarkRead(ctx, "o", "u", nil, "a"); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	if n, _ := svc.UnreadCount(ctx, "o", "u", nil); n != 1 {
		t.Fatalf("unread after read = %d, want 1", n)
	}
	// Marking an already-read row read again just refreshes it.
	if err := svc.MarkRead(ctx, "o", "u", nil, "a"); err != nil {
		t.Fatalf("re-read: %v", err)
	}
	if err := svc.MarkUnread(ctx, "o", "u", nil, "a"); err != nil {
		t.Fatalf("MarkUnread: %v", err)
	}
	if n, _ := svc.UnreadCount(ctx, "o", "u", nil); n != 2 {
		t.Fatalf("unread after unread = %d, want 2", n)
	}
	if err := svc.MarkAllRead(ctx, "o", "u", nil); err != nil {
		t.Fatalf("MarkAllRead: %v", err)
	}
	if n, _ := svc.UnreadCount(ctx, "o", "u", nil); n != 0 {
		t.Fatalf("unread after mark-all = %d, want 0", n)
	}
	if err := svc.MarkRead(ctx, "o", "u", nil, "missing"); !errors.Is(err, ErrNotificationNotFound) {
		t.Fatalf("missing read err = %v, want ErrNotificationNotFound", err)
	}
}

func TestTestNotifierUnsealsAndReportsFailure(t *testing.T) {
	ctx := context.Background()
	base := newService(t, orgfake.NewNotifyRepo())
	d := &recordingDeliverer{}
	svc := New(base.repos, base.box, d, nil)
	n, err := svc.CreateNotifier(ctx, CreateNotifierInput{
		OrgID: "org1", Type: "slack", Enabled: true,
		Fields: map[string]string{"webhook_url": "https://hooks.slack.com/services/x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.TestNotifier(ctx, "org1", n.ID); err != nil {
		t.Fatalf("TestNotifier: %v", err)
	}
	if d.got["webhook_url"] != "https://hooks.slack.com/services/x" {
		t.Fatalf("deliverer got fields %v, want the unsealed webhook_url", d.got)
	}
	d.err = errors.New("status 404")
	if err := svc.TestNotifier(ctx, "org1", n.ID); !errors.Is(err, ErrTestFailed) {
		t.Fatalf("failed send: err = %v, want ErrTestFailed", err)
	}
}

// Test sends are capped per org.
func TestTestNotifierLimitedPerOrg(t *testing.T) {
	ctx := context.Background()
	base := newService(t, orgfake.NewNotifyRepo())
	svc := New(base.repos, base.box, &recordingDeliverer{}, nil)
	svc.SetTestLimiter(memstate.NewRateLimiter(nil))
	n, err := svc.CreateNotifier(ctx, CreateNotifierInput{
		OrgID: "org1", Type: "slack", Enabled: true,
		Fields: map[string]string{"webhook_url": "https://hooks.slack.com/services/x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range maxTests {
		if err := svc.TestNotifier(ctx, "org1", n.ID); err != nil {
			t.Fatalf("test %d: %v", i+1, err)
		}
	}
	if err := svc.TestNotifier(ctx, "org1", n.ID); !errors.Is(err, ErrTestLimited) {
		t.Fatalf("past the cap: err = %v, want ErrTestLimited", err)
	}
}
