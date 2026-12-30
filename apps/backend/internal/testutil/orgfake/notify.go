package orgfake

import (
	"context"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
)

// NotifyRepo is notifymgmt.Repo over one org's rows. A test touching a field
// while requests run holds the lock.
type NotifyRepo struct {
	sync.Mutex
	Mutes         map[domain.NotificationMute]bool
	Notifiers     map[string]domain.Notifier
	Routes        map[string]domain.NotificationRoute
	Notifications map[string]domain.Notification
	Tasks         map[string]domain.Task
	Runners       map[string]domain.Runner
}

// NewNotifyRepo returns an empty NotifyRepo.
func NewNotifyRepo() *NotifyRepo {
	return &NotifyRepo{
		Mutes:         map[domain.NotificationMute]bool{},
		Notifiers:     map[string]domain.Notifier{},
		Routes:        map[string]domain.NotificationRoute{},
		Notifications: map[string]domain.Notification{},
	}
}

func (f *NotifyRepo) InsertNotifier(_ context.Context, n domain.Notifier) (domain.Notifier, error) {
	f.Lock()
	defer f.Unlock()
	f.Notifiers[n.ID] = n
	return n, nil
}

func (f *NotifyRepo) UpdateNotifier(_ context.Context, n domain.Notifier) (domain.Notifier, error) {
	f.Lock()
	defer f.Unlock()
	if _, ok := f.Notifiers[n.ID]; !ok {
		return domain.Notifier{}, core.ErrNotFound
	}
	f.Notifiers[n.ID] = n
	return n, nil
}

func (f *NotifyRepo) GetNotifierByID(_ context.Context, id string) (domain.Notifier, error) {
	f.Lock()
	defer f.Unlock()
	n, ok := f.Notifiers[id]
	if !ok {
		return domain.Notifier{}, core.ErrNotFound
	}
	return n, nil
}

func (f *NotifyRepo) ListNotifiers(_ context.Context) ([]domain.Notifier, error) {
	f.Lock()
	defer f.Unlock()
	out := make([]domain.Notifier, 0, len(f.Notifiers))
	for _, n := range f.Notifiers {
		out = append(out, n)
	}
	return out, nil
}

func (f *NotifyRepo) DeleteNotifier(_ context.Context, id string) error {
	f.Lock()
	defer f.Unlock()
	if _, ok := f.Notifiers[id]; !ok {
		return core.ErrNotFound
	}
	delete(f.Notifiers, id)
	return nil
}

func (f *NotifyRepo) InsertNotificationRoute(_ context.Context, r domain.NotificationRoute) (domain.NotificationRoute, error) {
	f.Lock()
	defer f.Unlock()
	f.Routes[r.ID] = r
	return r, nil
}

func (f *NotifyRepo) UpdateNotificationRoute(_ context.Context, r domain.NotificationRoute) (domain.NotificationRoute, error) {
	f.Lock()
	defer f.Unlock()
	if _, ok := f.Routes[r.ID]; !ok {
		return domain.NotificationRoute{}, core.ErrNotFound
	}
	f.Routes[r.ID] = r
	return r, nil
}

func (f *NotifyRepo) GetNotificationRouteByID(_ context.Context, id string) (domain.NotificationRoute, error) {
	f.Lock()
	defer f.Unlock()
	r, ok := f.Routes[id]
	if !ok {
		return domain.NotificationRoute{}, core.ErrNotFound
	}
	return r, nil
}

func (f *NotifyRepo) ListNotificationRoutes(_ context.Context) ([]domain.NotificationRoute, error) {
	f.Lock()
	defer f.Unlock()
	out := make([]domain.NotificationRoute, 0, len(f.Routes))
	for _, r := range f.Routes {
		out = append(out, r)
	}
	return out, nil
}

func (f *NotifyRepo) DeleteNotificationRoute(_ context.Context, id string) error {
	f.Lock()
	defer f.Unlock()
	if _, ok := f.Routes[id]; !ok {
		return core.ErrNotFound
	}
	delete(f.Routes, id)
	return nil
}

