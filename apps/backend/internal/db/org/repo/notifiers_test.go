package orgrepo

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// TestRecordNotifierDelivery: a success and a failure land in their own
// columns, so the latest of each stays visible.
func TestRecordNotifierDelivery(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	if _, err := r.InsertNotifier(ctx, domain.Notifier{ID: "n1", Type: domain.NotifierWebhook}); err != nil {
		t.Fatal(err)
	}
	ok := time.UnixMilli(1_700_000_000_000).UTC()
	failed := ok.Add(time.Minute)
	if err := r.RecordNotifierDelivery(ctx, "n1", ok, nil); err != nil {
		t.Fatal(err)
	}
	if err := r.RecordNotifierDelivery(ctx, "n1", failed, errors.New("503 from hook")); err != nil {
		t.Fatal(err)
	}
	n, err := r.GetNotifierByID(ctx, "n1")
	if err != nil {
		t.Fatal(err)
	}
	if n.LastOKAt == nil || !n.LastOKAt.Equal(ok) || n.LastErrorAt == nil || !n.LastErrorAt.Equal(failed) || n.LastError != "503 from hook" {
		t.Fatalf("status = ok %v, err %v %q", n.LastOKAt, n.LastErrorAt, n.LastError)
	}
}
