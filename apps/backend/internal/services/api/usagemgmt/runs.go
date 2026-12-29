package usagemgmt

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/ptr"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/usage"
)

const (
	// maxRunPoints is about as many points as a run's chart shows.
	maxRunPoints = 500
	// maxRunRounds bounds the requests one sync makes, each for up to 1 MiB. A
	// service run takes 8 KB a day at most, so one is plenty.
	maxRunRounds = 4
	// A chunk is about 3.9 KB. maxRunChunks is years of one run.
	maxRunChunkBytes = 8192
	maxRunChunks     = 5000

	finishedWorkers = 4
	finishedQueue   = 1000
)

// RunUsage returns a run's history from since on (all of it when zero), oldest
// first and thinned to what a chart can show. What the daemon has beyond the
// stored copy is fetched first; a daemon that doesn't answer leaves the copy.
func (s *Service) RunUsage(ctx context.Context, orgID, runnerID, executionID string, since time.Time) ([]usage.Point, error) {
	exec, err := core.Query(ctx, s.Repo, orgID, func(repo Repo) (domain.Execution, error) {
		return repo.GetExecutionByID(ctx, executionID)
	})
	if err != nil {
		return nil, core.NotFoundAs(err, ErrNotFound)
	}
	if exec.RunnerID != runnerID {
		return nil, ErrNotFound
	}
	points, err := s.storedRun(ctx, orgID, exec)
	if err != nil {
		return nil, err
	}
	if s.behind(exec, points) && len(s.Live.ListForOrg(orgID, runnerID)) > 0 {
		d := msg.RunDaemon{ConnectionID: ptr.Deref(exec.RunnerConnectionID), Fingerprint: ptr.Deref(exec.RunnerConnectionFingerprint)}
		if err := s.syncRun(ctx, orgID, runnerID, executionID, d); err != nil {
			s.Logger.Debug("usagemgmt: run history not fetched", "orgId", orgID, "executionId", executionID, "err", err)
		} else if points, err = s.storedRun(ctx, orgID, exec); err != nil {
			return nil, err
		}
	}
	if !since.IsZero() {
		i := 0
		for i < len(points) && points[i].EndAt <= since.UnixMilli() {
			i++
		}
		points = points[i:]
	}
	return usage.Downsample(points, maxRunPoints), nil
}

// behind reports whether the daemon can have more of the run than points.
func (s *Service) behind(exec domain.Execution, points []usage.Point) bool {
	switch {
	case exec.StartedAt == nil:
		return false
	case exec.FinishedAt == nil:
		return true
	case exec.PeakMemoryBytes == nil:
		return false // never measured
	}
	return len(points) == 0 || points[len(points)-1].EndAt < exec.FinishedAt.UnixMilli()
}

func (s *Service) storedRun(ctx context.Context, orgID string, exec domain.Execution) ([]usage.Point, error) {
	chunks, err := core.Query(ctx, s.Repo, orgID, func(repo Repo) ([]domain.RunUsageChunk, error) {
		return repo.RunUsage(ctx, exec.ID)
	})
	if err != nil {
		return nil, err
	}
	points := []usage.Point{}
	for _, c := range chunks {
		p, err := usage.Decode(usage.Chunk{StartAt: c.StartAt, Data: c.Data})
		if err != nil {
			return nil, err // checked when it was stored
		}
		points = append(points, p...)
	}
	// The last bucket is as long as the others, whenever in it the run ended.
	if n := len(points); n > 0 && exec.FinishedAt != nil {
		if end := exec.FinishedAt.UnixMilli(); points[n-1].StartAt < end {
			points[n-1].EndAt = min(points[n-1].EndAt, end)
		}
	}
	return points, nil
}

// syncRun appends what the daemon has beyond the stored copy.
func (s *Service) syncRun(ctx context.Context, orgID, runnerID, executionID string, d msg.RunDaemon) error {
	last, err := core.Query(ctx, s.Repo, orgID, func(repo Repo) (domain.RunUsageChunk, error) {
		return repo.LastRunUsage(ctx, executionID)
	})
	if err != nil {
		return err
	}
	for range maxRunRounds {
		var reply msg.RunUsageReply
		if err := s.ask(ctx, msg.TopicReqRunUsage, msg.RunUsageRequest{
			OrgID: orgID, RunnerID: runnerID, ExecutionID: executionID, Daemon: d,
			Chunk: last.Chunk, Offset: len(last.Data),
		}, &reply); err != nil {
			return err
		}
		if reply.Error != "" {
			return errors.New(reply.Error)
		}
		changed, err := appendParts(last, reply.Parts)
		if err != nil {
			return err
		}
		if len(changed) == 0 {
			return nil
		}
		if err := core.WithRepo(ctx, s.Repo, orgID, func(repo Repo) error {
			for _, c := range changed {
				if err := repo.SaveRunUsage(ctx, executionID, c); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
		if !reply.More {
			return nil
		}
		last = changed[len(changed)-1]
	}
	return nil
}

// appendParts adds parts, which go on from the end of last, and returns the
// chunks that grew or are new.
func appendParts(last domain.RunUsageChunk, parts []msg.RunUsagePart) ([]domain.RunUsageChunk, error) {
	var changed []domain.RunUsageChunk
	cur, grew := last, false
	flush := func() error {
		if !grew {
			return nil
		}
		if _, err := usage.Decode(usage.Chunk{StartAt: cur.StartAt, Data: cur.Data}); err != nil {
			return err
		}
		changed = append(changed, cur)
		return nil
	}
	for _, p := range parts {
		if len(p.Data) == 0 {
			continue
		}
		switch {
		case p.Offset == 0 && (p.Chunk > cur.Chunk || p.Chunk == cur.Chunk && len(cur.Data) == 0):
			if err := flush(); err != nil {
				return nil, err
			}
			cur = domain.RunUsageChunk{Chunk: p.Chunk, StartAt: p.StartAt, Data: p.Data}
		case p.Chunk == cur.Chunk && p.Offset == len(cur.Data):
			cur.Data = append(cur.Data[:len(cur.Data):len(cur.Data)], p.Data...)
		default:
			return nil, fmt.Errorf("usagemgmt: chunk %d at %d doesn't follow chunk %d at %d", p.Chunk, p.Offset, cur.Chunk, len(cur.Data))
		}
		grew = true
		if len(cur.Data) > maxRunChunkBytes || cur.Chunk > maxRunChunks {
			return nil, errors.New("usagemgmt: run history over its limits")
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return changed, nil
}

// SubscribeFinished fetches the history of runs as they finish, while their
// daemon is sure to have it, until ctx is cancelled. A run dropped on the way (a
// burst, a daemon that went away) is fetched once somebody opens it.
func (s *Service) SubscribeFinished(ctx context.Context, bus core.Subscriber, queue string) error {
	work := make(chan msg.ExecutionReportDone, finishedQueue)
	for range finishedWorkers {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case ev := <-work:
					if err := s.syncRun(ctx, ev.OrgID, ev.RunnerID, ev.ExecutionID, msg.RunDaemon{ConnectionID: ev.ConnectionID}); err != nil {
						s.Logger.Debug("usagemgmt: finished run's history not fetched", "orgId", ev.OrgID, "executionId", ev.ExecutionID, "err", err)
					}
				}
			}
		}()
	}
	return bus.Subscribe(ctx, msg.TopicExecutionReportDone, queue, func(m core.InboundMessage) {
		var ev msg.ExecutionReportDone
		if wire.Decode(m.Data, &ev) != nil || ev.ExecutionID == "" {
			return
		}
		select {
		case work <- ev:
		default:
		}
	})
}
