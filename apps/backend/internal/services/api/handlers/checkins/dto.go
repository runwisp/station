// Package checkinshandlers exposes check-ins: the dashboard's REST endpoints
// under /api/v1/orgs/{orgId}/check-ins and the public ping URL jobs call.
package checkinshandlers

import (
	"time"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
	"github.com/runwisp/station-backend/internal/services/api/checkinmgmt"
)

// CheckInDTO is a check-in in the list.
type CheckInDTO struct {
	Name     string `json:"name"`
	State    string `json:"state" enum:"failed,missed,late,no_schedule,waiting,connected,ok,disabled" doc:"The worst of its machines'. waiting: never pinged; connected: only pinged off schedule so far"`
	Cron     string `json:"cron" doc:"When a ping is expected: a cron expression, or @every and a duration counted from the last ping; empty expects none"`
	Timezone string `json:"timezone" doc:"Time zone of cron; empty is UTC"`
	// LateSeconds is how late a ping may be, set by hand.
	LateSeconds int64 `json:"lateSeconds" doc:"How late a ping may be, set by hand; 0 is auto"`
	Disabled    bool  `json:"disabled" doc:"Pings are recorded, nothing alerts"`
	Machines    int   `json:"machines" doc:"Machines that ping it"`
	// Machine is set when there is one machine, and it names itself.
	Machine     string     `json:"machine" doc:"The machine's name when only one pings it"`
	Failed      int        `json:"failed" doc:"Machines whose last ping reported a failure"`
	Missed      int        `json:"missed" doc:"Machines that missed a ping, those in down aside"`
	Late        int        `json:"late" doc:"Machines past the expected time, still allowed"`
	Trouble     []string   `json:"trouble" doc:"The first machines counted in failed, missed and late"`
	Down        int        `json:"down" doc:"Machines that stopped pinging everything"`
	DownNames   []string   `json:"downNames" doc:"The first machines counted in down"`
	LastPingAt  *time.Time `json:"lastPingAt,omitempty" doc:"Latest ping; with a failed or missed machine, that machine's"`
	LastMachine string     `json:"lastMachine" doc:"The machine that sent it"`
	Since       *time.Time `json:"since,omitempty" doc:"When a machine last failed or missed a ping, while one still needs attention"`
	NextAt      *time.Time `json:"nextAt,omitempty" doc:"Next expected ping"`
}

func toCheckInDTO(r checkinmgmt.Row) CheckInDTO {
	return CheckInDTO{
		Name: r.Name, State: string(r.State), Cron: r.Cron, Timezone: r.Timezone,
		LateSeconds: int64(r.CheckIn.Late / time.Second), Disabled: r.Disabled,
		Machines: r.Machines, Machine: r.Machine, Failed: r.Failed, Missed: r.Missed, Late: r.LateCount,
		Trouble: r.Trouble, Down: r.Down, DownNames: r.DownNames,
		LastPingAt: r.LastPingAt, LastMachine: r.LastMachine, Since: r.Since, NextAt: r.NextAt,
	}
}

// MachineDTO is one machine that pings a check-in.
type MachineDTO struct {
	Machine      string     `json:"machine" doc:"Empty when the pings name no machine"`
	State        string     `json:"state" enum:"failed,missed,late,no_schedule,connected,ok,disabled"`
	LastPingAt   time.Time  `json:"lastPingAt"`
	LastExitCode int        `json:"lastExitCode"`
	LastLate     int64      `json:"lastLateSeconds" doc:"How late the last ping came, when over what is allowed"`
	ExpectedAt   *time.Time `json:"expectedAt,omitempty" doc:"Next expected ping"`
	MissedAt     *time.Time `json:"missedAt,omitempty" doc:"When its first missed ping ran out of time"`
	Down         bool       `json:"down" doc:"It stopped pinging everything, not just this check-in"`
}

// StripDTO is a machine's recent history, one cell per slot.
type StripDTO struct {
	Machine string   `json:"machine"`
	Cells   []string `json:"cells" enum:"none,ok,late,missed,failed"`
}

