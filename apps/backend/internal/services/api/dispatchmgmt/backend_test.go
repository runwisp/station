package dispatchmgmt

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

type fakeLive []domain.RunnerConnection

func (f fakeLive) ListForOrg(context.Context, string, string) ([]domain.RunnerConnection, error) {
	return f, nil
}

func daemon(container bool) domain.RunnerConnection {
	return domain.RunnerConnection{Features: map[string]domain.BackendCapability{
		"exec.container": {Available: container, Reason: new("docker backend unavailable")},
	}}
}

// A run no live daemon of its runner can run is refused before it is queued;
// one daemon able to, or none connected, lets it through.
func TestDispatch_RefusesWhatNoLiveDaemonCanRun(t *testing.T) {
	for name, tc := range map[string]struct {
		live   fakeLive
		refuse bool
	}{
		"lacks it":      {fakeLive{daemon(false)}, true},
		"one can":       {fakeLive{daemon(false), daemon(true)}, false},
		"offline":       {nil, false},
		"older version": {fakeLive{{}}, true},
	} {
		t.Run(name, func(t *testing.T) {
			repo := &fakeRepo{
				runner: domain.Runner{ID: "r1", Enabled: true},
				task:   domain.Task{ID: "task1", RunnerID: "r1", Script: json.RawMessage(`{"type":"container","script":"x","baseImage":"alpine"}`)},
			}
			pub := &countingPublisher{}
			svc := New(Deps{
				Repo:      fakeRepoFor{repo: repo},
				Publisher: pub,
				Clock:     timex.NewFakeAt(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
				Live:      tc.live,
			})
			_, err := svc.Dispatch(context.Background(), DispatchInput{OrgID: "org1", RunnerID: "r1", TaskID: "task1"})
			if !tc.refuse {
				if err != nil || pub.enqueues != 1 {
					t.Fatalf("err = %v enqueues = %d, want one enqueue", err, pub.enqueues)
				}
				return
			}
			if !errors.Is(err, ErrRunnerCantRun) || !strings.Contains(err.Error(), "runner r1 can't run container scripts") || pub.enqueues != 0 {
				t.Fatalf("err = %v enqueues = %d, want ErrRunnerCantRun and none", err, pub.enqueues)
			}
		})
	}
}
