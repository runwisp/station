// Package usagehandlers serves what runs, tasks and machines used of CPU and memory.
package usagehandlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/cron"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/rbac"
	"github.com/runwisp/station-backend/internal/services/api/usagemgmt"
	"github.com/runwisp/station-backend/internal/usage"
)

// Deps is what the handlers need.
type Deps struct {
	Service *usagemgmt.Service
}

type runInput struct {
	OrgID       string    `path:"orgId"`
	RunnerID    string    `path:"runnerId"`
	ExecutionID string    `path:"runId"`
	Since       time.Time `query:"since" doc:"Only what was measured after this time."`
}

type runOutput struct {
	Body struct {
		Points []UsagePointDTO `json:"points"`
	}
}

// UsagePointDTO is a stretch of a run.
type UsagePointDTO struct {
	StartAt     int64   `json:"startAt" doc:"Unix ms, on the runner's clock"`
	EndAt       int64   `json:"endAt" doc:"Unix ms, on the runner's clock"`
	CPUPercent  float64 `json:"cpuPercent" doc:"Average CPU use, 100 being every core of the machine"`
	MemoryBytes int64   `json:"memoryBytes" doc:"Highest resident memory"`
}

// UseFilter is what both usage endpoints can be narrowed to. Exported because huma
// skips the parameters of an anonymous field whose type is unexported.
type UseFilter struct {
	OrgID    string   `path:"orgId"`
	Hours    int      `query:"hours" enum:"1,24,168,720,2160,8760" default:"24" doc:"How far back to go"`
	RunnerID string   `query:"runnerId" doc:"Only this runner"`
	TaskIDs  []string `query:"taskId,explode" maxItems:"200" doc:"Only these tasks; repeat it for one task's copies on several runners"`
}

type useInput struct {
	UseFilter
	TimeZone string `query:"tz" maxLength:"64" default:"UTC" doc:"IANA name of the time zone days start in"`
}

type useOutput struct {
	CacheControl string `header:"Cache-Control"`
	Vary         string `header:"Vary"`
	Body         UseDTO
}

// UseDTO is what tasks and runners used over a time.
type UseDTO struct {
	Edges        []int64        `json:"edges" doc:"Unix ms. Cell i of every list goes from edges[i] to edges[i+1]"`
	Until        int64          `json:"until" doc:"Unix ms. How far the time goes: now, or the last report of an offline runner"`
	NeedsUpgrade bool           `json:"needsUpgrade" doc:"There is nothing, because the runner's daemons are too old to report it"`
	Machine      *UseRunnerDTO  `json:"machine,omitempty" doc:"The runners together, their whole machines. Absent without access to any"`
	Runners      []UseRunnerDTO `json:"runners" doc:"Each runner's whole machine, unless runnerId or taskId is set"`
	Tasks        []UseLineDTO   `json:"tasks" doc:"Up to about 300, the most CPU time first"`
}

// UseLineDTO is what one task used. What it used is all 0 in cells it didn't run in.
type UseLineDTO struct {
	Key              string        `json:"key" doc:"Unique in the response"`
	Kind             string        `json:"kind" enum:"task,service,runwisp,runner,other," doc:"runwisp: RunWisp itself. other: tasks that are deleted, that you have no access to, or past the limit, summed. Empty: a task that isn't in the station"`
	TaskID           string        `json:"taskId,omitempty"`
	RunnerID         string        `json:"runnerId,omitempty"`
	Name             string        `json:"name"`
	CPUMs            []int64       `json:"cpuMs" doc:"CPU time per cell"`
	MemoryKiBSeconds []int64       `json:"memoryKibSeconds" doc:"Memory times how long it was held, per cell"`
	PeakMemoryKiB    []int64       `json:"peakMemoryKib" doc:"The most memory at once, per cell"`
	Total            UseTotalsDTO  `json:"total"`
	Previous         *UseTotalsDTO `json:"previous,omitempty" doc:"The same time before. Absent when it wasn't measured in full"`
}

