package forwarder

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
	"github.com/runwisp/station-backend/internal/services/hub/wsserver"
	"github.com/runwisp/station-backend/internal/usage"
)

// maxReportSeries is the spec's bound on one usage:report, and maxRunUsageBytes
// what is read of a run's history at once.
const (
	maxReportSeries  = 2000
	maxRunUsageBytes = 1 << 20
)

// relayUsageReport hands what a daemon's tasks used to the API to store.
func (f *Forwarder) relayUsageReport(frame wsserver.InboundFrame) {
	report, err := usageReport(frame.Data)
	if err != nil {
		f.refuse(frame, wsserver.Refusal(daemon.ErrorCodeInvalid, err.Error(), false))
		return
	}
	req := msg.UsageReportRequest{
		OrgID: frame.OrgID, RunnerID: frame.RunnerID, Fingerprint: frame.Fingerprint, Report: report,
	}
	f.goRelay(frame, func() {
		var reply msg.UsageReportReply
		if failure := f.ask(msg.TopicReqUsageReport, req, &reply); failure != nil {
			f.refuse(frame, failure)
			return
		}
		if reply.Code != "" {
			f.refuse(frame, refusal(reply.Code, reply.Error))
			return
		}
		f.reply(frame, daemon.Empty{})
	})
}

// usageReport reads a usage:report. A series it doesn't know is left out.
func usageReport(data []byte) (msg.UsageReport, error) {
	var r daemon.UsageReport
	if err := json.Unmarshal(data, &r); err != nil {
		return msg.UsageReport{}, fmt.Errorf("malformed usage report: %w", err)
	}
	if len(r.Series) > maxReportSeries {
		return msg.UsageReport{}, errors.New("the usage report has too many series")
	}
	out := msg.UsageReport{
		StartAt: r.StartAt, Cores: r.Cores, MemoryTotalKiB: r.MemoryTotalKib, Seconds: r.Seconds,
		Series: make([]msg.UsageSeries, 0, len(r.Series)),
	}
	for _, s := range r.Series {
		key := ""
		switch {
		case s.Series == daemon.UsageSeriesKindHost:
			key = usage.Host
		case s.Series == daemon.UsageSeriesKindRunwisp:
			key = usage.RunWisp
		case s.Series != daemon.UsageSeriesKindTask || (s.TaskID == "") == (s.TaskName == ""):
			continue
		case s.TaskID != "":
			key = usage.TaskID + s.TaskID
		default:
			key = usage.TaskName + s.TaskName
		}
		out.Series = append(out.Series, msg.UsageSeries{
			Key: key, CPUMs: s.CpuMs, MemoryKiBSeconds: s.MemoryKibSeconds, PeakMemoryKiB: s.PeakMemoryKib, Runs: s.Runs,
		})
	}
	return out, nil
}

// SubscribeUsageRequests answers the API's reads from a daemon: req.usage.run (a
// run's CPU and memory history) and req.usage.current (the report it is filling).
func (f *Forwarder) SubscribeUsageRequests(ctx context.Context, replier core.Replier) error {
	if err := replier.SubscribeReply(ctx, msg.TopicReqRunUsage, "hub", func(m core.InboundMessage) ([]byte, error) {
		var req msg.RunUsageRequest
		if err := wire.Decode(m.Data, &req); err != nil {
			return nil, err
		}
		return wire.Encode(f.runUsage(req))
	}); err != nil {
		return fmt.Errorf("forwarder: subscribe usage.run: %w", err)
	}
	if err := replier.SubscribeReply(ctx, msg.TopicReqUsageCurrent, "hub", func(m core.InboundMessage) ([]byte, error) {
		var req msg.UsageCurrentRequest
		if err := wire.Decode(m.Data, &req); err != nil {
			return nil, err
		}
		report, err := f.currentUsage(req.ConnectionID)
		if err != nil {
			return wire.Encode(msg.UsageCurrentReply{Error: err.Error()})
		}
		return wire.Encode(msg.UsageCurrentReply{Report: report})
	}); err != nil {
		return fmt.Errorf("forwarder: subscribe usage.current: %w", err)
	}
	return nil
}

func (f *Forwarder) currentUsage(connID string) (msg.UsageReport, error) {
	var data json.RawMessage
	done := make(chan error, 1)
	if _, err := f.sender.Command(connID, wsserver.Command{
		Type:     daemon.TypeUsageCurrent,
		Requires: []string{domain.FeatureUsageReport},
		Timeout:  msg.UsageTimeout,
		OnResult: func(d json.RawMessage, err error) { data = d; done <- err },
	}); err != nil {
		return msg.UsageReport{}, err
	}
	if err := <-done; err != nil {
		return msg.UsageReport{}, err
	}
	return usageReport(data)
}

// runUsage reads a run's history from the daemon that ran it, up to
// maxRunUsageBytes.
func (f *Forwarder) runUsage(req msg.RunUsageRequest) msg.RunUsageReply {
	connID, ok := f.execConn(req.OrgID, req.RunnerID, req.ExecutionID, req.Daemon)
	if !ok {
		return msg.RunUsageReply{Error: "the daemon that ran it is offline"}
	}
	var (
		mu   sync.Mutex
		out  = msg.RunUsageReply{Parts: []msg.RunUsagePart{}}
		size int
		done = make(chan error, 1)
	)
	if _, err := f.sender.Command(connID, wsserver.Command{
		Type:     daemon.TypeUsageSubscribe,
		Requires: []string{domain.FeatureUsageSeries},
		Data:     daemon.UsageSubscribe{ExecutionID: req.ExecutionID, Chunk: req.Chunk, Offset: req.Offset},
		Timeout:  msg.UsageTimeout,
		OnFrame: func(typ string, data json.RawMessage) {
			var batch daemon.UsageChunks
			if typ != daemon.TypeUsageChunks || json.Unmarshal(data, &batch) != nil {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			for _, c := range batch.Chunks {
				b, err := base64.StdEncoding.DecodeString(c.Data)
				if out.More = out.More || err != nil || size+len(b) > maxRunUsageBytes; out.More {
					return
				}
				size += len(b)
				out.Parts = append(out.Parts, msg.RunUsagePart{Chunk: c.Chunk, StartAt: c.StartAt, Offset: c.Offset, Data: b})
			}
		},
		OnResult: func(_ json.RawMessage, err error) { done <- err },
	}); err != nil {
		return msg.RunUsageReply{Error: err.Error()}
	}
	if err := <-done; err != nil {
		return msg.RunUsageReply{Error: err.Error()}
	}
	mu.Lock()
	defer mu.Unlock()
	return out
}
