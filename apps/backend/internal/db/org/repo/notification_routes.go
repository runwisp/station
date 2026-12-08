package orgrepo

import (
	"context"
	"encoding/json"

	"github.com/runwisp/station-backend/internal/core"
	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// decodeStringList decodes a NOT-NULL TEXT column holding a JSON array. Empty
// or invalid input decodes to an empty (non-nil) slice so DTOs marshal [].
func decodeStringList(s string) []string {
	if s == "" || s == "[]" {
		return []string{}
	}
	var out []string
	if err := json.Unmarshal([]byte(s), &out); err != nil || out == nil {
		return []string{}
	}
	return out
}

func encodeStringList(v []string) string {
	if len(v) == 0 {
		return "[]"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// InsertNotificationRoute writes a new routing rule.
func (r *Repo) InsertNotificationRoute(ctx context.Context, route domain.NotificationRoute) (domain.NotificationRoute, error) {
	row, err := r.q.InsertNotificationRoute(ctx, orgsqlc.InsertNotificationRouteParams{
		OrgID:       r.orgID,
		ID:          route.ID,
		Enabled:     boolToInt64(route.Enabled),
		Kinds:       encodeStringList(route.Kinds),
		MinSeverity: route.MinSeverity,
		TaskGlob:    route.TaskGlob,
		RunnerIds:   encodeStringList(route.RunnerIDs),
		NotifierIds: encodeStringList(route.NotifierIDs),
		CreatedAt:   timeToEpochMS(route.CreatedAt),
		UpdatedAt:   timeToEpochMS(route.UpdatedAt),
	})
	if err != nil {
		return domain.NotificationRoute{}, mapConflict(err)
	}
	return toDomainRoute(row), nil
}

// UpdateNotificationRoute overwrites an existing rule. core.ErrNotFound when
// no row matched.
func (r *Repo) UpdateNotificationRoute(ctx context.Context, route domain.NotificationRoute) (domain.NotificationRoute, error) {
	row, err := r.q.UpdateNotificationRoute(ctx, orgsqlc.UpdateNotificationRouteParams{
		OrgID:       r.orgID,
		Enabled:     boolToInt64(route.Enabled),
		Kinds:       encodeStringList(route.Kinds),
		MinSeverity: route.MinSeverity,
		TaskGlob:    route.TaskGlob,
		RunnerIds:   encodeStringList(route.RunnerIDs),
		NotifierIds: encodeStringList(route.NotifierIDs),
		UpdatedAt:   timeToEpochMS(route.UpdatedAt),
		ID:          route.ID,
	})
	if err != nil {
		return domain.NotificationRoute{}, mapNotFound(err)
	}
	return toDomainRoute(row), nil
}

// GetNotificationRouteByID fetches one rule. core.ErrNotFound when absent.
func (r *Repo) GetNotificationRouteByID(ctx context.Context, id string) (domain.NotificationRoute, error) {
	row, err := r.q.GetNotificationRouteByID(ctx, orgsqlc.GetNotificationRouteByIDParams{OrgID: r.orgID, ID: id})
	if err != nil {
		return domain.NotificationRoute{}, mapNotFound(err)
	}
	return toDomainRoute(row), nil
}

// ListNotificationRoutes returns all rules in declaration order.
func (r *Repo) ListNotificationRoutes(ctx context.Context) ([]domain.NotificationRoute, error) {
	rows, err := r.q.ListNotificationRoutes(ctx, r.orgID)
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, toDomainRoute), nil
}

// HasEnabledNotificationRoutes reports whether any enabled route exists.
func (r *Repo) HasEnabledNotificationRoutes(ctx context.Context) (bool, error) {
	v, err := r.q.HasEnabledNotificationRoutes(ctx, r.orgID)
	return v != 0, err
}

// HasEnabledRouteListingKind reports whether an enabled route lists kind
// explicitly - the only way an opt-in kind like run.started can match.
func (r *Repo) HasEnabledRouteListingKind(ctx context.Context, kind string) (bool, error) {
	v, err := r.q.HasEnabledRouteListingKind(ctx, orgsqlc.HasEnabledRouteListingKindParams{OrgID: r.orgID, Kind: kind})
	return v != 0, err
}

// DeleteNotificationRoute removes a rule. core.ErrNotFound when no row matched.
func (r *Repo) DeleteNotificationRoute(ctx context.Context, id string) error {
	rows, err := r.q.DeleteNotificationRoute(ctx, orgsqlc.DeleteNotificationRouteParams{OrgID: r.orgID, ID: id})
	if err != nil {
		return err
	}
	if rows == 0 {
		return core.ErrNotFound
	}
	return nil
}

func toDomainRoute(row orgsqlc.NotificationRoute) domain.NotificationRoute {
	return domain.NotificationRoute{
		ID:          row.ID,
		Enabled:     int64ToBool(row.Enabled),
		Kinds:       decodeStringList(row.Kinds),
		MinSeverity: row.MinSeverity,
		TaskGlob:    row.TaskGlob,
		RunnerIDs:   decodeStringList(row.RunnerIds),
		NotifierIDs: decodeStringList(row.NotifierIds),
		CreatedAt:   epochMSToTime(row.CreatedAt),
		UpdatedAt:   epochMSToTime(row.UpdatedAt),
	}
}

// ListNotificationRoutePage reads one page of the org's notification routes in id order,
// after the id after ("" for the first page).
func (r *Repo) ListNotificationRoutePage(ctx context.Context, after string, limit int) ([]domain.NotificationRoute, error) {
	rows, err := r.q.ListNotificationRoutePage(ctx, orgsqlc.ListNotificationRoutePageParams{OrgID: r.orgID, After: after, Limit: int64(limit)})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, toDomainRoute), nil
}

// CountNotificationRoutes counts the org's notification routes, up to limit.
func (r *Repo) CountNotificationRoutes(ctx context.Context, limit int) (int, error) {
	n, err := r.q.CountNotificationRoutes(ctx, orgsqlc.CountNotificationRoutesParams{OrgID: r.orgID, Limit: int64(limit)})
	return int(n), err
}
