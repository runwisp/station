package runnermgmt

import (
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

func TestUpdateRunnerEnv(t *testing.T) {
	pub := &capturePublisher{}
	svc := keyed(New(newFakeRepoFor(), pub, nil, nil, nil, nil, timex.System()))
	ctx := context.Background()
	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []map[string]string{{"": "x"}, {"A=B": "x"}, {"A\x00": "x"}} {
		if _, err := svc.UpdateRunner(ctx, "org-1", "r", UpdateRunnerInput{Env: &bad}); !errors.Is(err, ErrInvalidEnv) {
			t.Errorf("env %q: err = %v, want ErrInvalidEnv", bad, err)
		}
	}

	env := map[string]string{"DOMAIN": "a.example"}
	got, err := svc.UpdateRunner(ctx, "org-1", "r", UpdateRunnerInput{Env: &env})
	if err != nil || !maps.Equal(got.Env, env) {
		t.Fatalf("env = %v, err = %v", got.Env, err)
	}
	changed := msg.TopicRunnerEnvChanged("org-1", "r")
	if len(pub.topics) != 1 || pub.topics[0] != changed {
		t.Fatalf("published %v, want one %s", pub.topics, changed)
	}
	// The same env again changes nothing, so nothing is re-applied.
	if _, err := svc.UpdateRunner(ctx, "org-1", "r", UpdateRunnerInput{Env: &env}); err != nil || len(pub.topics) != 1 {
		t.Fatalf("unchanged env published %v (err %v)", pub.topics, err)
	}
	none := map[string]string{}
	if got, err := svc.UpdateRunner(ctx, "org-1", "r", UpdateRunnerInput{Env: &none}); err != nil || got.Env != nil || len(pub.topics) != 2 {
		t.Fatalf("clearing: env = %v, published %v, err = %v", got.Env, pub.topics, err)
	}
}
