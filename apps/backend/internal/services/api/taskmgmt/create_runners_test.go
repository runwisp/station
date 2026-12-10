package taskmgmt

import (
	"context"
	"errors"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
)

func TestCreateTaskOnSeveralRunners(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "web-1")
	seedRunner(t, repo, "org-1", "web-2")
	out, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"web-1", "web-2"}, Name: "backup", Kind: domain.KindTask, Script: testScript,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].Task.RunnerID != "web-1" || out[1].Task.RunnerID != "web-2" || out[0].Task.ID == out[1].Task.ID {
		t.Fatalf("copies = %+v", out)
	}
}

// A runner that refuses fails the whole create, naming the runner (the
// transaction rolls back every copy).
func TestCreateTaskNamesTheRunnerThatRefuses(t *testing.T) {
	svc, repo, _ := newService()
	seedRunner(t, repo, "org-1", "web-1")
	_, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"web-1", "gone"}, Name: "backup", Kind: domain.KindTask, Script: testScript,
	})
	var re *RunnerError
	if !errors.As(err, &re) || re.RunnerID != "gone" || !errors.Is(err, ErrUnknownRunner) {
		t.Fatalf("err = %v, want a RunnerError for gone wrapping ErrUnknownRunner", err)
	}
	if _, err := svc.CreateTask(context.Background(), "org-1", CreateTaskInput{
		RunnerIDs: []string{"web-1", "web-1"}, Name: "x", Kind: domain.KindTask, Script: testScript,
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate runner: err = %v, want ErrInvalid", err)
	}
}