// DetailDTO is a check-in with its machines and recent history.
type DetailDTO struct {
	CheckInDTO
	AllowedLateSeconds int64        `json:"allowedLateSeconds" doc:"How late a ping may be now; 0 without a schedule"`
	AutoLateSeconds    int64        `json:"autoLateSeconds" doc:"What auto allows"`
	MachineList        []MachineDTO `json:"machineList" doc:"Its machines, most in need of attention first"`
	Slots              []time.Time  `json:"slots" doc:"The last expected pings, oldest first"`
	Strips             []StripDTO   `json:"strips" doc:"What each machine made of the slots; empty with over 20 machines"`
	Bad                []int        `json:"bad" doc:"With over 20 machines, how many missed or failed each slot"`
}

func toDetailDTO(d checkinmgmt.Detail) DetailDTO {
	out := DetailDTO{
		CheckInDTO:         toCheckInDTO(d.Row),
		AllowedLateSeconds: int64(d.AllowedLate / time.Second), AutoLateSeconds: int64(d.AutoLate / time.Second),
		MachineList: make([]MachineDTO, len(d.Hosts)), Slots: d.Slots, Strips: make([]StripDTO, len(d.Strips)), Bad: d.Bad,
	}
	for i, h := range d.Hosts {
		out.MachineList[i] = MachineDTO{
			Machine: h.Host, State: string(h.State), LastPingAt: h.LastPingAt, LastExitCode: h.LastExitCode,
			LastLate: int64(h.LastLate / time.Second), ExpectedAt: h.ExpectedAt, MissedAt: h.MissedAt, Down: h.Down,
		}
	}
	for i, s := range d.Strips {
		cells := make([]string, len(s.Cells))
		for j, c := range s.Cells {
			cells[j] = string(c)
		}
		out.Strips[i] = StripDTO{Machine: s.Host, Cells: cells}
	}
	return out
}

// PingDTO is one ping, or with no exit code, an expected ping that never came.
type PingDTO struct {
	Machine     string    `json:"machine"`
	At          time.Time `json:"at"`
	ExitCode    *int      `json:"exitCode,omitempty" doc:"Absent: an expected ping that never came"`
	LateSeconds int64     `json:"lateSeconds" doc:"How late it came, when over what was allowed"`
	OffSchedule bool      `json:"offSchedule" doc:"It came at no scheduled time: a test, or a run by hand"`
}

func toPingDTOs(ps []domain.CheckInPing) []PingDTO {
	out := make([]PingDTO, len(ps))
	for i, p := range ps {
		out[i] = PingDTO{Machine: p.Host, At: p.At, ExitCode: p.ExitCode, LateSeconds: int64(p.Late / time.Second), OffSchedule: p.OffSchedule}
	}
	return out
}

// DownMachineDTO is a machine that stopped pinging.
type DownMachineDTO struct {
	Machine    string    `json:"machine"`
	LastPingAt time.Time `json:"lastPingAt"`
	Missed     int       `json:"missed" doc:"Check-ins it missed so far"`
	CheckIns   int       `json:"checkIns" doc:"Check-ins it pings"`
}

// OldKeyDTO says who still pings with a rotated-out key.
type OldKeyDTO struct {
	Machines int       `json:"machines"`
	Until    time.Time `json:"until" doc:"When the key stops working"`
}

type orgInput struct {
	OrgID string `path:"orgId"`
}

// NameInput names one check-in. Exported: huma only reads path params from
// exported embedded structs.
type NameInput struct {
	OrgID string `path:"orgId"`
	Name  string `path:"name" maxLength:"64"`
}

// ListInput pages the check-ins.
type ListInput struct {
	OrgID   string   `path:"orgId"`
	Q       string   `query:"q" maxLength:"253" doc:"Part of a check-in's or machine's name"`
	Machine string   `query:"machine" maxLength:"253" doc:"Only this machine's check-ins, judged by it alone"`
	OldKey  bool     `query:"oldKey" doc:"Only those last pinged with a rotated-out key"`
	Names   []string `query:"name,explode" maxItems:"200" doc:"Only these check-ins; repeat it for several"`
	pagecursor.Params
}

