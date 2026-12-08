package orgrepo

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

func TestInsertRunnerConnectionPrunesClosedRowsPastFifty(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	if _, err := r.db.ExecContext(ctx, `INSERT INTO runners (org_id, id, updated_at) VALUES ($1, 'r1', 0)`, dbtest.OrgID); err != nil {
		t.Fatal(err)
	}
	base := time.UnixMilli(1_700_000_000_000)
	// The oldest row stays open; the other 59 close right after connecting.
	for i := range 60 {
		conn := domain.RunnerConnection{ID: fmt.Sprintf("c%02d", i), RunnerID: "r1", ConnectedAt: base.Add(time.Duration(i) * time.Minute)}
		conn.LastHeartbeat = conn.ConnectedAt
		if err := r.InsertRunnerConnection(ctx, conn, nil); err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			if err := r.MarkRunnerConnectionDisconnected(ctx, conn.ID, conn.ConnectedAt.Add(time.Second), ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM runner_connections`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	// The last insert pruned against 49 closed rows plus itself (still open):
	// the newest 50 survive, and so does the old open row.
	if total != 51 {
		t.Fatalf("rows = %d, want 51 (newest 50 + the open c00)", total)
	}
	var open int
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM runner_connections WHERE id = 'c00'`).Scan(&open); err != nil || open != 1 {
		t.Fatalf("open row c00 pruned (count %d, err %v)", open, err)
	}
}

func TestInsertNotificationDropsRowsPastRetention(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	now := time.UnixMilli(1_700_000_000_000)
	insert := func(id string, at time.Time) {
		t.Helper()
		if _, err := r.InsertNotification(ctx, domain.Notification{
			ID: id, Fingerprint: id, Kind: "k", Severity: "info", Title: id, CreatedAt: at, LastOccurredAt: at,
		}); err != nil {
			t.Fatal(err)
		}
	}
	insert("old", now.Add(-NotificationRetention-time.Hour))
	insert("recent", now.Add(-time.Hour))
	insert("new", now)
	rows, err := r.ListNotifications(ctx, "u", nil, domain.NotificationFilter{}, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2 (old one purged)", len(rows))
	}
	for _, n := range rows {
		if n.ID == "old" {
			t.Fatal("notification past retention survived")
		}
	}
}
