package notifydelivery

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/platform/dashurl"
	"github.com/runwisp/station-backend/internal/platform/memstate"
	"github.com/runwisp/station-backend/internal/platform/notifyx"
	"github.com/runwisp/station-backend/internal/platform/timex"
	"github.com/runwisp/station-backend/internal/platform/wire"
	"github.com/runwisp/station-backend/internal/testutil/pubrec"
)

// marshalRaised encodes a raised event with the wire codec Handle decodes with.
func marshalRaised(ev msg.NotificationRaisedEvent) ([]byte, error) {
	return wire.Encode(ev)
}

// fakeDeliverer records outbound deliveries and can be made to fail.
type fakeDeliverer struct {
	calls   []domain.Notifier
	sent    []notifyx.Message // the message of each call
	failN   int               // fail the first failN deliveries (transient send error)
	nfailed int
}

func (d *fakeDeliverer) Deliver(_ context.Context, n domain.Notifier, _ map[string]string, m notifyx.Message) error {
	if d.nfailed < d.failN {
		d.nfailed++
		return errTestSend
	}
	d.calls, d.sent = append(d.calls, n), append(d.sent, m)
	return nil
}

var errTestSend = errors.New("send failed")

// --- fakes for the handle()/in-app flow ---

type fakeRepo struct {
	routes    []domain.NotificationRoute
	notifiers []domain.Notifier
	inbox     []domain.Notification
	outcomes  []error         // RecordNotifierDelivery calls, in order
	muted     map[string]bool // task or runner IDs with notifications off
	// prevFailed answers PreviousRunFailed; resolved records
	// ResolveNotifications calls as "task|runner|name|kinds".
	prevFailed bool
	resolved   []string
}

func (r *fakeRepo) PreviousRunFailed(context.Context, string, string) (bool, error) {
	return r.prevFailed, nil
}

func (r *fakeRepo) ResolveNotifications(_ context.Context, taskID, runnerID, taskName string, kinds []string, _ time.Time) error {
	r.resolved = append(r.resolved, taskID+"|"+runnerID+"|"+taskName+"|"+strings.Join(kinds, ","))
	return nil
}

func (r *fakeRepo) IsNotificationMuted(_ context.Context, taskID, runnerID string) (bool, error) {
	return r.muted[taskID] || r.muted[runnerID], nil
}

func (r *fakeRepo) RecordNotifierDelivery(_ context.Context, _ string, _ time.Time, deliveryErr error) error {
	r.outcomes = append(r.outcomes, deliveryErr)
	return nil
}

func (r *fakeRepo) ListNotificationRoutes(context.Context) ([]domain.NotificationRoute, error) {
	return r.routes, nil
}

func (r *fakeRepo) ListNotifiers(context.Context) ([]domain.Notifier, error) {
	return r.notifiers, nil
}

func (r *fakeRepo) GetLatestNotificationByFingerprint(_ context.Context, fp string) (domain.Notification, error) {
	for i := len(r.inbox) - 1; i >= 0; i-- {
		if r.inbox[i].Fingerprint == fp {
			return r.inbox[i], nil
		}
	}
	return domain.Notification{}, core.ErrNotFound
}

func (r *fakeRepo) CoalesceNotification(_ context.Context, id string, last time.Time, occ []time.Time, title, body string) (domain.Notification, error) {
	for i := range r.inbox {
		if r.inbox[i].ID == id {
			r.inbox[i].Count++
			r.inbox[i].LastOccurredAt = last
			r.inbox[i].Occurrences = occ
			r.inbox[i].Title = title
			r.inbox[i].Body = body
			return r.inbox[i], nil
		}
	}
	return domain.Notification{}, core.ErrNotFound
}

func (r *fakeRepo) InsertNotification(_ context.Context, n domain.Notification) (domain.Notification, error) {
	r.inbox = append(r.inbox, n)
	return n, nil
}

type fakeRepoFor struct{ repo *fakeRepo }

func (f fakeRepoFor) Open(context.Context, string) (Repo, func(), error) {
	return f.repo, func() {}, nil
}

func newTestConsumer(t *testing.T, repo *fakeRepo) (*Consumer, *pubrec.Publisher, *fakeDeliverer) {
	t.Helper()
	pub := &pubrec.Publisher{}
	del := &fakeDeliverer{}
	ids := 0
	c := New(Deps{
		Repos:     fakeRepoFor{repo},
		Dedup:     memstate.NewNotifyDedup(nil),
		Deliverer: del,
		Publisher: pub,
		Clock:     timex.NewFakeAt(time.Unix(1700000000, 0)),
		DashURL:   dashurl.New("https://dash.example.com", nil, nil),
		Window:    time.Minute,
		EveryN:    10,
	})
	c.idFunc = func() string { ids++; return "id" + string(rune('0'+ids)) }
	return c, pub, del
}

func raised(status string) msg.NotificationRaisedEvent {
	return msg.NotificationRaisedEvent{
		OrgID:       "org1",
		TaskID:      "task1",
		TaskName:    "web",
		ExecutionID: "exec1",
		EventID:     "exec1",
		Status:      status,
		OccurredAt:  time.Unix(1700000000, 0).UnixMilli(),
	}
}

// newOutboundConsumer builds a consumer wired to a single webhook notifier plus
// the supplied dedup store and deliverer, for the redelivery tests.
func newOutboundConsumer(t *testing.T, dedup *memstate.NotifyDedup, del *fakeDeliverer) *Consumer {
	t.Helper()
	repo := &fakeRepo{
		routes:    []domain.NotificationRoute{{Enabled: true, NotifierIDs: []string{"slack1"}}},
		notifiers: []domain.Notifier{{ID: "slack1", Type: domain.NotifierWebhook, Enabled: true}},
	}
	return New(Deps{
		Repos:     fakeRepoFor{repo},
		Dedup:     dedup,
		Deliverer: del,
		Clock:     timex.NewFakeAt(time.Unix(1700000000, 0)),
		DashURL:   dashurl.New("https://dash.example.com", nil, nil),
		Window:    time.Minute,
		EveryN:    3,
	})
}
