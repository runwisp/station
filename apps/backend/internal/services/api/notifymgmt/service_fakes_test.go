package notifymgmt

import (
	"context"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// fakeRepo is a map-backed Repo for service tests.
type fakeRepo struct {
	mutes         map[domain.NotificationMute]bool
	notifiers     map[string]domain.Notifier
	routes        map[string]domain.NotificationRoute
	notifications map[string]domain.Notification
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		notifiers:     map[string]domain.Notifier{},
		routes:        map[string]domain.NotificationRoute{},
		notifications: map[string]domain.Notification{},
	}
}

func (f *fakeRepo) InsertNotifier(_ context.Context, n domain.Notifier) (domain.Notifier, error) {
	f.notifiers[n.ID] = n
	return n, nil
}

func (f *fakeRepo) UpdateNotifier(_ context.Context, n domain.Notifier) (domain.Notifier, error) {
	if _, ok := f.notifiers[n.ID]; !ok {
		return domain.Notifier{}, core.ErrNotFound
	}
	f.notifiers[n.ID] = n
	return n, nil
}

func (f *fakeRepo) GetNotifierByID(_ context.Context, id string) (domain.Notifier, error) {
	n, ok := f.notifiers[id]
	if !ok {
		return domain.Notifier{}, core.ErrNotFound
	}
	return n, nil
}

func (f *fakeRepo) ListNotifiers(_ context.Context) ([]domain.Notifier, error) {
	out := make([]domain.Notifier, 0, len(f.notifiers))
	for _, n := range f.notifiers {
		out = append(out, n)
	}
	return out, nil
}

func (f *fakeRepo) DeleteNotifier(_ context.Context, id string) error {
	if _, ok := f.notifiers[id]; !ok {
		return core.ErrNotFound
	}
	delete(f.notifiers, id)
	return nil
}

func (f *fakeRepo) InsertNotificationRoute(_ context.Context, r domain.NotificationRoute) (domain.NotificationRoute, error) {
	f.routes[r.ID] = r
	return r, nil
}

func (f *fakeRepo) UpdateNotificationRoute(_ context.Context, r domain.NotificationRoute) (domain.NotificationRoute, error) {
	if _, ok := f.routes[r.ID]; !ok {
		return domain.NotificationRoute{}, core.ErrNotFound
	}
	f.routes[r.ID] = r
	return r, nil
}

func (f *fakeRepo) GetNotificationRouteByID(_ context.Context, id string) (domain.NotificationRoute, error) {
	r, ok := f.routes[id]
	if !ok {
		return domain.NotificationRoute{}, core.ErrNotFound
	}
	return r, nil
}

func (f *fakeRepo) ListNotificationRoutes(_ context.Context) ([]domain.NotificationRoute, error) {
	out := make([]domain.NotificationRoute, 0, len(f.routes))
	for _, r := range f.routes {
		out = append(out, r)
	}
	return out, nil
}

func (f *fakeRepo) DeleteNotificationRoute(_ context.Context, id string) error {
	if _, ok := f.routes[id]; !ok {
		return core.ErrNotFound
	}
	delete(f.routes, id)
	return nil
}

// In-app inbox surface (read + read-state). Newest-first by id; before is an
// exclusive id cursor.
func (f *fakeRepo) ListNotificationMutes(context.Context) ([]domain.NotificationMute, error) {
	out := []domain.NotificationMute{}
	for m := range f.mutes {
		out = append(out, m)
	}
	return out, nil
}
func (f *fakeRepo) SetNotificationMute(_ context.Context, m domain.NotificationMute, muted bool, _ time.Time) error {
	if f.mutes == nil {
		f.mutes = map[domain.NotificationMute]bool{}
	}
	if muted {
		f.mutes[m] = true
	} else {
		delete(f.mutes, m)
	}
	return nil
}

func (f *fakeRepo) ListNotifications(_ context.Context, _ string, _ *domain.NotificationScope, _ domain.NotificationFilter, limit int, before string) ([]domain.Notification, error) {
	ids := make([]string, 0, len(f.notifications))
	for id := range f.notifications {
		if before == "" || id < before {
			ids = append(ids, id)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	out := make([]domain.Notification, 0, limit)
	for _, id := range ids {
		if len(out) >= limit {
			break
		}
		out = append(out, f.notifications[id])
	}
	return out, nil
}

func (f *fakeRepo) CountUnreadNotifications(_ context.Context, _ string, _ *domain.NotificationScope) (int64, error) {
	var n int64
	for _, row := range f.notifications {
		if row.ReadAt == nil {
			n++
		}
	}
	return n, nil
}

func (f *fakeRepo) MarkNotificationRead(_ context.Context, _ string, _ *domain.NotificationScope, id string, at time.Time) error {
	row, ok := f.notifications[id]
	if !ok {
		return core.ErrNotFound
	}
	row.ReadAt = &at
	f.notifications[id] = row
	return nil
}

func (f *fakeRepo) MarkNotificationUnread(_ context.Context, _ string, _ *domain.NotificationScope, id string) error {
	row, ok := f.notifications[id]
	if !ok {
		return core.ErrNotFound
	}
	row.ReadAt = nil
	f.notifications[id] = row
	return nil
}

func (f *fakeRepo) MarkAllNotificationsRead(_ context.Context, _ string, _ *domain.NotificationScope, at time.Time) error {
	for id, row := range f.notifications {
		if row.ReadAt == nil {
			row.ReadAt = &at
			f.notifications[id] = row
		}
	}
	return nil
}

// repoFor wraps a single fakeRepo for all orgs.
type repoFor struct{ repo Repo }

func (r repoFor) Open(context.Context, string) (Repo, func(), error) {
	return r.repo, func() {}, nil
}

type recordingDeliverer struct {
	got map[string]string
	err error
}

func (d *recordingDeliverer) Deliver(_ context.Context, _ string, _ domain.Notifier, fields map[string]string, _ domain.Severity, _, _ string) error {
	d.got = fields
	return d.err
}

// pageByID mirrors the id-order keyset pages of the real repo.
func pageByID[T any](all []T, id func(T) string, after string, limit int) []T {
	slices.SortFunc(all, func(a, b T) int { return strings.Compare(id(a), id(b)) })
	var out []T
	for _, v := range all {
		if id(v) > after && len(out) < limit {
			out = append(out, v)
		}
	}
	return out
}

func (f *fakeRepo) ListNotifierPage(ctx context.Context, after string, limit int) ([]domain.Notifier, error) {
	all, _ := f.ListNotifiers(ctx)
	return pageByID(all, func(n domain.Notifier) string { return n.ID }, after, limit), nil
}

func (f *fakeRepo) CountNotifiers(ctx context.Context, limit int) (int, error) {
	rows, err := f.ListNotifierPage(ctx, "", limit)
	return len(rows), err
}

func (f *fakeRepo) ListNotificationRoutePage(ctx context.Context, after string, limit int) ([]domain.NotificationRoute, error) {
	all, _ := f.ListNotificationRoutes(ctx)
	return pageByID(all, func(r domain.NotificationRoute) string { return r.ID }, after, limit), nil
}

func (f *fakeRepo) CountNotificationRoutes(ctx context.Context, limit int) (int, error) {
	rows, err := f.ListNotificationRoutePage(ctx, "", limit)
	return len(rows), err
}
