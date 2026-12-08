// Package notifymgmt implements the api module's notification-config
// use-cases: notifier (channel) CRUD, routing-rule CRUD, and the in-app inbox.
// Every operation is scoped to one org; the per-org DB is opened on demand via
// the RepoFor adapter and closed after each request.
//
// Hard rule 1 (AGENTS.md): handlers under handlers/notifications never import
// internal/db. They go through the Repo interface defined here, satisfied by
// orgrepo.For at runtime and a map-backed fake in tests.
//
// Secret-bearing notifier fields (webhook URLs, bot tokens, SMTP passwords)
// are sealed with secretbox before persistence and never returned to clients:
// only the set of configured secret-field names is surfaced (SecretKeys).
package notifymgmt

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/runwisp/station-backend/internal/core"
	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
	"github.com/runwisp/station-backend/internal/platform/timex"
)

// Sentinel errors. Handlers map them to HTTP status codes; tests assert via
// errors.Is.
var (
	ErrNotifierNotFound     = errors.New("notifymgmt: notifier not found")
	ErrRouteNotFound        = errors.New("notifymgmt: route not found")
	ErrInvalidType          = errors.New("notifymgmt: invalid notifier type")
	ErrInvalidField         = errors.New("notifymgmt: invalid notifier field")
	ErrMissingField         = errors.New("notifymgmt: missing required field")
	ErrInvalidKind          = errors.New("notifymgmt: invalid notification kind")
	ErrInvalidSeverity      = errors.New("notifymgmt: invalid severity")
	ErrUnknownNotifier      = errors.New("notifymgmt: route references unknown notifier")
	ErrSecretsDisabled      = errors.New("notifymgmt: secret storage not configured")
	ErrNotificationNotFound = errors.New("notifymgmt: notification not found")
	ErrNotifierLimit        = errors.New("notifymgmt: too many channels")
	ErrRouteLimit           = errors.New("notifymgmt: too many routing rules")
	ErrInvalidMuteTarget    = errors.New("notifymgmt: mute target is not a task or runner")
)

// Bounds on an org's channels and routing rules: every list returns them
// all, and each raised notification is matched against every rule.
const (
	maxOrgNotifiers = 200
	maxOrgRoutes    = 200
)

// Repo is the per-org-DB surface notifymgmt depends on. Tests substitute a
// map-backed fake; production opens *orgrepo.Repo via orgrepo.For.
type Repo interface {
	InsertNotifier(ctx context.Context, n domain.Notifier) (domain.Notifier, error)
	UpdateNotifier(ctx context.Context, n domain.Notifier) (domain.Notifier, error)
	GetNotifierByID(ctx context.Context, id string) (domain.Notifier, error)
	ListNotifiers(ctx context.Context) ([]domain.Notifier, error)
	ListNotifierPage(ctx context.Context, after string, limit int) ([]domain.Notifier, error)
	CountNotifiers(ctx context.Context, limit int) (int, error)
	DeleteNotifier(ctx context.Context, id string) error

	InsertNotificationRoute(ctx context.Context, r domain.NotificationRoute) (domain.NotificationRoute, error)
	UpdateNotificationRoute(ctx context.Context, r domain.NotificationRoute) (domain.NotificationRoute, error)
	GetNotificationRouteByID(ctx context.Context, id string) (domain.NotificationRoute, error)
	ListNotificationRoutes(ctx context.Context) ([]domain.NotificationRoute, error)
	ListNotificationRoutePage(ctx context.Context, after string, limit int) ([]domain.NotificationRoute, error)
	CountNotificationRoutes(ctx context.Context, limit int) (int, error)
	DeleteNotificationRoute(ctx context.Context, id string) error

	ListNotificationMutes(ctx context.Context) ([]domain.NotificationMute, error)
	SetNotificationMute(ctx context.Context, m domain.NotificationMute, muted bool, at time.Time) error

	// In-app inbox (read + read-state). Rows are written by the delivery
	// consumer (scheduler), not here: the API surface is read + mark only.
	// Each narrows to scope (nil: unrestricted); a row out of scope reads as
	// absent.
	ListNotifications(ctx context.Context, userID string, scope *domain.NotificationScope, filter domain.NotificationFilter, limit int, before string) ([]domain.Notification, error)
	CountUnreadNotifications(ctx context.Context, userID string, scope *domain.NotificationScope) (int64, error)
	MarkNotificationRead(ctx context.Context, userID string, scope *domain.NotificationScope, id string, at time.Time) error
	MarkNotificationUnread(ctx context.Context, userID string, scope *domain.NotificationScope, id string) error
	MarkAllNotificationsRead(ctx context.Context, userID string, scope *domain.NotificationScope, at time.Time) error
}

