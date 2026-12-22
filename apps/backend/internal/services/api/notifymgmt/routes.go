package notifymgmt

import (
	"context"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
)

// RouteInput is the create/update payload for a routing rule.
type RouteInput struct {
	OrgID       string
	ID          string // ignored on create
	Enabled     bool
	Kinds       []string
	MinSeverity string
	TaskGlob    string
	RunnerIDs   []string
	NotifierIDs []string
}

// CreateRoute validates and persists a new routing rule. Referenced notifier
// IDs must exist.
func (s *Service) CreateRoute(ctx context.Context, in RouteInput) (domain.NotificationRoute, error) {
	repo, closeFn, err := s.open(ctx, in.OrgID)
	if err != nil {
		return domain.NotificationRoute{}, err
	}
	defer closeFn()

	route := domain.NotificationRoute{
		ID:          s.idFunc(),
		Enabled:     in.Enabled,
		Kinds:       normalizeList(in.Kinds),
		MinSeverity: in.MinSeverity,
		TaskGlob:    in.TaskGlob,
		RunnerIDs:   normalizeList(in.RunnerIDs),
		NotifierIDs: normalizeList(in.NotifierIDs),
		CreatedAt:   s.now(),
		UpdatedAt:   s.now(),
	}
	if err := validateRoute(route); err != nil {
		return domain.NotificationRoute{}, err
	}
	if err := s.ensureNotifiersExist(ctx, repo, route.NotifierIDs); err != nil {
		return domain.NotificationRoute{}, err
	}
	if rs, err := repo.ListNotificationRoutes(ctx); err != nil {
		return domain.NotificationRoute{}, err
	} else if len(rs) >= maxOrgRoutes {
		return domain.NotificationRoute{}, ErrRouteLimit
	}
	saved, err := repo.InsertNotificationRoute(ctx, route)
	if err == nil {
		s.record(ctx, in.OrgID, "notification_route.create", "notification_route", saved.ID, "")
	}
	return saved, err
}

// UpdateRoute validates and overwrites an existing rule.
func (s *Service) UpdateRoute(ctx context.Context, in RouteInput) (domain.NotificationRoute, error) {
	repo, closeFn, err := s.open(ctx, in.OrgID)
	if err != nil {
		return domain.NotificationRoute{}, err
	}
	defer closeFn()

	existing, err := repo.GetNotificationRouteByID(ctx, in.ID)
	if err != nil {
		return domain.NotificationRoute{}, core.NotFoundAs(err, ErrRouteNotFound)
	}
	existing.Enabled = in.Enabled
	existing.Kinds = normalizeList(in.Kinds)
	existing.MinSeverity = in.MinSeverity
	existing.TaskGlob = in.TaskGlob
	existing.RunnerIDs = normalizeList(in.RunnerIDs)
	existing.NotifierIDs = normalizeList(in.NotifierIDs)
	existing.UpdatedAt = s.now()
	if err := validateRoute(existing); err != nil {
		return domain.NotificationRoute{}, err
	}
	if err := s.ensureNotifiersExist(ctx, repo, existing.NotifierIDs); err != nil {
		return domain.NotificationRoute{}, err
	}
	saved, err := repo.UpdateNotificationRoute(ctx, existing)
	if err != nil {
		return domain.NotificationRoute{}, core.NotFoundAs(err, ErrRouteNotFound)
	}
	s.record(ctx, in.OrgID, "notification_route.update", "notification_route", saved.ID, "")
	return saved, nil
}

// ListRoutes reads one page of the org's routing rules in id (declaration)
// order: after is the last id of the previous page ("" for the first).
// total is set on the first page only.
func (s *Service) ListRoutes(ctx context.Context, orgID, after string, limit int) (list []domain.NotificationRoute, more bool, total *int, err error) {
	repo, closeFn, err := s.open(ctx, orgID)
	if err != nil {
		return nil, false, nil, err
	}
	defer closeFn()
	return pagecursor.Read(limit, after == "",
		func(limit int) ([]domain.NotificationRoute, error) {
			return repo.ListNotificationRoutePage(ctx, after, limit)
		},
		func(limit int) (int, error) { return repo.CountNotificationRoutes(ctx, limit) })
}

// DeleteRoute removes a rule. ErrRouteNotFound when absent.
func (s *Service) DeleteRoute(ctx context.Context, orgID, id string) error {
	repo, closeFn, err := s.open(ctx, orgID)
	if err != nil {
		return err
	}
	defer closeFn()
	if err := repo.DeleteNotificationRoute(ctx, id); err != nil {
		return core.NotFoundAs(err, ErrRouteNotFound)
	}
	s.record(ctx, orgID, "notification_route.delete", "notification_route", id, "")
	return nil
}

// ensureNotifiersExist verifies every referenced notifier id resolves, so a
// route can't silently point at nothing. Empty list is allowed (a disabled or
// placeholder rule).
func (s *Service) ensureNotifiersExist(ctx context.Context, repo Repo, ids []string) error {
	for _, id := range ids {
		if _, err := repo.GetNotifierByID(ctx, id); err != nil {
			return ErrUnknownNotifier
		}
	}
	return nil
}

// normalizeList drops empty entries and guarantees a non-nil slice so DTOs
// marshal [] not null.
func normalizeList(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}
