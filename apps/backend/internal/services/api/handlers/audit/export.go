package audithandlers

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/services/api/auditlog"
)

// ExportInput binds GET /api/v1/orgs/{orgId}/audit-events/export: the list's
// filters, without paging.
type ExportInput struct {
	OrgID      string   `path:"orgId"`
	Actor      string   `query:"actor" doc:"only events by this user id"`
	Action     string   `query:"action" doc:"only actions starting with this prefix, e.g. 'task.' or 'member.update'"`
	TargetKind string   `query:"targetKind" doc:"only events on this kind of target (task, runner, member, ...)"`
	TargetIDs  []string `query:"targetId,explode" maxItems:"200" doc:"only events on these target ids; repeat it for one task's copies on several runners"`
}

// ExportOutput streams the CSV.
type ExportOutput struct {
	ContentType        string `header:"Content-Type"`
	ContentDisposition string `header:"Content-Disposition"`
	Body               func(huma.Context)
}

var csvHeader = []string{"time", "actor_kind", "actor_user_id", "actor_name", "actor_ip", "action", "target_kind", "target_id", "target_name", "details"}

func registerExport(api huma.API, deps Deps) {
	huma.Register(api, huma.Operation{
		OperationID: "audit-events-export",
		Method:      http.MethodGet,
		Path:        "/api/v1/orgs/{orgId}/audit-events/export",
		Summary:     "Export the audit log as CSV",
		Description: "Every event matching the filters, newest first, as CSV (one header row, details as JSON).",
		Tags:        []string{"audit"},
		Metadata: map[string]any{
			middleware.MetaPermissions: []string{"org.manage.audit"},
		},
		Responses: map[string]*huma.Response{
			"200": {Description: "CSV", Content: map[string]*huma.MediaType{"text/csv": {Schema: &huma.Schema{Type: "string"}}}},
		},
	}, func(ctx context.Context, in *ExportInput) (*ExportOutput, error) {
		f := domain.AuditEventFilter{
			ActorUserID:  in.Actor,
			ActionPrefix: in.Action,
			TargetKind:   in.TargetKind,
			TargetIDs:    in.TargetIDs,
			Limit:        auditlog.MaxPageSize,
		}
		// The first page is read up front, so a failure still gets a status.
		events, next, err := deps.Service.List(ctx, in.OrgID, f)
		if err != nil {
			return nil, listError(err)
		}
		return &ExportOutput{
			ContentType:        "text/csv; charset=utf-8",
			ContentDisposition: `attachment; filename="audit-log.csv"`,
			Body: func(hctx huma.Context) {
				ctx := hctx.Context()
				w := bufio.NewWriter(hctx.BodyWriter())
				_ = writeCSVRow(w, csvHeader)
				for {
					names := actorNames(ctx, deps.Users, events)
					for _, e := range events {
						_ = writeCSVRow(w, csvRow(e, names[e.ActorUserID]))
					}
					if w.Flush() != nil || next == "" {
						return
					}
					f.Before = next
					// A failure past the first page can only end the stream
					// early: the status is already sent.
					if events, next, err = deps.Service.List(ctx, in.OrgID, f); err != nil {
						return
					}
				}
			},
		}, nil
	})
}

func csvRow(e domain.AuditEvent, actorName string) []string {
	details := ""
	if len(e.Details) > 0 {
		b, _ := json.Marshal(e.Details)
		details = string(b)
	}
	row := []string{
		e.At.UTC().Format(time.RFC3339), string(e.ActorKind), e.ActorUserID, actorName, e.ActorIP,
		e.Action, e.TargetKind, e.TargetID, e.TargetName, details,
	}
	for i, v := range row {
		row[i] = defuseFormula(v)
	}
	return row
}

// writeCSVRow writes one CSV record with every field quoted. encoding/csv
// leaves a field with a ";" bare, and Excel in a ";"-separator locale splits
// it there, so its second piece could start a formula defuseFormula never saw.
func writeCSVRow(w io.Writer, row []string) error {
	var b strings.Builder
	for i, v := range row {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('"')
		b.WriteString(strings.ReplaceAll(v, `"`, `""`))
		b.WriteByte('"')
	}
	b.WriteString("\r\n")
	_, err := io.WriteString(w, b.String())
	return err
}

// defuseFormula keeps a spreadsheet from running a cell as a formula: names
// and details are user input, so one starting with = + - @ (or a tab or
// carriage return) gets a leading apostrophe.
func defuseFormula(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}
