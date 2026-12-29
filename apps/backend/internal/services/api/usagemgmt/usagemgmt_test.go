package usagemgmt

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/db/dbtest"
	orgrepo "github.com/runwisp/station-backend/internal/db/org/repo"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/pgdb"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/usage"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

const org = dbtest.OrgID

var now = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// chunk encodes buckets of {CPU percent, KiB} on a one-core machine.
func chunk(interval time.Duration, buckets ...[2]int64) []byte {
	data := binary.AppendUvarint([]byte{2}, uint64(interval.Milliseconds()))
	data = binary.AppendUvarint(data, 1)
	var cpu, memory int64
	for _, b := range buckets {
		data = binary.AppendVarint(data, b[0]*10-cpu)
		data = binary.AppendVarint(data, b[1]-memory)
		cpu, memory = b[0]*10, b[1]
	}
	return data
}

// fakeHub answers the requests to Hub; nil answers nothing.
type fakeHub func(topic string, data []byte) any

func (h fakeHub) Request(_ context.Context, topic string, data []byte, _ time.Duration) ([]byte, error) {
	if h == nil {
		return nil, errors.New("no answer")
	}
	return wire.Encode(h(topic, data))
}

type fakeLive []domain.RunnerConnection

func (l fakeLive) ListForOrg(string, string) []domain.RunnerConnection { return l }

type fixture struct {
	*Service
	addTask   func(task, runner string)
	insertRun func(map[string]any)
	repo      *orgrepo.Repo
	clock     *timex.FakeClock
}

func setup(t *testing.T) fixture {
	t.Helper()
	db := dbtest.Org(t)
	dbtest.EnsureTask(t, db, "t1", "r1")
	dbtest.EnsureTask(t, db, "t2", "r1")
	dbtest.InsertExecution(t, db, map[string]any{
		"id": "e1", "status": "ok", "peak_memory_bytes": int64(1),
		"started_at": now.UnixMilli(), "finished_at": now.Add(5 * time.Second).UnixMilli(),
	})
	clock := timex.NewFakeAt(now)
	return fixture{addTask: func(task, runner string) { dbtest.EnsureTask(t, db, task, runner) }, insertRun: func(row map[string]any) { dbtest.InsertExecution(t, db, row) }, clock: clock, repo: orgrepo.New(db, org, nil), Service: New(Deps{
		Repo: orgrepo.NewFor[Repo](pgdb.NewOpener(db), nil), Requester: fakeHub(nil), Live: fakeLive(nil),
		Clock: clock, Logger: slog.New(slog.DiscardHandler),
	})}
}

// report covers minutes from start on a 2-core machine with 1 GiB. Every series
// used the same each minute: 1000 ms, 60 KiB s, 5 KiB, 1 run.
func report(start time.Time, minutes int, keys ...string) msg.UsageReport {
	list := func(v int64) []int64 { return slices.Repeat([]int64{v}, minutes) }
	r := msg.UsageReport{StartAt: start.UnixMilli(), Cores: 2, MemoryTotalKiB: 1 << 20, Seconds: list(60)}
	for _, key := range keys {
		r.Series = append(r.Series, msg.UsageSeries{Key: key, CPUMs: list(1000), MemoryKiBSeconds: list(60), PeakMemoryKiB: list(5), Runs: list(1)})
	}
	return r
}

func (f fixture) store(t *testing.T, r msg.UsageReport) {
	t.Helper()
	if err := f.Report(t.Context(), msg.UsageReportRequest{OrgID: org, RunnerID: "r1", Fingerprint: "f1", Report: r}); err != nil {
		t.Fatal(err)
	}
}

func everything(string) bool { return true }