// ListOutput is one page of check-ins, most in need of attention first.
type ListOutput struct {
	Body struct {
		CheckIns         []CheckInDTO     `json:"checkIns"`
		MachineCount     int              `json:"machineCount" doc:"Machines the org's pings name"`
		MachineMatches   []string         `json:"machineMatches" doc:"The first machines whose name matches q"`
		DownMachines     []DownMachineDTO `json:"downMachines" doc:"Machines that stopped pinging, the latest 20"`
		DownMachineCount int              `json:"downMachineCount"`
		OldKey           *OldKeyDTO       `json:"oldKey,omitempty" doc:"After a rotation, while machines still use the old key"`
		pagecursor.Page
	}
}

// CreateInput sets check-ins up ahead of their first ping.
type CreateInput struct {
	OrgID string `path:"orgId"`
	Body  struct {
		CheckIns []NewCheckIn `json:"checkIns" minItems:"1" maxItems:"200"`
	}
}

// NewCheckIn is a check-in to set up.
type NewCheckIn struct {
	Name     string `json:"name" maxLength:"64"`
	Cron     string `json:"cron,omitempty" maxLength:"256" doc:"When a ping is expected; omit to expect none"`
	Timezone string `json:"timezone,omitempty" maxLength:"64" doc:"Time zone of cron; empty is UTC"`
}

// GetInput names a check-in, and one of its machines to show the history of.
type GetInput struct {
	NameInput
	Machine string `query:"machine" maxLength:"253" doc:"History of this machine only"`
}

// GetOutput is one check-in's page.
type GetOutput struct {
	Body DetailDTO
}

// PutInput declares a check-in or replaces its settings.
type PutInput struct {
	NameInput
	Body struct {
		Cron        string `json:"cron,omitempty" maxLength:"256" doc:"When a ping is expected: a cron expression or @every 90m; omit to expect none"`
		Timezone    string `json:"timezone,omitempty" maxLength:"64" doc:"Time zone of cron; empty is UTC"`
		LateSeconds int64  `json:"lateSeconds,omitempty" minimum:"0" maximum:"604800" doc:"How late a ping may be; 0 is auto"`
		Disabled    bool   `json:"disabled,omitempty"`
	}
}

// PatchInput changes some of a check-in's settings.
type PatchInput struct {
	NameInput
	Body struct {
		Cron        *string `json:"cron,omitempty" maxLength:"256"`
		Timezone    *string `json:"timezone,omitempty" maxLength:"64"`
		LateSeconds *int64  `json:"lateSeconds,omitempty" minimum:"0" maximum:"604800"`
		Disabled    *bool   `json:"disabled,omitempty"`
	}
}

// SavedOutput is the check-in as saved.
type SavedOutput struct {
	Body CheckInDTO
}

// PingsInput pages a check-in's pings.
type PingsInput struct {
	NameInput
	Machine string    `query:"machine" maxLength:"253" doc:"Only this machine's pings"`
	Bad     bool      `query:"bad" doc:"Only failed and missed ones"`
	From    time.Time `query:"from" doc:"Only pings from then on"`
	To      time.Time `query:"to" doc:"Only pings before then"`
	pagecursor.Params
}

// PingsOutput is one page of pings, newest first.
type PingsOutput struct {
	Body struct {
		Pings []PingDTO `json:"pings"`
		pagecursor.Page
	}
}

// MachinesInput picks machines of a check-in.
type MachinesInput struct {
	NameInput
	Body struct {
		Machines []string `json:"machines" minItems:"1" maxItems:"1000"`
	}
}

// MachineInput names one machine across the org's check-ins.
type MachineInput struct {
	OrgID   string `path:"orgId"`
	Machine string `path:"machine" maxLength:"253"`
}

// PingKeyOutput is the org's ping key.
type PingKeyOutput struct {
	Body struct {
		Key             string     `json:"key" doc:"Goes in the ping URL; it can only send pings"`
		OldKeyExpiresAt *time.Time `json:"oldKeyExpiresAt,omitempty" doc:"After a rotation, when the previous key stops working"`
	}
}

type emptyOutput struct{}