// UseTotalsDTO is a line's sum.
type UseTotalsDTO struct {
	CPUMs            int64 `json:"cpuMs"`
	MemoryKiBSeconds int64 `json:"memoryKibSeconds"`
	PeakKiB          int64 `json:"peakMemoryKib"`
	Runs             int64 `json:"runs" doc:"Runs that ended"`
}

// UseRunnerDTO is a line of a whole machine, with what it could have used.
type UseRunnerDTO struct {
	UseLineDTO
	Seconds               []int64 `json:"seconds" doc:"How much of each cell was measured"`
	CoreSeconds           []int64 `json:"coreSeconds" doc:"The machine's cores times seconds"`
	MemoryTotalKiBSeconds []int64 `json:"memoryTotalKibSeconds" doc:"The machine's memory times seconds"`
}

type useRunsInput struct {
	UseFilter
	Sort  string `query:"sort" enum:"cpu,memory,peak,latest" default:"cpu" doc:"What comes first: the most CPU time, memory times time, peak memory, or the latest"`
	Limit int    `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

type useRunsOutput struct {
	Body struct {
		Runs []UseRunDTO `json:"runs"`
		From *time.Time  `json:"from,omitempty" doc:"Runs before it were not looked at, because there are too many"`
	}
}

// UseRunDTO is what one finished run used.
type UseRunDTO struct {
	ID         string        `json:"id"`
	TaskID     string        `json:"taskId"`
	TaskName   string        `json:"taskName"`
	RunnerID   string        `json:"runnerId"`
	Number     int64         `json:"number"`
	Status     string        `json:"status"`
	StartedAt  *time.Time    `json:"startedAt,omitempty"`
	FinishedAt *time.Time    `json:"finishedAt,omitempty"`
	Use        UseFiguresDTO `json:"use"`
	Usual      UseFiguresDTO `json:"usual" doc:"The medians of the task's runs in this time"`
}

// UseFiguresDTO is what a run used.
type UseFiguresDTO struct {
	CPUMs            int64 `json:"cpuMs"`
	MemoryKiBSeconds int64 `json:"memoryKibSeconds" doc:"0 when the runner's daemon is too old to measure it"`
	PeakMemoryBytes  int64 `json:"peakMemoryBytes"`
}

func (f UseFilter) query(ctx context.Context) usagemgmt.Query {
	sess, _ := middleware.SessionFromContext(ctx)
	return usagemgmt.Query{
		OrgID: f.OrgID, RunnerID: f.RunnerID, TaskIDs: f.TaskIDs, Range: usage.Range(f.Hours),
		Scope: middleware.TaskScopeFrom(ctx),
		SeesRunner: func(id string) bool {
			return rbac.HasPermission(sess.Permissions, "runners.read") || rbac.HasPermission(sess.Permissions, "runners.["+id+"].read")
		},
	}
}

// Register mounts the usage operations.
func Register(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runs-usage", Method: http.MethodGet, Path: "/api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/usage",
		Summary:     "Get a run's CPU and memory history",
		Description: "Oldest first, up to about 1,000 points. Empty for a run that wasn't measured.",
		Tags:        []string{"runs"}, Metadata: middleware.Needs("tasks.read"),
	}, func(ctx context.Context, in *runInput) (*runOutput, error) {
		points, err := deps.Service.RunUsage(ctx, in.OrgID, in.RunnerID, in.ExecutionID, in.Since)
		if err != nil {
			return nil, mapErr(err, "Run not found.")
		}
		out := &runOutput{}
		out.Body.Points = httpx.MapSlice(points, func(p usage.Point) UsagePointDTO { return UsagePointDTO(p) })
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "usage-get", Method: http.MethodGet, Path: "/api/v1/orgs/{orgId}/usage",
		Summary: "Get the CPU time and memory tasks used",
		Description: "Per task, and per machine, up to a year back: in minutes for an hour, 15 minutes for a day (an hour " +
			"for the whole organization), 6 hours for 7 days, days for 30 and 90 days and weeks for a year. " +
			"Shell and agent runs are measured; containers and HTTP requests are not.",
		Tags: []string{"usage"}, Metadata: middleware.NeedsScoped("tasks.read"),
	}, func(ctx context.Context, in *useInput) (*useOutput, error) {
		q := in.query(ctx)
		var err error
		if q.Loc, err = cron.LoadZone(in.TimeZone); err != nil {
			return nil, huma.Error422UnprocessableEntity("Unknown time zone.")
		}
		u, err := deps.Service.Usage(ctx, q)
		if err != nil {
			return nil, mapErr(err, "Runner or task not found.")
		}
		out := &useOutput{Body: toUseDTO(u), Vary: "Cookie", CacheControl: "no-store"}
		if u.MaxAge > 0 {
			// Going back to a range then costs nothing. Vary keeps who is signed in apart;
			// with Authorization in it too, Chrome would reuse nothing.
			out.CacheControl = fmt.Sprintf("private, max-age=%d", int(u.MaxAge.Seconds()))
		}
		return out, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "usage-runs", Method: http.MethodGet, Path: "/api/v1/orgs/{orgId}/usage/runs",
		Summary:     "Rank finished runs by the CPU time or memory they used",
		Description: "Next to what is usual for their task. Looks at the latest 20,000 runs of the time at most.",
		Tags:        []string{"usage"}, Metadata: middleware.NeedsScoped("tasks.read"),
	}, func(ctx context.Context, in *useRunsInput) (*useRunsOutput, error) {
		runs, from, err := deps.Service.Runs(ctx, in.query(ctx), domain.RunUseSort(in.Sort), in.Limit)
		if err != nil {
			return nil, err
		}
		out := &useRunsOutput{}
		if !from.IsZero() {
			out.Body.From = &from
		}
		out.Body.Runs = httpx.MapSlice(runs, func(r domain.RunUse) UseRunDTO {
			return UseRunDTO{
				ID: r.ID, TaskID: r.TaskID, TaskName: r.TaskName, RunnerID: r.RunnerID, Number: r.Number, Status: string(r.Status),
				StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, Use: UseFiguresDTO(r.Use), Usual: UseFiguresDTO(r.Usual),
			}
		})
		return out, nil
	})
}

func toUseDTO(u usagemgmt.Usage) UseDTO {
	cells := len(u.Edges) - 1
	list := func(l usage.List) []int64 {
		out := make([]int64, cells)
		copy(out, l)
		return out
	}
	line := func(l usagemgmt.Line) UseLineDTO {
		short := func(l usage.List) []int64 { return list(usage.Rounded(l)) } // a sum has digits that say nothing
		dto := UseLineDTO{
			Key: l.Key, Kind: l.Kind, TaskID: l.TaskID, RunnerID: l.RunnerID, Name: l.Name,
			CPUMs: short(l.CPU), MemoryKiBSeconds: short(l.Memory), PeakMemoryKiB: short(l.Peak), Total: UseTotalsDTO(l.Total),
		}
		if l.Previous != nil {
			dto.Previous = new(UseTotalsDTO(*l.Previous))
		}
		return dto
	}
	runner := func(l usagemgmt.Line) UseRunnerDTO {
		return UseRunnerDTO{line(l), list(l.Seconds), list(l.CoreSeconds), list(l.MemoryTotal)}
	}
	out := UseDTO{
		Edges: u.Edges, Until: u.Until, NeedsUpgrade: u.NeedsUpgrade,
		Runners: httpx.MapSlice(u.Runners, runner), Tasks: httpx.MapSlice(u.Tasks, line),
	}
	if u.Machine != nil {
		out.Machine = new(runner(*u.Machine))
	}
	return out
}

func mapErr(err error, notFound string) error {
	if errors.Is(err, usagemgmt.ErrNotFound) {
		return huma.Error404NotFound(notFound)
	}
	return err
}