func (f fixture) usage(t *testing.T, q Query) Usage {
	t.Helper()
	q.OrgID = org
	if q.Loc == nil {
		q.Loc = time.UTC
	}
	if q.SeesRunner == nil {
		q.SeesRunner = everything
	}
	u, err := f.Usage(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (f fixture) count(t *testing.T, bucketHours int) int {
	t.Helper()
	rows, err := f.repo.ReadUsage(t.Context(), domain.UsageFilter{BucketHours: bucketHours, To: math.MaxInt64})
	if err != nil {
		t.Fatal(err)
	}
	return len(slices.DeleteFunc(rows, func(r domain.UsageRow) bool { return r.BucketHours != bucketHours }))
}

func runs(u Usage) int64 {
	if u.Machine == nil {
		return -1
	}
	return u.Machine.Total.Runs
}

// Whatever the range and however far the minutes are rolled up, every report
// counts once.
func TestReport_CountsOnce(t *testing.T) {
	f := setup(t)
	end := now.Add(50 * time.Hour)
	want := int64(0)
	send := func(at time.Time) {
		f.clock.Set(at.Add(10*time.Minute - time.Second))
		r := report(at, 10, usage.Host, "id:t1")
		f.store(t, r)
		f.store(t, r) // the daemon never got the answer
		want += 10
	}
	for at := now; at.Before(end); at = at.Add(10 * time.Minute) {
		send(at)
	}
	for _, r := range []usage.Range{usage.Week, usage.Month, usage.Quarter, usage.Year} {
		for _, q := range []Query{{Range: r, RunnerID: "r1"}, {Range: r}} {
			if got := runs(f.usage(t, q)); got != want {
				t.Errorf("%d h, runner %q: %d runs, want %d", r, q.RunnerID, got, want)
			}
		}
	}
	for _, q := range []Query{{Range: usage.Day, RunnerID: "r1"}, {Range: usage.Day}} {
		if got := runs(f.usage(t, q)); got != 24*60 {
			t.Errorf("a day, runner %q: %d runs", q.RunnerID, got)
		}
	}
	if got := runs(f.usage(t, Query{Range: usage.Hour})); got != 60 {
		t.Errorf("an hour: %d runs", got)
	}
	// One that comes after its period was rolled up.
	f.store(t, report(end.Add(-30*time.Hour).Add(time.Second), 10, usage.Host))
	if got := runs(f.usage(t, Query{Range: usage.Week})); got != want+10 {
		t.Errorf("with a late report: %d runs, want %d", got, want+10)
	}
}

func TestReport_Refuses(t *testing.T) {
	f := setup(t)
	ok := msg.UsageReportRequest{OrgID: org, RunnerID: "r1", Fingerprint: "f1", Report: report(now, 1, usage.Host)}
	for name, edit := range map[string]func(*msg.UsageReportRequest){
		"no install id": func(r *msg.UsageReportRequest) { r.Fingerprint = "" },
		"empty":         func(r *msg.UsageReportRequest) { r.Report.Seconds = nil },
		"too long":      func(r *msg.UsageReportRequest) { r.Report = report(now, 11) },
		"old":           func(r *msg.UsageReportRequest) { r.Report.StartAt = now.Add(-9 * 24 * time.Hour).UnixMilli() },
		"future":        func(r *msg.UsageReportRequest) { r.Report.StartAt = now.Add(2 * time.Hour).UnixMilli() },
	} {
		r := ok
		edit(&r)
		if err := f.Report(t.Context(), r); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	other := ok
	other.OrgID = "other"
	if err := f.Report(t.Context(), other); err == nil {
		t.Error("stored for a runner of another org")
	}
	// Values no machine has, and a list longer than the report.
	odd := ok
	odd.Report.Seconds = []int64{math.MaxInt64}
	odd.Report.Series = []msg.UsageSeries{{Key: usage.Host, CPUMs: []int64{-5, 7}, MemoryKiBSeconds: []int64{math.MaxInt64}}, {Key: "name:a\x00b", Runs: []int64{1}}}
	if err := f.Report(t.Context(), odd); err != nil {
		t.Fatal(err)
	}
	u := f.usage(t, Query{Range: usage.Hour})
	if u.Machine.Total.CPUMs != 0 || u.Machine.Total.MemoryKiBSeconds != maxValue || u.Machine.Seconds.Sum() != 60 || u.Tasks[0].Name != "ab" {
		t.Errorf("stored %+v", u)
	}
}

func TestReport_Expires(t *testing.T) {
	f := setup(t)
	f.store(t, report(now, 10, usage.Host))
	alive := func(at time.Time) {
		t.Helper()
		f.clock.Set(at)
		if err := f.Report(t.Context(), msg.UsageReportRequest{OrgID: org, RunnerID: "r1", Fingerprint: "f2", Report: report(at, 1)}); err != nil {
			t.Fatal(err)
		}
	}
	alive(now)
	// f1 went silent: its minutes go to the totals and then away.
	alive(now.Add(60 * time.Hour))
	if n := f.count(t, 0); n != 1 {
		t.Errorf("%d reports left", n)
	}
	if got := runs(f.usage(t, Query{Range: usage.Quarter})); got != 10 {
		t.Errorf("%d runs in the totals", got)
	}
	alive(now.Add(500 * 24 * time.Hour))
	alive(now.Add(501 * 24 * time.Hour))
	if hours, days := f.count(t, 1), f.count(t, 24); hours != 1 || days != 1 {
		t.Errorf("%d and %d rows of totals left", hours, days)
	}
}

func TestUsage_Lines(t *testing.T) {
	f := setup(t)
	day := 24 * time.Hour
	f.store(t, report(now.Add(-day-30*time.Minute), 10, usage.Host, "id:t1"))
	f.store(t, report(now.Add(-30*time.Minute), 10, usage.Host, usage.RunWisp, "id:t1", "name:t1", "name:t2", "name:local", "id:gone"))
	names := func(u Usage) map[string]int64 {
		out := map[string]int64{}
		for _, l := range u.Tasks {
			out[l.Key+"|"+l.Kind+"|"+l.TaskID+"|"+l.Name] = l.Total.CPUMs
		}
		return out
	}
	q := Query{Range: usage.Day, RunnerID: "r1"}
	u := f.usage(t, q)
	if got, want := names(u), (map[string]int64{
		"runwisp|runwisp||": 10_000, "task:t1|task|t1|t1": 20_000, "task:t2|task|t2|t2": 10_000,
		"name:r1:local|||local": 10_000, "other|other||": 10_000,
	}); !maps.Equal(got, want) {
		t.Errorf("tasks %v", got)
	}
	m := u.Machine
	if m.Total != (Figures{10_000, 600, 5, 10}) || m.CoreSeconds.Sum() != 1200 || len(u.Runners) != 0 || len(u.Edges) != 97 {
		t.Errorf("machine %+v", m)
	}
	if m.Previous == nil || m.Previous.CPUMs != 10_000 {
		t.Errorf("the day before: %+v", m.Previous)
	}
	if u := f.usage(t, Query{Range: usage.Hour, RunnerID: "r1"}); u.Machine.Previous != nil {
		t.Errorf("compared with an hour that wasn't measured: %+v", u.Machine.Previous)
	}
	if u := f.usage(t, Query{Range: usage.Day}); len(u.Runners) != 1 || u.Runners[0].RunnerID != "r1" || u.Runners[0].CoreSeconds.Sum() != 1200 {
		t.Errorf("runners %+v", u.Runners)
	}

	// A caller who may read one task and no runner.
	q.Scope, q.SeesRunner = &domain.TaskScope{TaskIDs: []string{"t1"}}, func(string) bool { return false }
	if u := f.usage(t, q); u.Machine != nil || !maps.Equal(names(u), map[string]int64{"task:t1|task|t1|t1": 20_000, "other|other||": 40_000}) {
		t.Errorf("machine %+v, tasks %v", u.Machine, names(u))
	}
	q.RunnerID, q.TaskIDs = "", []string{"t1", "t2"}
	if u := f.usage(t, q); u.Machine != nil || !maps.Equal(names(u), map[string]int64{"task:t1|task|t1|t1": 20_000}) {
		t.Errorf("tasks %v", names(u))
	}
	for _, q := range []Query{{OrgID: org, TaskIDs: []string{"t2"}, Scope: q.Scope}, {OrgID: "other", TaskIDs: []string{"t1"}}, {OrgID: "other", RunnerID: "r1"}} {
		q.Range, q.Loc, q.SeesRunner = usage.Day, time.UTC, everything
		if _, err := f.Usage(t.Context(), q); !errors.Is(err, ErrNotFound) {
			t.Errorf("%+v: %v", q, err)
		}
	}
}

// An org of many runners is read once for a while, for all who may see the same.
func TestUsage_ManyRunners(t *testing.T) {
	f := setup(t)
	send := func() { f.store(t, report(f.clock.Now().Add(-10*time.Minute), 10, usage.Host, "id:t1")) }
	send()
	if q := (Query{Range: usage.Day}); f.usage(t, q).MaxAge != 0 || f.usage(t, Query{Range: usage.Week}).MaxAge != 5*time.Minute {
		t.Error("an org of one runner is up to date, but for its long ranges")
	}
	fanOut := Query{Range: usage.Day, TaskIDs: []string{"t1"}}
	for i := range manyRunners {
		id := fmt.Sprint("many", i)
		f.addTask(id, id)
		fanOut.TaskIDs = append(fanOut.TaskIDs, id)
	}
	if n := len(f.usage(t, fanOut).Edges); n != 25 {
		t.Errorf("a task of many runners has %d edges, want hours", n)
	}

	q := Query{Range: usage.Day}
	none := q
	none.Scope, none.SeesRunner = &domain.TaskScope{}, func(string) bool { return false }
	first := f.usage(t, q)
	f.clock.Advance(4 * time.Minute)
	send()
	if u := f.usage(t, q); runs(first) != 10 || runs(u) != 10 || u.MaxAge != time.Minute {
		t.Errorf("read again: %d runs, good for %v", runs(u), u.MaxAge)
	}
	if u := f.usage(t, none); u.Machine != nil || slices.ContainsFunc(u.Tasks, func(l Line) bool { return l.TaskID != "" }) {
		t.Errorf("a caller who may see nothing got %+v", u)
	}
	if u := f.usage(t, Query{Range: usage.Week}); runs(u) != 20 {
		t.Errorf("another range has %d runs", runs(u))
	}
	f.clock.Advance(time.Minute)
	if u := f.usage(t, q); runs(u) != 20 {
		t.Errorf("%d runs after it expired", runs(u))
	}
}

func TestCache_StaysSmall(t *testing.T) {
	var c cache
	third := Usage{Tasks: []Line{{Seconds: make(usage.List, maxCachedCells/3)}}}
	for i := range 10 {
		c.put(fmt.Sprint(i), third, now, now.Add(time.Minute))
	}
	if len(c.entries) != 3 || c.cells != 3*(maxCachedCells/3) {
		t.Errorf("%d entries of %d cells", len(c.entries), c.cells)
	}
	c.put("later", Usage{}, now.Add(time.Minute), now.Add(time.Hour))
	if len(c.entries) != 1 || c.cells != 0 {
		t.Errorf("expired ones stay: %d entries of %d cells", len(c.entries), c.cells)
	}
}

func TestUsage_OfflineEndsAtTheLastReport(t *testing.T) {
	f := setup(t)
	f.store(t, report(now, 10, usage.Host))
	f.clock.Advance(40 * time.Hour)
	end := now.Add(10 * time.Minute)
	if u := f.usage(t, Query{Range: usage.Hour, RunnerID: "r1"}); u.Until != end.UnixMilli()-1 || u.Edges[60] != end.UnixMilli() || runs(u) != 10 {
		t.Errorf("until %v, %d runs", time.UnixMilli(u.Until), runs(u))
	}
	if u := f.usage(t, Query{Range: usage.Hour}); u.Until != f.clock.Now().UnixMilli() {
		t.Errorf("the org's until %v", time.UnixMilli(u.Until))
	}
}

func TestUsage_AsksForTheOpenReport(t *testing.T) {
	f := setup(t)
	conn := domain.RunnerConnection{ID: "c1"}
	f.Live = fakeLive{conn}
	q := Query{Range: usage.Hour, RunnerID: "r1"}
	if u := f.usage(t, q); !u.NeedsUpgrade || u.Tasks == nil {
		t.Errorf("a daemon without the feature: %+v", u)
	}
	conn.Features = map[string]domain.BackendCapability{domain.FeatureUsageReport: {Available: true}}
	f.Live = fakeLive{conn}
	open := report(now.Add(-2*time.Minute), 2, usage.Host)
	f.Requester = fakeHub(func(string, []byte) any { return msg.UsageCurrentReply{Report: open} })
	if u := f.usage(t, q); runs(u) != 2 || u.NeedsUpgrade {
		t.Errorf("%d runs", runs(u))
	}
	if f.count(t, 0) != 0 {
		t.Error("stored a report that was only looked at")
	}
	f.store(t, open) // it was closed between the two reads
	if u := f.usage(t, q); runs(u) != 2 {
		t.Errorf("%d runs once it is stored", runs(u))
	}
	f.Requester = fakeHub(nil)
	if u := f.usage(t, q); runs(u) != 2 {
		t.Errorf("%d runs without an answer", runs(u))
	}
}

func TestFoldLines(t *testing.T) {
	var lines []Line
	for i := range maxLines + 50 {
		l := Line{Key: fmt.Sprint(i), Use: usage.Use{CPU: usage.List{int64(i)}, Memory: usage.List{int64(i)}, Peak: usage.List{int64(i)}}}
		l.Total = figures(&l.Use)
		lines = append(lines, l)
	}
	got := foldLines(lines)
	if last := got[len(got)-1]; len(got) != maxLines+1 || last.Key != KindOther || last.Total.CPUMs != 49*50/2 || last.Total.PeakKiB != 49 {
		t.Errorf("%d lines, %+v", len(got), got[len(got)-1].Total)
	}
}

func TestRuns(t *testing.T) {
	f := setup(t)
	add := func(task string, age time.Duration, cpu, mem, peak int64) string {
		at := now.Add(-age)
		id := ulid.MustNew(ulid.Timestamp(at), rand.Reader).String()
		f.insertRun(map[string]any{
			"id": id, "task_id": task, "status": "ok", "started_at": at.UnixMilli(), "finished_at": at.Add(time.Second).UnixMilli(),
			"cpu_time_ms": cpu, "memory_kib_seconds": mem, "peak_memory_bytes": peak,
		})
		return id
	}
	a, b, c := add("t1", 3*time.Hour, 10, 1, 9), add("t1", 2*time.Hour, 30, 2, 8), add("t1", time.Hour, 20, 3, 7)
	d := add("t2", time.Minute, 5, 4, 6)
	add("t1", 48*time.Hour, 999, 999, 999)
	for sort, want := range map[domain.RunUseSort][]string{
		domain.RunUseByCPU: {b, c, a, d}, domain.RunUseByMemory: {d, c, b, a}, domain.RunUseByPeak: {a, b, c, d}, domain.RunUseByLatest: {d, c, b, a},
	} {
		got, from, err := f.Runs(t.Context(), Query{OrgID: org, Range: usage.Day}, sort, 10)
		if err != nil || !from.IsZero() {
			t.Fatal(from, err)
		}
		var ids []string
		for _, r := range got {
			ids = append(ids, r.ID)
			if r.TaskID == "t1" && r.Usual != (domain.RunUseFigures{CPUMs: 20, MemoryKiBSeconds: 2, PeakMemoryBytes: 8}) {
				t.Errorf("usual %+v", r.Usual)
			}
		}
		if !slices.Equal(ids, want) {
			t.Errorf("by %s: %v, want %v", sort, ids, want)
		}
	}
	got, _, err := f.Runs(t.Context(), Query{OrgID: org, Range: usage.Day, Scope: &domain.TaskScope{TaskIDs: []string{"t2"}}}, domain.RunUseByCPU, 10)
	if err != nil || len(got) != 1 || got[0].TaskName != "t2" {
		t.Errorf("scoped: %+v, %v", got, err)
	}
	got, from, err := f.repo.ListRunUse(t.Context(), domain.RunUseFilter{Since: now.Add(-24 * time.Hour), Sort: domain.RunUseByCPU, Limit: 1, Newest: 2})
	if err != nil || len(got) != 1 || got[0].ID != c || !from.Equal(now.Add(-time.Hour)) {
		t.Errorf("of the latest 2: %+v from %v, %v", got, from, err)
	}
}

func TestRunUsage(t *testing.T) {
	f := setup(t)
	f.Live = fakeLive{{ID: "c1"}}
	first, second := chunk(2*time.Second, [2]int64{10, 1}, [2]int64{20, 2}), chunk(2*time.Second, [2]int64{30, 3})
	cut := len(chunk(2*time.Second, [2]int64{10, 1})) // after the first bucket
	ms := now.UnixMilli()
	var asked []msg.RunUsageRequest
	replies := []msg.RunUsageReply{
		{Parts: []msg.RunUsagePart{{StartAt: ms, Data: first[:cut]}}},
		{More: true, Parts: []msg.RunUsagePart{{StartAt: ms, Offset: cut, Data: first[cut:]}}},
		{Parts: []msg.RunUsagePart{{Chunk: 1, StartAt: ms + 4000, Data: second}}},
	}
	f.Requester = fakeHub(func(_ string, data []byte) any {
		var req msg.RunUsageRequest
		_ = wire.Decode(data, &req)
		asked = append(asked, req)
		r := replies[0]
		replies = replies[1:]
		return r
	})
	read := func(since time.Time) []usage.Point {
		t.Helper()
		p, err := f.RunUsage(t.Context(), org, "r1", "e1", since)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := read(time.Time{}); len(p) != 1 {
		t.Fatalf("first read %+v", p)
	}
	// Goes on where it stopped, and ends with the run, not its last bucket.
	if p := read(time.Time{}); len(p) != 3 || p[2].CPUPercent != 30 || p[2].EndAt != ms+5000 {
		t.Fatalf("second read %+v", p)
	}
	if len(asked) != 3 || asked[1].Offset != cut || asked[2].Offset != len(first) {
		t.Errorf("asked %+v", asked)
	}
	// Complete: the daemon isn't asked again (the fake would panic).
	if p := read(now.Add(3 * time.Second)); len(p) != 2 {
		t.Errorf("since %+v", p)
	}
	for _, c := range [][3]string{{org, "r2", "e1"}, {org, "r1", "e2"}, {"other", "r1", "e1"}} {
		if _, err := f.RunUsage(t.Context(), c[0], c[1], c[2], time.Time{}); !errors.Is(err, ErrNotFound) {
			t.Errorf("%v: %v", c, err)
		}
	}
}

func TestAppendParts_Refuses(t *testing.T) {
	data := chunk(2*time.Second, [2]int64{10, 1})
	for name, parts := range map[string][]msg.RunUsagePart{
		"gap":       {{Offset: 3, Data: data}},
		"backwards": {{Chunk: 1, Data: data}, {Chunk: 0, Data: data}},
		"malformed": {{Data: []byte{9}}},
		"too long":  {{Data: append(data, make([]byte, maxRunChunkBytes)...)}},
	} {
		if got, err := appendParts(domain.RunUsageChunk{}, parts); err == nil {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
