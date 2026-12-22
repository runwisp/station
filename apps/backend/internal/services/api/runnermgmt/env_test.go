package runnermgmt

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

func TestUpdateRunnerEnv(t *testing.T) {
	pub := &pubrec.Publisher{}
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
	if len(pub.Events()) != 1 || pub.Events()[0].Topic != changed {
		t.Fatalf("published %v, want one %s", pub.Events(), changed)
	}
	// The same env again changes nothing, so nothing is re-applied.
	if _, err := svc.UpdateRunner(ctx, "org-1", "r", UpdateRunnerInput{Env: &env}); err != nil || len(pub.Events()) != 1 {
		t.Fatalf("unchanged env published %v (err %v)", pub.Events(), err)
	}
	none := map[string]string{}
	if got, err := svc.UpdateRunner(ctx, "org-1", "r", UpdateRunnerInput{Env: &none}); err != nil || got.Env != nil || len(pub.Events()) != 2 {
		t.Fatalf("clearing: env = %v, published %v, err = %v", got.Env, pub.Events(), err)
	}
}

// Runner secrets are sealed, re-apply the runner's services and can't share
// a name with one of its variables.
func TestUpdateRunnerSecrets(t *testing.T) {
	pub := &pubrec.Publisher{}
	svc := keyed(New(newFakeRepoFor(), pub, nil, nil, nil, nil, timex.System()))
	ctx := context.Background()
	if _, err := svc.CreateRunner(ctx, "org-1", CreateRunnerInput{ID: "r"}); err != nil {
		t.Fatal(err)
	}
	v := "hunter2"
	patch := map[string]*domain.SecretInput{"TOKEN": {Value: &v}}
	if _, err := svc.UpdateRunner(ctx, "org-1", "r", UpdateRunnerInput{Secrets: patch}); !errors.Is(err, domain.ErrNoSecretBox) {
		t.Fatalf("without a box: err = %v", err)
	}
	box, _ := secretbox.New(bytes.Repeat([]byte{5}, 32))
	svc.SetSecrets(box)
	got, err := svc.UpdateRunner(ctx, "org-1", "r", UpdateRunnerInput{Secrets: patch})
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := box.Open(got.Secrets["TOKEN"]); err != nil || plain != v {
		t.Fatalf("TOKEN opens to %q (%v)", plain, err)
	}
	if len(pub.Events()) != 1 || pub.Events()[0].Topic != msg.TopicRunnerEnvChanged("org-1", "r") {
		t.Fatalf("published %v, want an env change", pub.Events())
	}
	clash := map[string]string{"TOKEN": "x"}
	if _, err := svc.UpdateRunner(ctx, "org-1", "r", UpdateRunnerInput{Env: &clash}); !errors.Is(err, ErrInvalidEnv) {
		t.Fatalf("variable named like a secret: err = %v", err)
	}
}
