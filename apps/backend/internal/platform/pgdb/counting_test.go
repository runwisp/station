package pgdb

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/platform/metrics"
)

type nopDBTX struct{ CoreDBTX }

func (nopDBTX) ExecContext(context.Context, string, ...any) (sql.Result, error) { return nil, nil }

func TestCountingReportsOrgDBTime(t *testing.T) {
	reg := metrics.New(metrics.ServiceStation)
	got := map[string]int{}
	reg.OrgDBTime = func(org string, _ time.Duration) { got[org]++ }

	_, _ = Counting(nopDBTX{}, DBKindOrg, "o1", reg).ExecContext(context.Background(), "x")
	_, _ = Counting(nopDBTX{}, DBKindPlatform, "", reg).ExecContext(context.Background(), "x")

	if len(got) != 1 || got["o1"] != 1 {
		t.Fatalf("OrgDBTime calls = %v, want one for o1", got)
	}
}
