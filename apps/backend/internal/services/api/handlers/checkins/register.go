package checkinshandlers

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/runwisp/station-backend/internal/auth/middleware"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/httpx"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/services/api/checkinmgmt"
)

// Deps is what the handlers need.
type Deps struct {
	Service *checkinmgmt.Service
}

// The one order each list pages in.
const (
	listSort  = "need.asc"
	pingsSort = "at.desc"
)

func perms(p string) map[string]any {
	return map[string]any{middleware.MetaPermissions: []string{p}, middleware.MetaRequireActiveOrg: true}
}

// Register mounts the /api/v1/orgs/{orgId}/check-ins operations.
func Register(api huma.API, deps Deps) {
	const tag = "check-ins"
	read, edit, del := perms("checkins.read"), perms("checkins.manage.edit"), perms("checkins.manage.delete")

	huma.Register(api, huma.Operation{
		OperationID: "check-ins-list", Method: http.MethodGet, Path: "/api/v1/orgs/{orgId}/check-ins",
		Summary: "List check-ins", Description: "Most in need of attention first.",
		Tags: []string{tag}, Metadata: read,
	}, deps.list)

	huma.Register(api, huma.Operation{
		OperationID: "check-ins-create", Method: http.MethodPost, Path: "/api/v1/orgs/{orgId}/check-ins",
		Summary: "Set up check-ins",
		Description: "Creates them ahead of their first ping. One that exists keeps its settings, " +
			"and takes the schedule only when it has none.",
		Tags: []string{tag}, Metadata: edit, DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *CreateInput) (*emptyOutput, error) {
		set := make(map[string]checkinmgmt.Settings, len(in.Body.CheckIns))
		for _, c := range in.Body.CheckIns {
			set[c.Name] = checkinmgmt.Settings{Cron: c.Cron, Timezone: c.Timezone}
		}
		return &emptyOutput{}, mapErr(deps.Service.Create(ctx, in.OrgID, set))
	})

	huma.Register(api, huma.Operation{
		OperationID: "check-ins-get", Method: http.MethodGet, Path: "/api/v1/orgs/{orgId}/check-ins/{name}",
		Summary: "Get a check-in", Tags: []string{tag}, Metadata: read,
	}, func(ctx context.Context, in *GetInput) (*GetOutput, error) {
		d, err := deps.Service.Get(ctx, in.OrgID, in.Name, in.Machine)
		if err != nil {
			return nil, mapErr(err)
		}
		return &GetOutput{Body: toDetailDTO(d)}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "check-ins-put", Method: http.MethodPut, Path: "/api/v1/orgs/{orgId}/check-ins/{name}",
		Summary: "Create or replace a check-in", Description: "Declares a check-in ahead of its first ping, or replaces its settings.",
		Tags: []string{tag}, Metadata: edit,
	}, func(ctx context.Context, in *PutInput) (*SavedOutput, error) {
		return saved(deps.Service.Put(ctx, in.OrgID, in.Name, checkinmgmt.Settings{
			Cron: in.Body.Cron, Timezone: in.Body.Timezone,
			Late: time.Duration(in.Body.LateSeconds) * time.Second, Disabled: in.Body.Disabled,
		}))
	})

	huma.Register(api, huma.Operation{
		OperationID: "check-ins-patch", Method: http.MethodPatch, Path: "/api/v1/orgs/{orgId}/check-ins/{name}",
		Summary: "Update a check-in", Description: "Changes the given settings. A new schedule, like enabling, counts from now on.",
		Tags: []string{tag}, Metadata: edit,
	}, func(ctx context.Context, in *PatchInput) (*SavedOutput, error) {
		e := checkinmgmt.Edit{Cron: in.Body.Cron, Timezone: in.Body.Timezone, Disabled: in.Body.Disabled}
		if in.Body.LateSeconds != nil {
			e.Late = new(time.Duration(*in.Body.LateSeconds) * time.Second)
		}
		return saved(deps.Service.Patch(ctx, in.OrgID, in.Name, e))
	})

	huma.Register(api, huma.Operation{
		OperationID: "check-ins-delete", Method: http.MethodDelete, Path: "/api/v1/orgs/{orgId}/check-ins/{name}",
		Summary: "Delete a check-in", Description: "Deletes it with its ping history. A machine that pings it again creates it anew.",
		Tags: []string{tag}, Metadata: del, DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *NameInput) (*emptyOutput, error) {
		return &emptyOutput{}, mapErr(deps.Service.Delete(ctx, in.OrgID, in.Name))
	})

	huma.Register(api, huma.Operation{
		OperationID: "check-ins-pings", Method: http.MethodGet, Path: "/api/v1/orgs/{orgId}/check-ins/{name}/pings",
		Summary: "List a check-in's pings", Description: "Newest first, missed ones included (no exit code).",
		Tags: []string{tag}, Metadata: read,
	}, deps.pings)

	huma.Register(api, huma.Operation{
		OperationID: "check-ins-remove-machines", Method: http.MethodPost, Path: "/api/v1/orgs/{orgId}/check-ins/{name}/remove-machines",
		Summary:     "Remove machines from a check-in",
		Description: "Stops expecting their pings. The history stays, and a machine that pings again is back.",
		Tags:        []string{tag}, Metadata: edit, DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *MachinesInput) (*emptyOutput, error) {
		return &emptyOutput{}, mapErr(deps.Service.RemoveMachines(ctx, in.OrgID, in.Name, in.Body.Machines))
	})

	huma.Register(api, huma.Operation{
		OperationID: "check-in-machines-remove", Method: http.MethodDelete, Path: "/api/v1/orgs/{orgId}/check-in-machines/{machine}",
		Summary: "Remove a machine", Description: "Stops expecting the machine on every check-in. It is back once it pings again.",
		Tags: []string{tag}, Metadata: edit, DefaultStatus: http.StatusNoContent,
	}, func(ctx context.Context, in *MachineInput) (*emptyOutput, error) {
		return &emptyOutput{}, mapErr(deps.Service.RemoveMachines(ctx, in.OrgID, "", []string{in.Machine}))
	})

	keyOut := func(k domain.PingKeys) *PingKeyOutput {
		out := &PingKeyOutput{}
		out.Body.Key = k.Current
		if !k.OldUntil.IsZero() {
			out.Body.OldKeyExpiresAt = &k.OldUntil
		}
		return out
	}
	huma.Register(api, huma.Operation{
		OperationID: "ping-key-get", Method: http.MethodGet, Path: "/api/v1/orgs/{orgId}/ping-key",
		Summary: "Get the ping key", Description: "The key in the org's ping URL, created on first use. It can only send pings.",
		Tags: []string{tag}, Metadata: edit,
	}, func(ctx context.Context, in *orgInput) (*PingKeyOutput, error) {
		k, err := deps.Service.PingKey(ctx, in.OrgID)
		if err != nil {
			return nil, err
		}
		return keyOut(k), nil
	})
	huma.Register(api, huma.Operation{
		OperationID: "ping-key-rotate", Method: http.MethodPost, Path: "/api/v1/orgs/{orgId}/ping-key/rotate",
		Summary: "Rotate the ping key", Description: "Replaces the ping key. The old one keeps working for 7 days.",
		Tags: []string{tag}, Metadata: perms("checkins.manage.key"),
	}, func(ctx context.Context, in *orgInput) (*PingKeyOutput, error) {
		k, err := deps.Service.RotatePingKey(ctx, in.OrgID)
		if err != nil {
			return nil, err
		}
		return keyOut(k), nil
	})
}

