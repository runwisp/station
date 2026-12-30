package usagemgmt

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/usage"
)

const (
	// manyRunners is where reading gets expensive. A read of more shows what is
	// stored, up to 10 minutes behind, and not what their daemons are still
	// filling; in hours at the finest for a day; and the same answer for a while.
	manyRunners = 20
	// maxLines is how many tasks each order (CPU, memory, peak) has in a Usage,
	// the rest summed as other.
	maxLines = 100
	// minCoverage is how much of the current period's measured time the one before
	// needs for the two to be compared.
	minCoverage = 0.9
)

// Kinds of a Line that isn't a task's (those have domain.TaskKind, or "" for a
// task that isn't in the station).
const (
	KindRunner  = "runner"
	KindRunWisp = "runwisp"
	KindOther   = "other"
)

// Query picks what a Usage covers: one runner, some tasks, or the whole org.
type Query struct {
	OrgID, RunnerID string
	TaskIDs         []string
	Range           usage.Range
	Loc             *time.Location
	// Scope is the tasks the caller may read, and SeesRunner whether they may read
	// a runner. What they may not is summed as other, or left out.
	Scope      *domain.TaskScope
	SeesRunner func(runnerID string) bool
}

// Usage is what was used in a range.
type Usage struct {
	// Edges (Unix ms): cell i goes from Edges[i] to Edges[i+1]. Until is how far
	// into them the range goes: now, or an offline runner's last report.
	Edges []int64
	Until int64
	// Machine is every runner of the range together, nil when the caller may see
	// none of them.
	Machine *Line
	// Runners is each of them, for a Query of the whole org.
	Runners []Line
	// Tasks has the most expensive first.
	Tasks []Line
	// NeedsUpgrade: there is nothing because the runner's daemons are too old.
	NeedsUpgrade bool
	// MaxAge is how long the answer is good for, 0 when it is of right now.
	MaxAge time.Duration
}

// Line is what a runner or task used, cell by cell. Seconds, CoreSeconds and
// MemoryTotal are only set for runners.
type Line struct {
	Key, Kind, TaskID, RunnerID, Name string
	Seconds, CoreSeconds, MemoryTotal usage.List
	usage.Use
	Total Figures
	// Previous is the range before, nil when that can't be compared.
	Previous *Figures
}

// Figures is a Line's sum.
type Figures struct{ CPUMs, MemoryKiBSeconds, PeakKiB, Runs int64 }

func figures(u *usage.Use) Figures {
	if u == nil {
		return Figures{}
	}
	f := Figures{CPUMs: u.CPU.Sum(), MemoryKiBSeconds: u.Memory.Sum(), Runs: u.Runs.Sum()}
	if len(u.Peak) > 0 {
		f.PeakKiB = slices.Max(u.Peak)
	}
	return f
}

