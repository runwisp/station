package runshandlers_test

import (
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	runshandlers "github.com/runwisp/station-backend/internal/services/api/handlers/runs"
)

// A pending row carries the offline-backoff dispatchAttempts, the next
// scheduled attempt, and the resolved runnerOnline flag: exactly the three
// inputs the dashboard's "why is this pending" banner reads.
func TestToExecutionDTO_PendingSurfacesOfflineWaitState(t *testing.T) {
	next := time.UnixMilli(1_700_000_060_000)
	online := false
	e := domain.Execution{
		ID:               "e1",
		TaskID:           "t1",
		RunnerID:         "r1",
		Status:           domain.ExecutionStatusPending,
		TriggeredBy:      domain.TriggerCodeSchedule,
		DispatchAttempts: 3,
		AckAttempts:      0,
		DispatchAfter:    &next,
	}

	dto := runshandlers.ToRunDTO(e, &online)

	if dto.DispatchAttempts != 3 {
		t.Fatalf("DispatchAttempts = %d, want 3 (offline-backoff count)", dto.DispatchAttempts)
	}
	if dto.RunnerOnline == nil || *dto.RunnerOnline != false {
		t.Fatalf("RunnerOnline = %v, want pointer to false (runner offline)", dto.RunnerOnline)
	}
	if dto.NextDispatchAt == nil || !dto.NextDispatchAt.Equal(next) {
		t.Fatalf("NextDispatchAt = %v, want %v", dto.NextDispatchAt, next)
	}
}

// A pending row whose runner is live drops the runnerOnline=true flag so the
// banner shows "queued, waiting for a free slot" rather than "runner offline".
func TestToExecutionDTO_PendingRunnerOnlineDistinguishesQueued(t *testing.T) {
	online := true
	e := domain.Execution{
		ID:          "e2",
		Status:      domain.ExecutionStatusPending,
		TriggeredBy: domain.TriggerCodeManual,
	}

	dto := runshandlers.ToRunDTO(e, &online)

	if dto.RunnerOnline == nil || *dto.RunnerOnline != true {
		t.Fatalf("RunnerOnline = %v, want pointer to true (runner live, queued)", dto.RunnerOnline)
	}
}

// A dispatched row exposes ackAttempts (ack-timeout re-dispatches) and never
// leaks the pending-only fields, which would mislead the banner.
func TestToExecutionDTO_DispatchedSurfacesAckAttemptsNotPendingFields(t *testing.T) {
	next := time.UnixMilli(1_700_000_060_000)
	online := true
	e := domain.Execution{
		ID:               "e3",
		Status:           domain.ExecutionStatusDispatched,
		TriggeredBy:      domain.TriggerCodeSchedule,
		DispatchAttempts: 2,
		AckAttempts:      2,
		// Even with these set on the row, a dispatched DTO must not echo them.
		DispatchAfter: &next,
	}

	// runnerOnline is non-nil from the caller, but the DTO must ignore it for a
	// non-pending row.
	dto := runshandlers.ToRunDTO(e, &online)

	if dto.AckAttempts != 2 {
		t.Fatalf("AckAttempts = %d, want 2 (ack-timeout re-dispatches)", dto.AckAttempts)
	}
	if dto.RunnerOnline != nil {
		t.Fatalf("RunnerOnline = %v, want nil for a dispatched row", dto.RunnerOnline)
	}
	if dto.NextDispatchAt != nil {
		t.Fatalf("NextDispatchAt = %v, want nil for a dispatched row", dto.NextDispatchAt)
	}
}

// hasStoredLog is true only when there is a log to fetch: a rejected
// streamed run keeps the chunk prefix it was dispatched with but never
// uploaded a chunk.
func TestToRunDTO_HasStoredLog(t *testing.T) {
	started := time.UnixMilli(1_700_000_000_000)
	for name, tc := range map[string]struct {
		e    domain.Execution
		want bool
	}{
		"archive":         {domain.Execution{Status: domain.ExecutionStatusOK, LogPath: new("o/2026-01/e.log.gz"), StartedAt: &started}, true},
		"streamed":        {domain.Execution{Status: domain.ExecutionStatusCrashed, LogPath: new("o/chunks/e/"), StartedAt: &started}, true},
		"rejected stream": {domain.Execution{Status: domain.ExecutionStatusErr, LogPath: new("o/chunks/e/")}, false},
		"no log":          {domain.Execution{Status: domain.ExecutionStatusErr, StartedAt: &started}, false},
		"running":         {domain.Execution{Status: domain.ExecutionStatusRunning, LogPath: new("o/chunks/e/"), StartedAt: &started}, false},
	} {
		if got := runshandlers.ToRunDTO(tc.e, nil).HasStoredLog; got != tc.want {
			t.Errorf("%s: hasStoredLog = %v, want %v", name, got, tc.want)
		}
	}
}

// A bare date is a UTC day; the dashboard sends the viewer's day as instants.
func TestBuildRunFilter_Dates(t *testing.T) {
	for _, c := range []struct{ from, to, wantFrom, wantTo string }{
		{"2026-12-24", "2026-12-24", "2026-12-24T00:00:00Z", "2026-12-24T23:59:59.999Z"},
		{"2026-12-23T23:00:00.000Z", "2026-12-24T23:59:59.999+01:00", "2026-12-23T23:00:00Z", "2026-12-24T22:59:59.999Z"},
	} {
		f, err := runshandlers.BuildRunFilter(runshandlers.RunListParams{DateFrom: c.from, DateTo: c.to}, false)
		if err != nil {
			t.Fatal(err)
		}
		from := time.UnixMilli(f.FromMS).UTC().Format(time.RFC3339Nano)
		to := time.UnixMilli(f.ToMS).UTC().Format(time.RFC3339Nano)
		if from != c.wantFrom || to != c.wantTo {
			t.Errorf("%s..%s = %s..%s, want %s..%s", c.from, c.to, from, to, c.wantFrom, c.wantTo)
		}
	}
	if f, _ := runshandlers.BuildRunFilter(runshandlers.RunListParams{DateFrom: "nope"}, false); f.FromMS != 0 {
		t.Errorf("unparseable date filters: %d", f.FromMS)
	}
}
