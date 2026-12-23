package orgrepo

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	"github.com/runwisp/station-backend/internal/domain"
)

// fullTask sets every domain.Task field to a non-zero value derived from v, so
// two variants differ in every field InsertTask and UpdateTask write.
func fullTask(v int) domain.Task {
	n := func(i int) *int { i += v; return &i }
	str := func(s string) string { return s + string(rune('a'+v)) }
	retry := []domain.RetryBackoff{domain.RetryBackoffLinear, domain.RetryBackoffExponential}[v%2]
	restart := []domain.ServiceRestartBackoff{domain.ServiceRestartLinear, domain.ServiceRestartExponential}[v%2]
	logMax := int64(1000 + v)
	sync := str("sync-")
	deleted := time.UnixMilli(int64(5000 + v))
	retention := time.Duration(60+v) * time.Second
	def := str("default-")
	return domain.Task{
		ID:                  "rt",
		RunnerID:            "r1",
		Name:                str("name-"),
		Group:               str("group-"),
		Description:         str("desc-"),
		ComposeService:      str("svc-"),
		DisplayName:         "derived", // read from task_display_name, never written
		Distribution:        []domain.Distribution{domain.DistributionLoadBalanced, domain.DistributionFanOut}[v%2],
		ConcurrencyLimit:    n(1),
		ConcurrencyBehavior: []domain.ConcurrencyBehavior{domain.ConcurrencyBehaviorSkip, domain.ConcurrencyBehaviorTerminate}[v%2],
		MaxQueueSize:        n(2),
		RestartPolicy:       []domain.RestartPolicy{domain.RestartAlways, domain.RestartOnFailure}[v%2],
		RetryDelay:          n(3),
		RetryBackoff:        &retry,
		MaxRetries:          n(4),
		Timeout:             n(5),
		WarnAfter:           n(12),
		Env:                 map[string]string{"K": str("v")},
		Secrets:             map[string]string{"S": str("v1:sealed")},
		TOMLSecretNames:     []string{"T" + str("")},
		GracefulStop:        n(6),
		LogMaxSize:          &logMax,
		LogOnFull:           str("drop-"),
		LogStorage:          []domain.LogStorage{domain.LogStorageStream, domain.LogStorageRunner}[v%2],
		Failures:            []string{str("timeout-")},
		CatchUp:             []domain.MissedRunPolicy{domain.MissedRunAll, domain.MissedRunSkip}[v%2],
		MaxCatchUpRuns:      n(7),
		Jitter:              n(8),
		Kind:                domain.KindService,
		Instances:           n(9),
		Autostart:           true,
		RestartDelay:        n(10),
		RestartBackoff:      &restart,
		BackoffResetAfter:   n(11),
		DesiredState:        []domain.ServiceDesiredState{domain.ServiceDesiredRunning, domain.ServiceDesiredStopped}[v%2],
		OverriddenFields:    []string{str("field-")},
		Priority:            12 + v,
		Script:              json.RawMessage(`"` + str("script-") + `"`),
		ResolvedScript:      json.RawMessage(`"` + str("resolved-") + `"`),
		Sync:                &sync,
		Enabled:             true,
		NoManualTrigger:     true,
		DeletedAt:           &deleted,
		TOMLSnapshot:        json.RawMessage(`{"v":` + string(rune('0'+v)) + `}`),
		InputDefinition:     domain.InputDefinition{"p": {Default: &def}},
		InputValues:         domain.InputValues{"p": str("val-")},
		RetentionRuns:       n(13),
		RetentionInterval:   &retention,
		UpdatedAt:           time.UnixMilli(int64(9000 + v)),
	}
}

// Every task field survives InsertTask and UpdateTask. A new domain.Task
// field fails the completeness check until fullTask sets it, and then fails
// the round trip until both writes and the read carry it.
func TestTaskRoundTripsEveryField(t *testing.T) {
	ft := reflect.TypeFor[domain.Task]()
	for i, a := range []domain.Task{fullTask(0), fullTask(1)} {
		for f := range ft.NumField() {
			if reflect.ValueOf(a).Field(f).IsZero() {
				t.Fatalf("fullTask(%d) leaves %s zero: set it so the round trip covers it", i, ft.Field(f).Name)
			}
		}
	}

	r := openOrgSchemaRepo(t)
	ctx := context.Background()
	dbtest.EnsureTask(t, r.db, "seed", "r1") // creates runner r1

	check := func(op string, got domain.Task, err error, want domain.Task) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", op, err)
		}
		got.DisplayName, want.DisplayName = "", ""
		got.UpdatedAt, want.UpdatedAt = got.UpdatedAt.UTC(), want.UpdatedAt.UTC()
		*got.DeletedAt, *want.DeletedAt = got.DeletedAt.UTC(), want.DeletedAt.UTC()
		for f := range ft.NumField() {
			g, w := reflect.ValueOf(got).Field(f).Interface(), reflect.ValueOf(want).Field(f).Interface()
			if !reflect.DeepEqual(g, w) {
				t.Errorf("%s: %s = %#v, want %#v", op, ft.Field(f).Name, g, w)
			}
		}
	}

	got, err := r.InsertTask(ctx, fullTask(0))
	check("insert", got, err, fullTask(0))
	got, err = r.GetTaskByID(ctx, "rt")
	check("read after insert", got, err, fullTask(0))

	got, err = r.UpdateTask(ctx, fullTask(1))
	check("update", got, err, fullTask(1))
	got, err = r.GetTaskByID(ctx, "rt")
	check("read after update", got, err, fullTask(1))
}