// read reads the usage of runners, and of tasks unless there are none. Daemons
// that are online are asked for the minutes they haven't reported yet; when one
// doesn't answer, what is stored is shown.
func (s *Service) read(ctx context.Context, q Query, runners []string, tasks []domain.Task) (Usage, error) {
	now := s.Clock.Now()
	var err error
	fresh, live, upgrade := s.openReports(ctx, q, runners, now)
	whole := q.RunnerID == "" && len(q.TaskIDs) == 0
	if len(runners) == 1 && !live && !whole {
		if now, err = s.lastReport(ctx, q.OrgID, runners[0], now); err != nil {
			return Usage{}, err
		}
	}
	many := len(runners) > manyRunners
	coarse := whole || many
	if whole {
		runners = nil // all of them; the list only says who to ask
	}
	grid := usage.NewGrid(q.Range.Edges(now, q.Loc, coarse))
	span := q.Range.Span().Milliseconds()
	before := usage.NewGrid([]int64{grid.Edges[0] - span, now.UnixMilli() - span})
	out := Usage{Edges: grid.Edges, Until: now.UnixMilli(), Runners: []Line{}, Tasks: []Line{}}
	err = core.WithRepo(ctx, s.Repo, q.OrgID, func(repo Repo) error {
		if err := fill(ctx, repo, grid, runners, totalsFor(q.Range, coarse), fresh); err != nil {
			return err
		}
		if q.Range < usage.Year { // the year before isn't kept
			if err := fill(ctx, repo, before, runners, totalsFor(max(q.Range, usage.Day), true), nil); err != nil {
				return err
			}
		}
		if tasks == nil {
			var err error
			if tasks, err = namedTasks(ctx, repo, grid); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Usage{}, err
	}
	addLines(&out, q, grid, before, tasks, whole)
	if len(grid.Runners) > 0 {
		out.MaxAge = maxAge(q.Range, many)
	}
	out.NeedsUpgrade = upgrade && len(grid.Runners) == 0
	return out, nil
}

// totalsFor is the longest buckets that are fine enough for r, nil for minutes.
// The previous period of an hour is minutes too.
func totalsFor(r usage.Range, coarse bool) *usage.Totals {
	switch {
	case r <= usage.Hour, r <= usage.Day && !coarse:
		return nil
	case r <= usage.Week, r <= usage.Month && !coarse:
		return &usage.Hourly
	}
	return &usage.Daily
}

// covered returns the runners q reads, and its tasks (nil: all of theirs).
func (s *Service) covered(ctx context.Context, q Query) (runners []string, tasks []domain.Task, err error) {
	err = core.WithRepo(ctx, s.Repo, q.OrgID, func(repo Repo) (err error) {
		switch {
		case len(q.TaskIDs) > 0:
			if tasks, err = repo.UsageTasks(ctx, q.TaskIDs, nil, nil); err != nil {
				return err
			}
			tasks = slices.DeleteFunc(tasks, func(t domain.Task) bool { return !q.Scope.Allows(t.ID, t.RunnerID) })
			if len(tasks) == 0 {
				return ErrNotFound
			}
			for _, t := range tasks {
				runners = append(runners, t.RunnerID)
			}
			slices.Sort(runners)
			runners = slices.Compact(runners)
		case q.RunnerID != "":
			runners = []string{q.RunnerID}
			_, err = repo.GetRunnerByID(ctx, q.RunnerID)
		default:
			runners, err = repo.RunnerIDs(ctx)
		}
		return err
	})
	return runners, tasks, core.NotFoundAs(err, ErrNotFound)
}

// openReport is what a daemon measured and hasn't reported yet.
type openReport struct {
	runner string
	block
}

// openReports asks the daemons of runners for it, when q's cells are short enough
// to tell. live: one of them is online. upgrade: some are, and all too old.
func (s *Service) openReports(ctx context.Context, q Query, runners []string, now time.Time) (out []openReport, live, upgrade bool) {
	type daemon struct{ runner, conn string }
	var ask []daemon
	for _, id := range runners {
		for _, c := range s.Live.ListForOrg(q.OrgID, id) {
			live = true
			if ok, _ := c.Feature(domain.FeatureUsageReport); ok {
				ask = append(ask, daemon{id, c.ID})
			}
		}
	}
	upgrade = live && len(ask) == 0
	if q.Range > usage.Day || len(ask) > manyRunners {
		return nil, live, upgrade
	}
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	for _, d := range ask {
		wg.Go(func() {
			var reply msg.UsageCurrentReply
			err := s.ask(ctx, msg.TopicReqUsageCurrent, msg.UsageCurrentRequest{ConnectionID: d.conn}, &reply)
			if err == nil && reply.Error != "" {
				err = errors.New(reply.Error)
			}
			var b block
			if err == nil {
				b, err = reportBlock(reply.Report, now)
			}
			if err != nil {
				s.Logger.Debug("usagemgmt: no open report", "orgId", q.OrgID, "runnerId", d.runner, "err", err)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			out = append(out, openReport{d.runner, b})
		})
	}
	wg.Wait()
	return out, live, upgrade
}

// lastReport is when an offline runner's last report ends, now for one that never
// reported.
func (s *Service) lastReport(ctx context.Context, orgID, runnerID string, now time.Time) (time.Time, error) {
	return core.Query(ctx, s.Repo, orgID, func(repo Repo) (time.Time, error) {
		row, rolled, err := repo.LastUsage(ctx, runnerID)
		if err != nil {
			return now, err
		}
		end := rolled
		if row.Data != nil {
			b, err := usage.DecodeBlock(row.Data)
			if err != nil {
				return now, err
			}
			end = time.UnixMilli(row.StartAt).Truncate(time.Minute).Add(time.Duration(len(b.Seconds)) * time.Minute).UnixMilli()
		}
		if end == 0 || end > now.UnixMilli() {
			return now, nil
		}
		return time.UnixMilli(end - 1), nil // in the last cell, not the one after it
	})
}

// fill adds the stored rows of runners (nil: all) to grid, from the totals t or
// the minutes, and the open reports that weren't stored meanwhile.
func fill(ctx context.Context, repo Repo, grid *usage.Grid, runners []string, t *usage.Totals, fresh []openReport) error {
	f := domain.UsageFilter{RunnerIDs: runners, From: grid.Edges[0], To: grid.Edges[len(grid.Edges)-1]}
	if t != nil {
		f.BucketHours, f.MaxRow = int(t.Bucket.Hours()), t.MaxRow()
	}
	rows, err := repo.ReadUsage(ctx, f)
	if err != nil {
		return err
	}
	type report struct {
		runner string
		start  int64
	}
	stored := map[report]bool{}
	for _, row := range rows {
		b, err := usage.DecodeBlock(row.Data)
		if err != nil {
			return err
		}
		cell := time.Duration(row.BucketHours) * time.Hour
		if cell == 0 {
			cell = time.Minute
			stored[report{row.RunnerID, row.StartAt}] = true
		}
		grid.Fill(row.RunnerID, row.StartAt, cell, b)
	}
	for _, r := range fresh {
		if !stored[report{r.runner, r.Start}] {
			grid.Fill(r.runner, r.Start, time.Minute, r.Block)
		}
	}
	return nil
}

// namedTasks looks up the tasks of a grid.
func namedTasks(ctx context.Context, repo Repo, g *usage.Grid) ([]domain.Task, error) {
	var ids, runners, names []string
	for runner, b := range g.Runners {
		runners = append(runners, runner)
		for key := range b.Series {
			if id, ok := strings.CutPrefix(key, usage.TaskID); ok {
				ids = append(ids, id)
			} else if name, ok := strings.CutPrefix(key, usage.TaskName); ok {
				names = append(names, name)
			}
		}
	}
	return repo.UsageTasks(ctx, ids, runners, names)
}

// addLines turns grids into the lines the caller may see.
func addLines(out *Usage, q Query, grid, before *usage.Grid, tasks []domain.Task, whole bool) {
	type taskKey struct{ runner, series string }
	known := map[taskKey]domain.Task{}
	for _, t := range tasks {
		known[taskKey{t.RunnerID, usage.TaskID + t.ID}] = t
		known[taskKey{t.RunnerID, usage.TaskName + t.Name}] = t
	}
	lines := map[string]*Line{}
	// add sums part and its previous period into the line of l.Key. Without a
	// previous period of one part, the sum has none either.
	add := func(l Line, part, prev *usage.Use, comparable bool) {
		sum := lines[l.Key]
		if sum == nil {
			sum = &l
			sum.Previous = &Figures{}
			lines[l.Key] = sum
		}
		sum.Use.Add(*part, nil)
		if !comparable {
			sum.Previous = nil
		}
		if p := figures(prev); sum.Previous != nil {
			sum.Previous.CPUMs += p.CPUMs
			sum.Previous.MemoryKiBSeconds += p.MemoryKiBSeconds
			sum.Previous.Runs += p.Runs
			sum.Previous.PeakKiB = max(sum.Previous.PeakKiB, p.PeakKiB)
		}
	}
	covers := func(before, now *usage.Block) bool {
		return before != nil && float64(before.Seconds.Sum()) >= minCoverage*float64(now.Seconds.Sum())
	}
	var machine, machineBefore usage.Block
	sees := false
	for runner, b := range grid.Runners {
		prev := before.Runners[runner]
		comparable := covers(prev, b)
		if prev == nil {
			prev = &usage.Block{}
		}
		if q.SeesRunner(runner) {
			sees = true
			machine.Add(*b, nil)
			machineBefore.Add(*prev, nil)
			if whole {
				l := Line{Key: "runner:" + runner, Kind: KindRunner, RunnerID: runner, Name: runner}
				l.Seconds, l.CoreSeconds, l.MemoryTotal = b.Seconds, b.CoreSeconds, b.MemoryTotal
				add(l, b.Use(usage.Host), prev.Series[usage.Host], comparable)
			}
		}
		for series, u := range b.Series {
			if series == usage.Host {
				continue
			}
			l := Line{Key: KindOther, Kind: KindOther}
			t, ok := known[taskKey{runner, series}]
			name, named := strings.CutPrefix(series, usage.TaskName)
			switch {
			case ok && q.Scope.Allows(t.ID, runner):
				l = Line{Key: "task:" + t.ID, Kind: cmp.Or(string(t.Kind), string(domain.KindTask)), TaskID: t.ID, RunnerID: runner, Name: t.DisplayName}
			case len(q.TaskIDs) > 0:
				continue
			case series == usage.RunWisp && q.SeesRunner(runner):
				l = Line{Key: KindRunWisp, Kind: KindRunWisp}
			case !ok && named && q.Scope.Allows("", runner):
				l = Line{Key: "name:" + runner + ":" + name, RunnerID: runner, Name: name}
			}
			add(l, u, prev.Series[series], comparable)
		}
	}
	if sees {
		l := Line{
			Key: KindRunner, Kind: KindRunner, Use: *machine.Use(usage.Host),
			Seconds: machine.Seconds, CoreSeconds: machine.CoreSeconds, MemoryTotal: machine.MemoryTotal,
		}
		l.Total = figures(&l.Use)
		if covers(&machineBefore, &machine) {
			l.Previous = new(figures(machineBefore.Series[usage.Host]))
		}
		out.Machine = &l
	}
	for _, l := range lines {
		l.Total = figures(&l.Use)
		if l.Kind == KindRunner {
			out.Runners = append(out.Runners, *l)
		} else {
			out.Tasks = append(out.Tasks, *l)
		}
	}
	byCPU := func(a, b Line) int {
		return cmp.Or(cmp.Compare(b.Total.CPUMs, a.Total.CPUMs), cmp.Compare(b.Total.MemoryKiBSeconds, a.Total.MemoryKiBSeconds), cmp.Compare(a.Key, b.Key))
	}
	slices.SortFunc(out.Runners, byCPU)
	out.Tasks = foldLines(out.Tasks)
	slices.SortFunc(out.Tasks, byCPU)
}

// foldLines sums the tasks that are in none of the orders' first maxLines.
func foldLines(lines []Line) []Line {
	if len(lines) <= maxLines {
		return lines
	}
	keep := map[string]bool{KindRunWisp: true, KindOther: true}
	for _, by := range []func(Figures) int64{
		func(f Figures) int64 { return f.CPUMs },
		func(f Figures) int64 { return f.MemoryKiBSeconds },
		func(f Figures) int64 { return f.PeakKiB },
	} {
		slices.SortFunc(lines, func(a, b Line) int {
			return cmp.Or(cmp.Compare(by(b.Total), by(a.Total)), cmp.Compare(a.Key, b.Key))
		})
		for _, l := range lines[:maxLines] {
			keep[l.Key] = true
		}
	}
	other := Line{Key: KindOther, Kind: KindOther}
	out := lines[:0]
	for _, l := range lines {
		if keep[l.Key] && l.Kind != KindOther {
			out = append(out, l)
			continue
		}
		other.Use.Add(l.Use, nil)
	}
	other.Total = figures(&other.Use)
	return append(out, other)
}

// maxRunsRanked is how many of the latest runs a ranking looks at.
const maxRunsRanked = 20_000

// Runs ranks the finished runs of q's range by what they used. from is when the
// oldest one looked at was created, zero when that is all of them.
func (s *Service) Runs(ctx context.Context, q Query, sort domain.RunUseSort, limit int) (runs []domain.RunUse, from time.Time, err error) {
	err = core.WithRepo(ctx, s.Repo, q.OrgID, func(repo Repo) error {
		runs, from, err = repo.ListRunUse(ctx, domain.RunUseFilter{
			RunnerID: q.RunnerID, TaskIDs: q.TaskIDs, Scope: q.Scope,
			Since: s.Clock.Now().Add(-q.Range.Span()), Sort: sort, Limit: limit, Newest: maxRunsRanked,
		})
		return err
	})
	return runs, from, err
}
