package runshandlers

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/domain"
)

// SummaryInput binds GET .../executions/summary (org-wide, no parameters).
type SummaryInput struct {
	OrgID string `path:"orgId"`
}

// ExecutionSummaryDTO is the dashboard run-health rollup. SuccessRate is
// succeeded/(succeeded+failed) in [0,1], or null when no run has finished
// either way (so the widget can show a dash rather than a misleading 0%).
type RunSummaryDTO struct {
	WindowHours          int          `json:"windowHours" doc:"total, succeeded, failed, successRate, lastFailureAt and avgSuccessDurationMs cover runs enqueued in the last windowHours; active and pending are all-time"`
	Total                int64        `json:"total"`
	Succeeded            int64        `json:"succeeded"`
	Failed               int64        `json:"failed"`
	Active               int64        `json:"active" doc:"dispatched + running + stopping"`
	Pending              int64        `json:"pending"`
	SuccessRate          *float64     `json:"successRate,omitempty"`
	LastFailureAt        *time.Time   `json:"lastFailureAt,omitempty"`
	AvgSuccessDurationMs *int64       `json:"avgSuccessDurationMs,omitempty"`
	Hours                []RunHourDTO `json:"hours" doc:"24 consecutive UTC hours, oldest first, the last one the current (partial) hour. A run counts in the hour it started, or was enqueued if it has not started yet."`
}

// RunHourDTO is one bar of the dashboard's 24h chart.
type RunHourDTO struct {
	Start     time.Time `json:"start" doc:"the hour's start (UTC)"`
	Succeeded int64     `json:"succeeded"`
	Failed    int64     `json:"failed" doc:"err + timeout + crashed"`
	Other     int64     `json:"other" doc:"every other run: stopped, skipped, pending or in flight"`
}

// SummaryOutput wraps the rollup.
type SummaryOutput struct {
	Body struct {
		Summary RunSummaryDTO `json:"summary"`
	}
}

func registerSummary(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "runs-summary",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/runs/summary",
		Summary:     "Get an org-wide run-health rollup",
		Description: "Counts runs by outcome bucket (succeeded/failed/active/pending) with the success rate, most-recent failure time, and mean successful-run duration. Outcome counts cover the last windowHours; active and pending are all-time. A single aggregate read powering the dashboard summary widget.",
		Tags:        []string{"runs"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"tasks.read"},
		},
	}, func(ctx context.Context, in *SummaryInput) (*SummaryOutput, error) {
		summary, err := deps.Service.SummarizeExecutions(ctx, in.OrgID)
		if err != nil {
			return nil, mapErr(err)
		}
		dto := RunSummaryDTO{
			WindowHours:          int(domain.ExecutionSummaryWindow.Hours()),
			Total:                summary.Total,
			Succeeded:            summary.Succeeded,
			Failed:               summary.Failed,
			Active:               summary.Active,
			Pending:              summary.Pending,
			LastFailureAt:        summary.LastFailureAt,
			AvgSuccessDurationMs: summary.AvgSuccessDurationMs,
			Hours:                make([]RunHourDTO, len(summary.Hours)),
		}
		for i, h := range summary.Hours {
			dto.Hours[i] = RunHourDTO{Start: h.Start, Succeeded: h.Succeeded, Failed: h.Failed, Other: h.Other}
		}
		if decided := summary.Succeeded + summary.Failed; decided > 0 {
			rate := float64(summary.Succeeded) / float64(decided)
			dto.SuccessRate = &rate
		}
		out := &SummaryOutput{}
		out.Body.Summary = dto
		return out, nil
	})
}
