package dispatchmgmt

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

type keyIssuer struct{}

func (keyIssuer) PresignGetByKey(_ context.Context, key string, _ time.Duration) (string, error) {
	return "get:" + key, nil
}
func (keyIssuer) PresignPutByKey(_ context.Context, key string, _ time.Duration) (string, error) {
	return "put:" + key, nil
}
func (keyIssuer) ListKeys(context.Context, string) ([]string, error) { return nil, nil }
func (keyIssuer) OpenKey(context.Context, string) (io.ReadCloser, error) {
	return nil, errors.New("not stored")
}

func uploadService(repo *fakeRepo, def domain.LogStorage) *Service {
	now := time.Date(2026, 3, 5, 0, 0, 0, 0, time.UTC)
	return New(Deps{Repo: fakeRepoFor{repo: repo}, URLIssuer: keyIssuer{}, DefaultLogStorage: def, Clock: timex.NewFakeAt(now)})
}

// Chunk targets come in batches from the asked chunk, capped per request and
// overall, only while the run is still streaming.
func TestUploadTargets_Chunks(t *testing.T) {
	prefix := logobject.ChunkPrefix("org1", "e1")
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		exec:   &domain.Execution{ID: "e1", RunnerID: "r1", Status: domain.ExecutionStatusRunning, LogPath: &prefix},
	}
	svc := uploadService(repo, "")
	req := msg.LogUploadRequest{OrgID: "org1", RunnerID: "r1", ExecutionID: "e1", Purpose: msg.UploadLogChunk, FromChunk: 4, Count: 2}
	targets, err := svc.UploadTargets(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 || targets[0].Chunk == nil || *targets[0].Chunk != 4 || targets[1].Key != logobject.ChunkKey("org1", "e1", 5) ||
		targets[0].URL != "put:"+targets[0].Key {
		t.Fatalf("targets = %+v", targets)
	}
	req.FromChunk, req.Count = 0, 0
	if targets, _ := svc.UploadTargets(context.Background(), req); len(targets) != logobject.ChunkURLBatch || targets[0].Chunk == nil || *targets[0].Chunk != 0 {
		t.Fatalf("default batch = %+v", targets)
	}
	req.FromChunk = logobject.MaxChunks - 1
	if targets, _ := svc.UploadTargets(context.Background(), req); len(targets) != 1 {
		t.Fatalf("at the cap = %d targets, want 1", len(targets))
	}

	repo.exec.Status = domain.ExecutionStatusOK
	if _, err := svc.UploadTargets(context.Background(), req); !errors.Is(err, ErrNotStreaming) || uploadRefusalCode(err) != "forbidden" {
		t.Fatalf("finished run: %v", err)
	}
	repo.exec.RunnerID = "r2"
	if _, err := svc.UploadTargets(context.Background(), req); uploadRefusalCode(err) != "not_found" {
		t.Fatalf("other runner's run: %v", err)
	}
}

// A service run is never dispatched, so it has no chunk prefix until its
// first chunk request: in stream mode (by task, org or deployment default)
// that request sets it and gets targets; archive and runner modes, and a
// dispatched run without the prefix, are refused.
func TestUploadTargets_ServiceRunStreams(t *testing.T) {
	instance := 0
	newRepo := func() *fakeRepo {
		return &fakeRepo{
			runner: domain.Runner{ID: "r1", Enabled: true},
			task:   domain.Task{ID: "t1"},
			exec:   &domain.Execution{ID: "e1", RunnerID: "r1", TaskID: "t1", Status: domain.ExecutionStatusRunning, ServiceInstance: &instance},
		}
	}
	req := msg.LogUploadRequest{OrgID: "org1", RunnerID: "r1", ExecutionID: "e1", Purpose: msg.UploadLogChunk}
	for _, tc := range []struct {
		name           string
		def, org, task domain.LogStorage
	}{
		{"deployment default", domain.LogStorageStream, "", ""},
		{"org mode", domain.LogStorageArchive, domain.LogStorageStream, ""},
		{"task mode", domain.LogStorageRunner, domain.LogStorageArchive, domain.LogStorageStream},
	} {
		repo := newRepo()
		repo.org, repo.task.LogStorage = tc.org, tc.task
		targets, err := uploadService(repo, tc.def).UploadTargets(context.Background(), req)
		if err != nil || len(targets) != logobject.ChunkURLBatch {
			t.Errorf("%s: %d targets, %v", tc.name, len(targets), err)
		}
		if repo.exec.LogPath == nil || *repo.exec.LogPath != logobject.ChunkPrefix("org1", "e1") {
			t.Errorf("%s: log_path = %v, want the chunk prefix", tc.name, repo.exec.LogPath)
		}
	}

	for _, mode := range []domain.LogStorage{domain.LogStorageArchive, domain.LogStorageRunner} {
		repo := newRepo()
		if _, err := uploadService(repo, mode).UploadTargets(context.Background(), req); !errors.Is(err, ErrNotStreaming) {
			t.Errorf("%s mode: %v", mode, err)
		}
		if repo.exec.LogPath != nil {
			t.Errorf("%s mode: log_path = %q", mode, *repo.exec.LogPath)
		}
	}
	repo := newRepo()
	repo.exec.ServiceInstance = nil
	if _, err := uploadService(repo, domain.LogStorageStream).UploadTargets(context.Background(), req); !errors.Is(err, ErrNotStreaming) {
		t.Errorf("dispatched run without the prefix: %v", err)
	}
	repo = newRepo()
	repo.exec.Status = domain.ExecutionStatusOK
	if _, err := uploadService(repo, domain.LogStorageStream).UploadTargets(context.Background(), req); !errors.Is(err, ErrNotStreaming) {
		t.Errorf("finished service run: %v", err)
	}
}