func (f *NotifyRepo) ListNotificationMutes(context.Context) ([]domain.NotificationMute, error) {
	f.Lock()
	defer f.Unlock()
	out := []domain.NotificationMute{}
	for m := range f.Mutes {
		out = append(out, m)
	}
	return out, nil
}

func (f *NotifyRepo) SetNotificationMute(_ context.Context, m domain.NotificationMute, muted bool, _ time.Time) error {
	f.Lock()
	defer f.Unlock()
	if muted {
		f.Mutes[m] = true
	} else {
		delete(f.Mutes, m)
	}
	return nil
}

func (f *NotifyRepo) GetTaskByID(_ context.Context, id string) (domain.Task, error) {
	if t, ok := f.Tasks[id]; ok {
		return t, nil
	}
	return domain.Task{}, core.ErrNotFound
}

func (f *NotifyRepo) GetRunnerByID(_ context.Context, id string) (domain.Runner, error) {
	if r, ok := f.Runners[id]; ok {
		return r, nil
	}
	return domain.Runner{}, core.ErrNotFound
}

// ListNotifications is newest first by id; before is an exclusive id cursor.
func (f *NotifyRepo) ListNotifications(_ context.Context, _ string, _ *domain.NotificationScope, _ domain.NotificationFilter, limit int, before string) ([]domain.Notification, error) {
	f.Lock()
	defer f.Unlock()
	ids := make([]string, 0, len(f.Notifications))
	for id := range f.Notifications {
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
		out = append(out, f.Notifications[id])
	}
	return out, nil
}

func (f *NotifyRepo) CountUnreadNotifications(_ context.Context, _ string, _ *domain.NotificationScope) (int64, error) {
	f.Lock()
	defer f.Unlock()
	var n int64
	for _, row := range f.Notifications {
		if row.ReadAt == nil {
			n++
		}
	}
	return n, nil
}

func (f *NotifyRepo) MarkNotificationRead(_ context.Context, _ string, _ *domain.NotificationScope, id string, at time.Time) error {
	f.Lock()
	defer f.Unlock()
	row, ok := f.Notifications[id]
	if !ok {
		return core.ErrNotFound
	}
	row.ReadAt = &at
	f.Notifications[id] = row
	return nil
}

func (f *NotifyRepo) MarkNotificationUnread(_ context.Context, _ string, _ *domain.NotificationScope, id string) error {
	f.Lock()
	defer f.Unlock()
	row, ok := f.Notifications[id]
	if !ok {
		return core.ErrNotFound
	}
	row.ReadAt = nil
	f.Notifications[id] = row
	return nil
}

func (f *NotifyRepo) MarkAllNotificationsRead(_ context.Context, _ string, _ *domain.NotificationScope, at time.Time) error {
	f.Lock()
	defer f.Unlock()
	for id, row := range f.Notifications {
		if row.ReadAt == nil {
			row.ReadAt = &at
			f.Notifications[id] = row
		}
	}
	return nil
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

func (f *NotifyRepo) ListNotifierPage(ctx context.Context, after string, limit int) ([]domain.Notifier, error) {
	all, _ := f.ListNotifiers(ctx)
	return pageByID(all, func(n domain.Notifier) string { return n.ID }, after, limit), nil
}

func (f *NotifyRepo) CountNotifiers(ctx context.Context, limit int) (int, error) {
	rows, err := f.ListNotifierPage(ctx, "", limit)
	return len(rows), err
}

func (f *NotifyRepo) ListNotificationRoutePage(ctx context.Context, after string, limit int) ([]domain.NotificationRoute, error) {
	all, _ := f.ListNotificationRoutes(ctx)
	return pageByID(all, func(r domain.NotificationRoute) string { return r.ID }, after, limit), nil
}

func (f *NotifyRepo) CountNotificationRoutes(ctx context.Context, limit int) (int, error) {
	rows, err := f.ListNotificationRoutePage(ctx, "", limit)
	return len(rows), err
}
