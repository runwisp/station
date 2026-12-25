package notifyx

import (
	"time"

	"github.com/runwisp/station-backend/internal/domain"
)

// Message is one rendered notification. Channels people read use the title and
// Body; Event is the same for programs.
type Message struct {
	Title string
	// Text is the body without the link line (see Body).
	Text      string
	LinkLabel string // what Event.Link opens, "View run"
	Event     Event
	// Incident is the key of the problem this is about: the same for every
	// repeat of it and for its all-clear, which sets Resolved.
	Incident string
	Resolved bool
	// Test marks a send someone is waiting on: it fails when any recipient
	// can't be reached instead of skipping that one.
	Test bool
}

// Event is a notification's facts, as a webhook's JSON fields and a PagerDuty
// alert's details. Receivers parse it: add fields, never rename or drop one.
type Event struct {
	// ID stays the same when a delivery is retried.
	ID         string          `json:"id"`
	Kind       string          `json:"kind"`
	Severity   domain.Severity `json:"severity"`
	OccurredAt time.Time       `json:"occurredAt,omitzero"`
	Count      int             `json:"count"` // occurrences folded into this message
	OrgID      string          `json:"orgId"`
	RunnerID   string          `json:"runnerId,omitempty"`
	TaskID     string          `json:"taskId,omitempty"`
	TaskName   string          `json:"taskName,omitempty"`
	RunID      string          `json:"runId,omitempty"`
	ExitCode   *int            `json:"exitCode,omitempty"`
	EndReason  string          `json:"endReason,omitempty"`
	CheckIn    string          `json:"checkIn,omitempty"`
	Machine    string          `json:"machine,omitempty"`
	Detail     string          `json:"detail,omitempty"`
	Link       string          `json:"link,omitempty"`
}

// Body is the text with the link as its last line.
func (m Message) Body() string {
	if m.Event.Link == "" {
		return m.Text
	}
	link := m.LinkLabel + ": " + m.Event.Link
	if m.Text == "" {
		return link
	}
	return m.Text + "\n" + link
}
