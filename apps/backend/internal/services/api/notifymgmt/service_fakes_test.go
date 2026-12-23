package notifymgmt

import (
	"context"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/notifyx"
)

// repoFor wraps a single fakeRepo for all orgs.
type repoFor struct{ repo Repo }

func (r repoFor) Open(context.Context, string) (Repo, func(), error) {
	return r.repo, func() {}, nil
}

type recordingDeliverer struct {
	got map[string]string
	err error
}

func (d *recordingDeliverer) Deliver(_ context.Context, _ domain.Notifier, fields map[string]string, _ notifyx.Message) error {
	d.got = fields
	return d.err
}
