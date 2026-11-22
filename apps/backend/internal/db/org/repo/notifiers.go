package orgrepo

import (
	"context"
	"encoding/json"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// notifier config is a NOT-NULL TEXT column holding a JSON object of
// non-secret string fields. Empty/invalid decodes to an empty map.
func decodeConfigMap(s string) map[string]string {
	if s == "" || s == "{}" {
		return map[string]string{}
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(s), &m); err != nil || m == nil {
		return map[string]string{}
	}
	return m
}

func encodeConfigMap(m map[string]string) string {
	if len(m) == 0 {
		return "{}"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// InsertNotifier writes a new notifier row. The caller (notifymgmt) has
// already sealed Secrets into SecretEnc; the repo stores it verbatim.
func (r *Repo) InsertNotifier(ctx context.Context, n domain.Notifier) (domain.Notifier, error) {
	row, err := r.q.InsertNotifier(ctx, orgsqlc.InsertNotifierParams{
		OrgID:       r.orgID,
		ID:          n.ID,
		Type:        string(n.Type),
		Enabled:     boolToInt64(n.Enabled),
		DisplayName: n.DisplayName,
		Config:      encodeConfigMap(n.Config),
		SecretEnc:   n.SecretEnc,
		CreatedAt:   timeToEpochMS(n.CreatedAt),
		UpdatedAt:   timeToEpochMS(n.UpdatedAt),
	})
	if err != nil {
		return domain.Notifier{}, mapConflict(err)
	}
	return toDomainNotifier(row), nil
}

// UpdateNotifier overwrites an existing notifier. Returns core.ErrNotFound
// when no row matched the id.
func (r *Repo) UpdateNotifier(ctx context.Context, n domain.Notifier) (domain.Notifier, error) {
	row, err := r.q.UpdateNotifier(ctx, orgsqlc.UpdateNotifierParams{
		OrgID:       r.orgID,
		Type:        string(n.Type),
		Enabled:     boolToInt64(n.Enabled),
		DisplayName: n.DisplayName,
		Config:      encodeConfigMap(n.Config),
		SecretEnc:   n.SecretEnc,
		UpdatedAt:   timeToEpochMS(n.UpdatedAt),
		ID:          n.ID,
	})
	if err != nil {
		return domain.Notifier{}, mapNotFound(err)
	}
	return toDomainNotifier(row), nil
}

// GetNotifierByID fetches one notifier. core.ErrNotFound when absent.
func (r *Repo) GetNotifierByID(ctx context.Context, id string) (domain.Notifier, error) {
	row, err := r.q.GetNotifierByID(ctx, orgsqlc.GetNotifierByIDParams{OrgID: r.orgID, ID: id})
	if err != nil {
		return domain.Notifier{}, mapNotFound(err)
	}
	return toDomainNotifier(row), nil
}

// ListNotifiers returns all notifiers ordered by id.
func (r *Repo) ListNotifiers(ctx context.Context) ([]domain.Notifier, error) {
	rows, err := r.q.ListNotifiers(ctx, r.orgID)
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, toDomainNotifier), nil
}

// DeleteNotifier removes a notifier. core.ErrNotFound when no row matched.
func (r *Repo) DeleteNotifier(ctx context.Context, id string) error {
	rows, err := r.q.DeleteNotifier(ctx, orgsqlc.DeleteNotifierParams{OrgID: r.orgID, ID: id})
	if err != nil {
		return err
	}
	if rows == 0 {
		return core.ErrNotFound
	}
	return nil
}

func toDomainNotifier(row orgsqlc.Notifier) domain.Notifier {
	return domain.Notifier{
		ID:          row.ID,
		Type:        domain.NotifierType(row.Type),
		Enabled:     int64ToBool(row.Enabled),
		DisplayName: row.DisplayName,
		Config:      decodeConfigMap(row.Config),
		SecretEnc:   row.SecretEnc,
		CreatedAt:   epochMSToTime(row.CreatedAt),
		UpdatedAt:   epochMSToTime(row.UpdatedAt),
		LastOKAt:    nullableEpochMS(row.LastOkAt),
		LastErrorAt: nullableEpochMS(row.LastErrorAt),
		LastError:   row.LastError,
	}
}

// RecordNotifierDelivery stores the outcome of a delivery through notifier
// id: a nil deliveryErr marks a success, anything else a failure.
func (r *Repo) RecordNotifierDelivery(ctx context.Context, id string, at time.Time, deliveryErr error) error {
	ms := timeToEpochMS(at)
	if deliveryErr == nil {
		return r.q.RecordNotifierDelivered(ctx, orgsqlc.RecordNotifierDeliveredParams{OrgID: r.orgID, ID: id, LastOkAt: &ms})
	}
	return r.q.RecordNotifierFailed(ctx, orgsqlc.RecordNotifierFailedParams{
		OrgID: r.orgID, ID: id, LastErrorAt: &ms, LastError: deliveryErr.Error(),
	})
}

// ListNotifierPage reads one page of the org's notifiers in id order,
// after the id after ("" for the first page).
func (r *Repo) ListNotifierPage(ctx context.Context, after string, limit int) ([]domain.Notifier, error) {
	rows, err := r.q.ListNotifierPage(ctx, orgsqlc.ListNotifierPageParams{OrgID: r.orgID, After: after, Limit: int64(limit)})
	if err != nil {
		return nil, err
	}
	return mapRowsOK(rows, toDomainNotifier), nil
}

// CountNotifiers counts the org's notifiers, up to limit.
func (r *Repo) CountNotifiers(ctx context.Context, limit int) (int, error) {
	n, err := r.q.CountNotifiers(ctx, orgsqlc.CountNotifiersParams{OrgID: r.orgID, Limit: int64(limit)})
	return int(n), err
}
