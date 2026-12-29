package forwarder

import (
	"encoding/base64"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/protocol/daemon"
)

func TestUsageReport_Relayed(t *testing.T) {
	sender := newSender(nil)
	var got msg.UsageReportRequest
	code := ""
	f := relayForwarder(sender, fakeAPI{answer: func(topic string, data []byte) (any, error) {
		if topic != msg.TopicReqUsageReport {
			t.Errorf("topic %s", topic)
		}
		_ = wire.Decode(data, &got)
		return msg.UsageReportReply{Code: code}, nil
	}})
	fr := frame(daemon.TypeUsageReport, "c-1", daemon.UsageReport{StartAt: 7, Cores: 4, MemoryTotalKib: 5, Seconds: []int64{60}, Series: []daemon.UsageReportSeries{
		{Series: "host", CpuMs: []int64{1}, MemoryKibSeconds: []int64{2}, PeakMemoryKib: []int64{3}},
		{Series: "runwisp"},
		{Series: "task", TaskID: "t1", Runs: []int64{4}},
		{Series: "task", TaskName: "backup"},
		{Series: "task", TaskID: "t1", TaskName: "backup"},
		{Series: "gpu"},
	}})
	fr.Fingerprint = "f-1"
	_ = f.OnInbound(fr)
	if failure := decodeResult(t, sender.waitReply(t), nil); failure != nil {
		t.Fatalf("failure %+v", failure)
	}
	want := msg.UsageReportRequest{OrgID: "org-1", RunnerID: "rnr-1", Fingerprint: "f-1", Report: msg.UsageReport{
		StartAt: 7, Cores: 4, MemoryTotalKiB: 5, Seconds: []int64{60}, Series: []msg.UsageSeries{
			{Key: "host", CPUMs: []int64{1}, MemoryKiBSeconds: []int64{2}, PeakMemoryKiB: []int64{3}},
			{Key: "runwisp"}, {Key: "id:t1", Runs: []int64{4}}, {Key: "name:backup"},
		},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("relayed %+v", got)
	}

	code = "busy"
	_ = f.OnInbound(fr)
	if failure := decodeResult(t, sender.waitReply(t), nil); failure == nil || failure.Code != daemon.ErrorCodeBusy || !failure.Retryable {
		t.Errorf("failure %+v", failure)
	}
}

func TestUsageReport_TooManySeries(t *testing.T) {
	sender := newSender(nil)
	f := relayForwarder(sender, fakeAPI{})
	_ = f.OnInbound(frame(daemon.TypeUsageReport, "c-1", daemon.UsageReport{Series: make([]daemon.UsageReportSeries, maxReportSeries+1)}))
	if failure := decodeResult(t, sender.waitReply(t), nil); failure == nil || failure.Code != daemon.ErrorCodeInvalid || failure.Retryable {
		t.Errorf("failure %+v", failure)
	}
}

func TestCurrentUsage(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	f := relayForwarder(sender, fakeAPI{})
	if _, err := f.currentUsage("c-1"); err == nil {
		t.Error("asked a daemon without the feature")
	}
	sender.grant("c-1", domain.FeatureUsageReport)
	sender.answer = func(sentCommand) (json.RawMessage, error) {
		return okResult(daemon.UsageReport{StartAt: 7, Series: []daemon.UsageReportSeries{{Series: "host"}}}), nil
	}
	if r, err := f.currentUsage("c-1"); err != nil || r.StartAt != 7 || len(r.Series) != 1 || r.Series[0].Key != "host" {
		t.Errorf("report %+v, %v", r, err)
	}
}

func TestRunUsage(t *testing.T) {
	sender := newSender(map[string][]string{"org-1:rnr-1": {"c-1"}})
	sender.grant("c-1", domain.FeatureUsageSeries)
	big := base64.StdEncoding.EncodeToString(make([]byte, maxRunUsageBytes/2+1))
	chunks := []daemon.UsageChunk{{Chunk: 2, Offset: 4, StartAt: 9, Data: "AgM="}}
	sender.answer = func(c sentCommand) (json.RawMessage, error) {
		if sub := c.cmd.Data.(daemon.UsageSubscribe); sub.Chunk != 2 || sub.Offset != 4 || sub.Follow {
			t.Errorf("subscribed %+v", sub)
		}
		c.cmd.OnFrame(daemon.TypeUsageChunks, okResult(daemon.UsageChunks{Chunks: chunks}))
		return nil, nil
	}
	f := relayForwarder(sender, fakeAPI{})
	req := msg.RunUsageRequest{OrgID: "org-1", RunnerID: "rnr-1", ExecutionID: "e1", Chunk: 2, Offset: 4}
	if r := f.runUsage(req); r.Error != "" || r.More || len(r.Parts) != 1 || r.Parts[0].Chunk != 2 || r.Parts[0].Offset != 4 || r.Parts[0].StartAt != 9 {
		t.Errorf("reply %+v", r)
	}
	chunks = []daemon.UsageChunk{{Data: big}, {Chunk: 1, Data: big}, {Chunk: 2, Data: "AgM="}}
	if r := f.runUsage(req); !r.More || len(r.Parts) != 1 {
		t.Errorf("past the limit: more %v, %d parts", r.More, len(r.Parts))
	}
	req.Daemon = msg.RunDaemon{ConnectionID: "c-gone"}
	if r := f.runUsage(req); r.Error == "" {
		t.Errorf("another daemon answered: %+v", r)
	}
}