// RepoFor opens a Repo bound to a single org. The closer must be invoked even
// if the caller errors out.
type RepoFor interface {
	Open(ctx context.Context, orgID string) (Repo, func(), error)
}

// Service is the notifymgmt use-case façade.
type Service struct {
	repos     RepoFor
	box       *secretbox.Box
	deliverer Deliverer
	clock     timex.Clock
	idFunc    func() string
	audit     core.AuditRecorder // nil: changes are not audited (see SetAudit)
	// allowPrivate lets channels target private addresses (see
	// SetAllowPrivate); without it a literal private host is refused on save.
	allowPrivate bool
	tests        Limiter // nil: test sends aren't limited (see SetTestLimiter)
}

// SetAllowPrivate mirrors RUNWISP_NOTIFY_ALLOW_PRIVATE so a channel the sender
// would refuse is rejected when it is saved.
func (s *Service) SetAllowPrivate(allow bool) { s.allowPrivate = allow }

// New wires the service. box may be a disabled secretbox (notifiers with secret
// fields then error with ErrSecretsDisabled); inapp notifiers still work.
// deliverer sends test messages (nil: TestNotifier is unavailable). A nil
// clock defaults to the system clock.
func New(repos RepoFor, box *secretbox.Box, deliverer Deliverer, clock timex.Clock) *Service {
	if clock == nil {
		clock = timex.System()
	}
	if box == nil {
		box, _ = secretbox.New(nil)
	}
	return &Service{
		repos:     repos,
		box:       box,
		deliverer: deliverer,
		clock:     clock,
		idFunc:    func() string { return ulid.Make().String() },
	}
}

func (s *Service) open(ctx context.Context, orgID string) (Repo, func(), error) {
	return s.repos.Open(ctx, orgID)
}

// sealSecrets serializes a plaintext secrets map and seals it. An empty map
// seals to "" (no secret blob). Returns ErrSecretsDisabled when secrets are
// present but the box has no key.
func (s *Service) sealSecrets(secrets map[string]string) (string, error) {
	if len(secrets) == 0 {
		return "", nil
	}
	if !s.box.Enabled() {
		return "", ErrSecretsDisabled
	}
	b, err := json.Marshal(secrets)
	if err != nil {
		return "", err
	}
	return s.box.Seal(string(b))
}

// openSecrets unseals a stored blob into a plaintext map. Empty blob → empty map.
func (s *Service) openSecrets(enc string) (map[string]string, error) {
	if enc == "" {
		return map[string]string{}, nil
	}
	if !s.box.Enabled() {
		return nil, ErrSecretsDisabled
	}
	pt, err := s.box.Open(enc)
	if err != nil {
		return nil, err
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(pt), &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]string{}
	}
	return m, nil
}

// secretKeys lists the configured secret-field names (sorted) without
// revealing values, for the read DTO. A blob that cannot be opened (no key)
// yields nil: the row still round-trips, the UI just can't show which fields
// are set.
func (s *Service) secretKeys(enc string) []string {
	m, err := s.openSecrets(enc)
	if err != nil {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (s *Service) now() time.Time { return s.clock.Now().UTC() }

// mapNotFound normalizes a repo not-found into the package sentinel.
func mapNotifierNotFound(err error) error {
	if errors.Is(err, core.ErrNotFound) {
		return ErrNotifierNotFound
	}
	return err
}

func mapRouteNotFound(err error) error {
	if errors.Is(err, core.ErrNotFound) {
		return ErrRouteNotFound
	}
	return err
}