// An archive target is a fresh key in the current month, also after the run
// ended, unless the run's log stays on the runner or it ended with its
// archive stored (a new key would be one no row points to).
func TestUploadTargets_Archive(t *testing.T) {
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		task:   domain.Task{ID: "t1"},
		exec:   &domain.Execution{ID: "e1", RunnerID: "r1", TaskID: "t1", Status: domain.ExecutionStatusOK},
	}
	req := msg.LogUploadRequest{OrgID: "org1", RunnerID: "r1", ExecutionID: "e1", Purpose: msg.UploadLogArchive}
	targets, err := uploadService(repo, "").UploadTargets(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].Chunk != nil || targets[0].Key != "org1/2026-03/e1.log.gz" || !strings.HasSuffix(targets[0].URL, targets[0].Key) {
		t.Fatalf("targets = %+v", targets)
	}
	stored := "org1/2026-02/e1.log.gz"
	repo.exec.LogPath = &stored
	if _, err := uploadService(repo, "").UploadTargets(context.Background(), req); !errors.Is(err, ErrLogStored) || uploadRefusalCode(err) != "forbidden" {
		t.Fatalf("finished run with its archive stored: %v", err)
	}
	repo.exec.LogPath = nil

	for _, tc := range []struct {
		name     string
		def, org domain.LogStorage
		task     domain.LogStorage
	}{
		{"deployment default", domain.LogStorageRunner, "", ""},
		{"org mode", domain.LogStorageArchive, domain.LogStorageRunner, ""},
		{"task mode", domain.LogStorageArchive, domain.LogStorageArchive, domain.LogStorageRunner},
	} {
		repo.org, repo.task.LogStorage = tc.org, tc.task
		name, def := tc.name, tc.def
		if _, err := uploadService(repo, def).UploadTargets(context.Background(), req); !errors.Is(err, ErrLogStaysOnRunner) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// blockingRepoFor holds every Open of org "flood" until release closes.
type blockingRepoFor struct {
	fakeRepoFor
	opened  chan struct{}
	release chan struct{}
}

func (b blockingRepoFor) Open(ctx context.Context, orgID string) (Repo, func(), error) {
	if orgID == "flood" {
		b.opened <- struct{}{}
		<-b.release
	}
	return b.fakeRepoFor.Open(ctx, orgID)
}

type replyHandlerOf struct{ h core.ReplyHandler }

func (r *replyHandlerOf) SubscribeReply(_ context.Context, _, _ string, h core.ReplyHandler) error {
	r.h = h
	return nil
}

// One org's flood of upload requests holds at most maxOrgUploadRequests
// database connections; the rest are told to come back, and other orgs are
// still answered.
func TestUploadRequestsCappedPerOrg(t *testing.T) {
	prefix := logobject.ChunkPrefix("calm", "e1")
	repo := &fakeRepo{
		runner: domain.Runner{ID: "r1", Enabled: true},
		exec:   &domain.Execution{ID: "e1", RunnerID: "r1", Status: domain.ExecutionStatusRunning, LogPath: &prefix},
	}
	rf := blockingRepoFor{fakeRepoFor{repo: repo}, make(chan struct{}), make(chan struct{})}
	svc := New(Deps{Repo: rf, URLIssuer: keyIssuer{}, Clock: timex.NewFakeAt(time.Now())})
	bus := &replyHandlerOf{}
	if err := svc.SubscribeUploads(t.Context(), bus, "api", slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	ask := func(org string) msg.LogUploadReply {
		data, _ := wire.Encode(msg.LogUploadRequest{OrgID: org, RunnerID: "r1", ExecutionID: "e1", Purpose: msg.UploadLogChunk, Count: 1})
		out, err := bus.h(core.InboundMessage{Data: data})
		if err != nil {
			t.Fatal(err)
		}
		var reply msg.LogUploadReply
		if err := wire.Decode(out, &reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}
	var wg sync.WaitGroup
	for range maxOrgUploadRequests {
		wg.Go(func() { ask("flood") })
		<-rf.opened
	}
	if r := ask("flood"); r.Code != "busy" {
		t.Errorf("request past the cap: %+v, want busy", r)
	}
	if r := ask("calm"); r.Code != "" || len(r.Targets) != 1 {
		t.Errorf("another org: %+v, want one target", r)
	}
	close(rf.release)
	wg.Wait()
}
