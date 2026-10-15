package orgrepo

import (
	"context"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// CorrectLostExecution replaces only the station's guesses
// (crashed/connection-lost, stopped/abandoned), once.
func TestCorrectLostExecution(t *testing.T) {
	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	for id, row := range map[string][2]string{
		"lost":      {"crashed", "connection-lost"},
		"abandoned": {"stopped", "abandoned"},
		"timeout":   {"timeout", "timeout"},
		"failed":    {"err", ""},
	} {
		cols := map[string]any{"id": id, "status": row[0], "finished_at": int64(10)}
		if row[1] != "" {
			cols["end_reason"] = row[1]
		}
		dbtest.InsertExecution(t, r.db, cols)
	}
	now := time.UnixMilli(1_000)
	zero := 0
	for id, want := range map[string]int64{"lost": 1, "abandoned": 1, "timeout": 0, "failed": 0} {
		rows, err := r.CorrectLostExecution(ctx, id, domain.ExecutionStatusOK, &now, &zero, nil, nil, nil, domain.TerminalReport{}, now)
		if err != nil || rows != want {
			t.Errorf("%s: rows=%d err=%v, want %d", id, rows, err, want)
		}
	}
	if rows, _ := r.CorrectLostExecution(ctx, "lost", domain.ExecutionStatusErr, &now, nil, nil, nil, nil, domain.TerminalReport{}, now); rows != 0 {
		t.Error("a corrected row took a second correction")
	}
	e, err := r.GetExecutionByID(ctx, "lost")
	if err != nil {
		t.Fatal(err)
	}
	if e.Status != domain.ExecutionStatusOK || e.EndReason != nil || e.ExitCode == nil || *e.ExitCode != 0 {
		t.Errorf("corrected row = %s/%v exit %v, want ok, no end reason, exit 0", e.Status, e.EndReason, e.ExitCode)
	}
}
