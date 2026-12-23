package dispatchmgmt

// uploads.go serves log uploads: signing the targets a runner uploads a
// log's archive and its streamed chunks (domain.LogStorageStream) to, and
// listing the stored parts of a log back for the dashboard.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/logobject"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
)

// Upload refusals, by the protocol error code the runner gets.
var (
	// ErrNotStreaming refuses chunk targets for an execution that isn't a
	// running streamed run.
	ErrNotStreaming = errors.New("dispatchmgmt: execution is not streaming its log")
	// ErrLogStaysOnRunner refuses an archive for a run whose log storage mode
	// keeps logs on the runner.
	ErrLogStaysOnRunner = errors.New("dispatchmgmt: this run's log stays on the runner")
	// ErrLogStored refuses an archive for a finished run whose archive is
	// already recorded: each fresh target is a new key (the month moves on)
	// that no row would ever point to, so retention would never delete it.
	ErrLogStored = errors.New("dispatchmgmt: this run's log archive is already stored")
)

// UploadTargets signs the upload targets of req's purpose. An archive gets one
// target (a fresh key in the current month), any time after dispatch unless
// the run's log stays on the runner or it finished with its archive stored. Chunks get targets from req.FromChunk on,
// at most req.Count (logobject.ChunkURLBatch when absent or more), never past
// logobject.MaxChunks (the runner asks again once a batch runs out, and an
// empty list past the cap stops its streaming), and only while the run is active and still streaming (log_path holds its
// chunk prefix; a service run in stream mode gets it on its first request).
// Only the runner the execution was dispatched to gets them.
func (s *Service) UploadTargets(ctx context.Context, req msg.LogUploadRequest) ([]msg.LogUploadTarget, error) {
	if s.urlIssuer == nil {
		return nil, ErrLogStaysOnRunner
	}
	var exec domain.Execution
	if err := s.withRepo(ctx, req.OrgID, func(repo Repo) error {
		var err error
		if exec, err = requireOwnedExecution(ctx, repo, req.RunnerID, req.ExecutionID); err != nil {
			return err
		}
		switch req.Purpose {
		case msg.UploadLogChunk:
			if exec.Status.IsTerminal() {
				return ErrNotStreaming
			}
			prefix := logobject.ChunkPrefix(req.OrgID, req.ExecutionID)
			// A service run is never dispatched, so nothing set its chunk
			// prefix: its runner streams it regardless, and its first chunk
			// request in stream mode sets it here.
			if exec.LogPath == nil && exec.ServiceInstance != nil && s.logStorage(ctx, repo, exec.TaskID) == domain.LogStorageStream {
				ok, err := repo.StreamServiceExecutionLog(ctx, exec.ID, prefix)
				if err != nil {
					return fmt.Errorf("dispatchmgmt: stream service log: %w", err)
				}
				if ok {
					exec.LogPath = &prefix
				}
			}
			if exec.LogPath == nil || *exec.LogPath != prefix {
				return ErrNotStreaming
			}
		case msg.UploadLogArchive:
			if exec.Status.IsTerminal() && exec.LogPath != nil && !logobject.IsChunkPrefix(*exec.LogPath) {
				return ErrLogStored
			}
			if s.logStorage(ctx, repo, exec.TaskID) == domain.LogStorageRunner {
				return ErrLogStaysOnRunner
			}
		default:
			return fmt.Errorf("dispatchmgmt: unknown upload purpose %q", req.Purpose)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	now := s.clock.Now()
	if req.Purpose == msg.UploadLogArchive {
		key := logobject.LogObjectKey(req.OrgID, req.ExecutionID, now)
		url, err := s.urlIssuer.PresignPutByKey(ctx, key, logobject.PutURLPad)
		if err != nil {
			return nil, fmt.Errorf("dispatchmgmt: presign archive: %w", err)
		}
		return []msg.LogUploadTarget{{URL: url, Key: key}}, nil
	}
	from := max(req.FromChunk, 0)
	count := req.Count
	if count <= 0 || count > logobject.ChunkURLBatch {
		count = logobject.ChunkURLBatch
	}
	targets := []msg.LogUploadTarget{}
	for chunk := from; chunk < min(from+count, logobject.MaxChunks); chunk++ {
		// A chunk target lives as long as the archive's pad: a quiet run may
		// hold unused targets for hours before its next output.
		key := logobject.ChunkKey(req.OrgID, req.ExecutionID, chunk)
		url, err := s.urlIssuer.PresignPutByKey(ctx, key, logobject.PutURLPad)
		if err != nil {
			return nil, fmt.Errorf("dispatchmgmt: presign chunk: %w", err)
		}
		targets = append(targets, msg.LogUploadTarget{Chunk: new(chunk), URL: url, Key: key})
	}
	return targets, nil
}

// logStorage resolves where a task's runs keep their logs: the task's mode,
// else the org's, else the deployment default. A task that is gone resolves
// by its org.
func (s *Service) logStorage(ctx context.Context, repo Repo, taskID string) domain.LogStorage {
	var task domain.Task
	if taskID != "" {
		task, _ = repo.GetTaskByID(ctx, taskID)
	}
	org, _ := repo.GetOrgLogStorage(ctx)
	return cmp.Or(task.LogStorage, org, s.defaultLogStorage, domain.LogStorageArchive)
}

// maxOrgUploadRequests bounds one org's upload requests being answered at
// once, each holding a database connection: an org's runners can't take the
// pool from every other org by flooding upload:request. One answers in
// milliseconds, so only a flood waits. uploadTimeout matches the hub's relay
// timeout: past it nobody is waiting for the answer.
const (
	maxOrgUploadRequests = 8
	uploadTimeout        = 15 * time.Second
)

// SubscribeUploads answers the hub's req.log.uploads requests until ctx is
// cancelled. A refusal still replies (with Code set) so the hub doesn't wait
// out its timeout.
func (s *Service) SubscribeUploads(ctx context.Context, bus core.Replier, queue string, logger *slog.Logger) error {
	var mu sync.Mutex
	inflight := map[string]int{} // org id -> requests being answered
	return bus.SubscribeReply(ctx, msg.TopicReqLogUploads, queue, func(m core.InboundMessage) ([]byte, error) {
		var req msg.LogUploadRequest
		if err := wire.Decode(m.Data, &req); err != nil {
			return wire.Encode(msg.LogUploadReply{Code: "invalid", Error: "malformed request"})
		}
		mu.Lock()
		busy := inflight[req.OrgID] >= maxOrgUploadRequests
		if !busy {
			inflight[req.OrgID]++
		}
		mu.Unlock()
		if busy {
			return wire.Encode(msg.LogUploadReply{Code: "busy", Error: "too many upload requests from this organization; try again shortly"})
		}
		defer func() {
			mu.Lock()
			if inflight[req.OrgID]--; inflight[req.OrgID] <= 0 {
				delete(inflight, req.OrgID)
			}
			mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(ctx, uploadTimeout)
		defer cancel()
		targets, err := s.UploadTargets(ctx, req)
		if err != nil {
			logger.Info("dispatchmgmt: upload refused", "orgId", req.OrgID, "runnerId", req.RunnerID,
				"executionId", req.ExecutionID, "purpose", req.Purpose, "err", err)
			return wire.Encode(msg.LogUploadReply{Code: uploadRefusalCode(err), Error: err.Error()})
		}
		return wire.Encode(msg.LogUploadReply{Targets: targets})
	})
}

// uploadRefusalCode is the protocol error code a refusal reaches the runner
// with. not_found and forbidden are non-retryable, so the runner stops
// uploading for the run, as it does on an empty list.
func uploadRefusalCode(err error) string {
	switch {
	case errors.Is(err, ErrExecutionNotFound), errors.Is(err, ErrExecutionRunnerMismatch), errors.Is(err, ErrRunnerNotFound):
		return "not_found"
	case errors.Is(err, ErrNotStreaming), errors.Is(err, ErrLogStaysOnRunner), errors.Is(err, ErrLogStored):
		return "forbidden"
	}
	return "unavailable"
}

// LogParts returns signed GET URLs for the stored parts of a terminal
// execution's log, in order: the archive alone, or a streamed run's chunks
// when its archive never arrived (the runner died mid-run). Concatenated they
// are the log, starting at the absolute line also returned.
// ErrLogNotAvailable when nothing is stored (the log stayed on the runner, or
// nothing was uploaded).
func (s *Service) LogParts(ctx context.Context, in RunRef) ([]string, int64, error) {
	keys, firstLine, err := s.storedLogKeys(ctx, in, false)
	if err != nil {
		return nil, 0, err
	}
	urls := make([]string, 0, len(keys))
	for _, k := range keys {
		url, err := s.urlIssuer.PresignGetByKey(ctx, k, LogDownloadGetTTL)
		if err != nil {
			return nil, 0, fmt.Errorf("dispatchmgmt: presign get: %w", err)
		}
		urls = append(urls, url)
	}
	return urls, firstLine, nil
}

// storedLogKeys returns the storage keys LogParts signs, and the absolute line
// they start at. archiveOnly leaves out a streamed run's chunks: a run is
// terminal a moment before its last chunk and its archive arrive, so until
// then they may lack the end of the log.
func (s *Service) storedLogKeys(ctx context.Context, in RunRef, archiveOnly bool) ([]string, int64, error) {
	// terminalLogPath checks the run is the runner's before anything else.
	key, firstLine, err := s.terminalLogPath(ctx, in)
	if err != nil {
		return nil, 0, err
	}
	if s.urlIssuer == nil {
		return nil, 0, ErrLogNotAvailable
	}
	if !logobject.IsChunkPrefix(key) {
		return []string{key}, firstLine, nil
	}
	if archiveOnly {
		return nil, 0, ErrLogNotAvailable
	}
	keys, err := s.urlIssuer.ListKeys(ctx, key)
	if err != nil {
		return nil, 0, fmt.Errorf("dispatchmgmt: list chunks: %w", err)
	}
	if len(keys) == 0 {
		return nil, 0, ErrLogNotAvailable
	}
	return keys, firstLine, nil
}