func (deps Deps) list(ctx context.Context, in *ListInput) (*ListOutput, error) {
	var after *domain.CheckInRow
	if in.After != "" {
		after = &domain.CheckInRow{}
		if err := pagecursor.Decode(in.After, listSort, &after.Rank, &after.Name); err != nil {
			return nil, huma.Error400BadRequest("invalid cursor")
		}
	}
	l, err := deps.Service.List(ctx, in.OrgID, domain.CheckInFilter{
		Q: strings.ToLower(strings.TrimSpace(in.Q)), Machine: in.Machine, OldKey: in.OldKey, Names: in.Names,
	}, after, in.Limit)
	if err != nil {
		return nil, err
	}
	out := &ListOutput{}
	b := &out.Body
	b.CheckIns = make([]CheckInDTO, len(l.Rows))
	for i, r := range l.Rows {
		b.CheckIns[i] = toCheckInDTO(r)
	}
	b.MachineCount, b.MachineMatches, b.DownMachineCount = l.Machines, l.Matches, l.DownTotal
	b.DownMachines = make([]DownMachineDTO, len(l.Down))
	for i, m := range l.Down {
		b.DownMachines[i] = DownMachineDTO{Machine: m.Host, LastPingAt: m.LastPing, Missed: m.Missed, CheckIns: m.Of}
	}
	if l.OldKeyUntil != nil {
		b.OldKey = &OldKeyDTO{Machines: l.OldKeyMachines, Until: *l.OldKeyUntil}
	}
	if l.Next != nil {
		b.NextCursor = pagecursor.Encode(listSort, l.Next.Rank, l.Next.Name)
	}
	if after == nil {
		b.SetTotal(l.Total)
	}
	return out, nil
}

func (deps Deps) pings(ctx context.Context, in *PingsInput) (*PingsOutput, error) {
	f := domain.CheckInPingFilter{Host: in.Machine, Bad: in.Bad, From: in.From, To: in.To}
	if in.After != "" {
		var err error
		if f.BeforeAt, f.BeforeHost, err = pagecursor.DecodeAt(in.After, pingsSort); err != nil {
			return nil, huma.Error400BadRequest("invalid cursor")
		}
	}
	ps, err := deps.Service.Pings(ctx, in.OrgID, in.Name, f, in.Limit+1)
	if err != nil {
		return nil, mapErr(err)
	}
	out := &PingsOutput{}
	ps, more := pagecursor.Trim(ps, in.Limit)
	if more {
		last := ps[len(ps)-1]
		out.Body.NextCursor = pagecursor.EncodeAt(pingsSort, last.At, last.Host)
	}
	out.Body.Pings = toPingDTOs(ps)
	return out, nil
}

func saved(r checkinmgmt.Row, err error) (*SavedOutput, error) {
	if err != nil {
		return nil, mapErr(err)
	}
	return &SavedOutput{Body: toCheckInDTO(r)}, nil
}

func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, checkinmgmt.ErrNotFound):
		return huma.Error404NotFound("Check-in not found.")
	case errors.Is(err, checkinmgmt.ErrInvalidName):
		return huma.Error400BadRequest("Check-in name: " + httpx.ErrDetail(err, checkinmgmt.ErrInvalidName) + ".")
	case errors.Is(err, checkinmgmt.ErrInvalid):
		return huma.Error400BadRequest(capitalize(httpx.ErrDetail(err, checkinmgmt.ErrInvalid)) + ".")
	case errors.Is(err, checkinmgmt.ErrLimit):
		return huma.Error403Forbidden("Too many check-ins: " + httpx.ErrDetail(err, checkinmgmt.ErrLimit) + ".")
	default:
		return err
	}
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
