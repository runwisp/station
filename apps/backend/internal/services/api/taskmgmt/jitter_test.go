package taskmgmt

import (
	"context"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/testutil/orgfake"
)

// Lowering or removing a task's jitter pulls in the fire it had pushed out.
func TestShortenJitter(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 30, 0, 0, time.UTC)
	const hour, minute = 3_600_000, 60_000
	for name, tc := range map[string]struct {
		cron     string
		old, new int
		next     time.Time
		want     time.Time
		moved    bool
	}{
		"removed, tick passed: due now":   {"0 12 * * *", 2 * hour, 0, now.Add(time.Hour), now, true},
		"removed, tick ahead: the tick":   {"0 13 * * *", 2 * hour, 0, now.Add(time.Hour), now.Add(30 * time.Minute), true},
		"lowered: the tick's new limit":   {"0 13 * * *", 2 * hour, 5 * minute, now.Add(time.Hour), now.Add(35 * time.Minute), true},
		"already inside the new limit":    {"0 13 * * *", 2 * hour, hour, now.Add(time.Hour), now.Add(time.Hour), false},
		"raised: the next fire is kept":   {"0 13 * * *", minute, hour, now.Add(31 * time.Minute), now.Add(31 * time.Minute), false},
		"next run with no tick before it": {"0 3 * * *", minute, 0, now.Add(time.Hour), now.Add(time.Hour), false},
		"a schedule ticking every second": {"* * * * * *", hour, 0, now.Add(time.Hour + 300*time.Millisecond), now.Add(time.Hour), true},
	} {
		t.Run(name, func(t *testing.T) {
			repo := &fakeRepo{orgfake.NewTaskRepo()}
			next := tc.next
			repo.Schedules["t1"] = map[string]domain.Schedule{"s1": {ID: "s1", TaskID: "t1", Cron: tc.cron, Timezone: "UTC", Enabled: true, NextRunAt: &next}}
			moved, err := shortenJitter(context.Background(), repo, domain.Task{ID: "t1", Jitter: &tc.old}, domain.Task{ID: "t1", Jitter: &tc.new}, now)
			got := repo.Schedules["t1"]["s1"].NextRunAt
			if err != nil || moved != tc.moved || !got.Equal(tc.want) {
				t.Fatalf("moved = %v, next = %v, %v; want %v, %v", moved, got, err, tc.moved, tc.want)
			}
		})
	}
}
