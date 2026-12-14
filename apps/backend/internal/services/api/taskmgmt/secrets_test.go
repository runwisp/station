package taskmgmt

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
)

func secretVal(v string) *domain.SecretInput { return &domain.SecretInput{Value: &v} }

// Secrets are sealed on create, survive a rename by copyFrom and a duplicate
// by copySecretsFrom without the value travelling, and can't share a name
// with a plain variable.
func TestTaskSecrets(t *testing.T) {
	svc, repo, _ := newService()
	ctx := context.Background()
	for _, r := range []string{"a", "b"} {
		seedRunner(t, repo, "org-1", r)
	}
	in := CreateTaskInput{RunnerIDs: []string{"a", "b"}, Name: "t", Kind: domain.KindTask, Script: testScript,
		Secrets: map[string]*domain.SecretInput{"TOKEN": secretVal("hunter2")}}
	if _, err := svc.CreateTask(ctx, "org-1", in); !errors.Is(err, ErrInvalid) || !errors.Is(err, domain.ErrNoSecretBox) {
		t.Fatalf("create without a box: err = %v, want ErrNoSecretBox", err)
	}
	box, err := secretbox.New(bytes.Repeat([]byte{3}, 32))
	if err != nil {
		t.Fatal(err)
	}
	svc.SetSecrets(box)
	open := func(task domain.Task, name string) string {
		t.Helper()
		v, err := box.Open(task.Secrets[name])
		if err != nil {
			t.Fatalf("open %s: %v", name, err)
		}
		return v
	}

	out, err := svc.CreateTask(ctx, "org-1", in)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range out {
		if open(c.Task, "TOKEN") != "hunter2" {
			t.Fatalf("copy on %s: TOKEN didn't seal hunter2", c.Task.RunnerID)
		}
	}
	if d := Differs(out); slices.Contains(d, overrideEnv) {
		t.Fatalf("copies with the same secrets differ in env: %v", d)
	}

	id := out[0].Task.ID
	upd, err := svc.UpdateTask(ctx, "org-1", id, UpdateTaskInput{Secrets: map[string]*domain.SecretInput{
		"API_TOKEN": {CopyFrom: "TOKEN"}, "TOKEN": nil,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := upd.Task.Secrets["TOKEN"]; ok || open(upd.Task, "API_TOKEN") != "hunter2" {
		t.Fatalf("rename: secrets = %v", upd.Task.Secrets)
	}
	clash := map[string]string{"API_TOKEN": "plain"}
	if _, err := svc.UpdateTask(ctx, "org-1", id, UpdateTaskInput{Env: &clash}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("plain variable named like a secret: err = %v, want ErrInvalid", err)
	}
	if out, err := svc.UpdateTask(ctx, "org-1", id, UpdateTaskInput{Secrets: map[string]*domain.SecretInput{
		"X": {CopyFrom: "NOPE"}, "GONE": nil,
	}}); err != nil || len(out.Task.Secrets) != 1 {
		t.Fatalf("copy from and removal of missing secrets: secrets %v, err %v", out.Task.Secrets, err)
	}

	dup, err := svc.CreateTask(ctx, "org-1", CreateTaskInput{RunnerIDs: []string{"b"}, Name: "t2", Kind: domain.KindTask,
		Script: testScript, CopySecretsFrom: id, Secrets: map[string]*domain.SecretInput{"EXTRA": secretVal("x")}})
	if err != nil {
		t.Fatal(err)
	}
	if open(dup[0].Task, "API_TOKEN") != "hunter2" || open(dup[0].Task, "EXTRA") != "x" {
		t.Fatalf("duplicate: secrets = %v", dup[0].Task.Secrets)
	}
}

// A secret on a runwisp.toml task pins env, and the env's TOML value stays a
// plain map.
func TestTOMLTaskSecretPinsEnv(t *testing.T) {
	svc, repo, _ := newService()
	ctx := context.Background()
	seedRunner(t, repo, "org-1", "a")
	box, _ := secretbox.New(bytes.Repeat([]byte{3}, 32))
	svc.SetSecrets(box)
	task := syncOne(t, svc, "org-1", "a", "v1", SyncTaskInput{Name: "backup", Env: map[string]string{"A": "1"}, SecretNames: []string{"DB"}})
	out, err := svc.UpdateTask(ctx, "org-1", task.ID, UpdateTaskInput{Secrets: map[string]*domain.SecretInput{"S": secretVal("v")}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(out.Task.OverriddenFields, overrideEnv) {
		t.Fatalf("overridden = %v, want env", out.Task.OverriddenFields)
	}
	if v, ok := TOMLValues(out.Task)[overrideEnv].(map[string]string); !ok || v["A"] != "1" {
		t.Fatalf("toml env = %#v", TOMLValues(out.Task)[overrideEnv])
	}
	if !slices.Equal(out.Task.TOMLSecretNames, []string{"DB"}) {
		t.Fatalf("toml secret names = %v", out.Task.TOMLSecretNames)
	}
}
