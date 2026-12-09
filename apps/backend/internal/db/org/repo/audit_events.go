package orgrepo

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/platform/ptr"

	orgsqlc "github.com/runwisp/station-backend/internal/db/org/sqlc"
	"github.com/runwisp/station-backend/internal/domain"
)

// InsertAuditEvent stores one audit event, then deletes the org's events
// older than purgeBefore (zero: keep everything). The purge is best-effort: a
// failed one is retried by the next event.
func (r *Repo) InsertAuditEvent(ctx context.Context, e domain.AuditEvent, purgeBefore time.Time) error {
	details := json.RawMessage("{}")
	if len(e.Details) > 0 {
		b, err := json.Marshal(e.Details)
		if err != nil {
			return fmt.Errorf("encode audit details: %w", err)
		}
		details = b
	}
	var actor *string
	if e.ActorUserID != "" {
		actor = &e.ActorUserID
	}
	if err := r.q.InsertAuditEvent(ctx, orgsqlc.InsertAuditEventParams{
		OrgID:       r.orgID,
		ID:          e.ID,
		At:          timeToEpochMS(e.At),
		ActorUserID: actor,
		ActorKind:   string(e.ActorKind),
		Action:      e.Action,
		TargetKind:  e.TargetKind,
		TargetID:    e.TargetID,
		TargetName:  e.TargetName,
		Details:     details,
		ActorIp:     ptr.NilIfZero(e.ActorIP),
	}); err != nil {
		return err
	}
	if !purgeBefore.IsZero() {
		_ = r.q.DeleteAuditEventsBefore(ctx, orgsqlc.DeleteAuditEventsBeforeParams{OrgID: r.orgID, At: timeToEpochMS(purgeBefore)})
	}
	return nil
}

// ListAuditEvents returns one page of the org's audit events, newest first.
func (r *Repo) ListAuditEvents(ctx context.Context, f domain.AuditEventFilter) ([]domain.AuditEvent, error) {
	rows, err := r.q.ListAuditEvents(ctx, orgsqlc.ListAuditEventsParams{
		OrgID:         r.orgID,
		Before:        f.Before,
		ActorUserID:   f.ActorUserID,
		ActionPrefix:  f.ActionPrefix,
		TargetKind:    f.TargetKind,
		TargetIdsJson: idsJSON(f.TargetIDs),
		Limit:         int64(f.Limit),
	})
	if err != nil {
		return nil, err
	}
	return mapRows(rows, toDomainAuditEvent)
}

func toDomainAuditEvent(row orgsqlc.AuditEvent) (domain.AuditEvent, error) {
	e := domain.AuditEvent{
		ID:        row.ID,
		At:        epochMSToTime(row.At),
		ActorKind: domain.AuditActorKind(row.ActorKind),
		ActorIP:   ptr.Deref(row.ActorIp),
		AuditEntry: domain.AuditEntry{
			Action:     row.Action,
			TargetKind: row.TargetKind,
			TargetID:   row.TargetID,
			TargetName: row.TargetName,
		},
	}
	if row.ActorUserID != nil {
		e.ActorUserID = *row.ActorUserID
	}
	if err := json.Unmarshal(row.Details, &e.Details); err != nil {
		return domain.AuditEvent{}, fmt.Errorf("decode audit details: %w", err)
	}
	return e, nil
}
