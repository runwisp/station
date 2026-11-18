package sse

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/msg"
	"github.com/runwisp/station-backend/internal/rbac"
)

// permissionNotificationsRead gates the inbox SSE endpoint, mirroring the huma
// Permissions middleware for this chi-only route.
const permissionNotificationsRead = "notifications.read"

// InboxSubscriber is the slice of InboxBroker the handler depends on. Pulling
// it out keeps tests off the live bus.
type InboxSubscriber interface {
	Subscribe(orgID string) (<-chan msg.NotificationInboxEvent, func())
}

// UnreadCounter counts the inbox rows in scope a user hasn't read; each
// viewer's live event carries its own count.
type UnreadCounter func(ctx context.Context, orgID, userID string, scope *domain.NotificationScope) (int64, error)

// InboxHandler serves the per-org in-app notification SSE stream at
// GET /api/v1/orgs/{orgId}/notifications/stream. Each `data:` frame is a
// NotificationInboxEvent JSON; an empty `: keepalive` comment paces the
// heartbeat under the proxy idle timeout.
type InboxHandler struct {
	broker    InboxSubscriber
	unread    UnreadCounter
	logger    *slog.Logger
	keepalive time.Duration // overridable for tests
}

// NewInboxHandler builds an InboxHandler.
func NewInboxHandler(broker InboxSubscriber, unread UnreadCounter, logger *slog.Logger) *InboxHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &InboxHandler{broker: broker, unread: unread, logger: logger, keepalive: keepaliveInterval}
}

// ServeHTTP streams live inbox events for the active org.
func (h *InboxHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	orgID := chi.URLParam(r, "orgId")
	if orgID == "" {
		writeJSONError(w, http.StatusBadRequest, "missing path parameter")
		return
	}

	sess, ok := authorizeSSE(w, r, orgID, permissionNotificationsRead, nil, nil)
	if !ok {
		return
	}

	flusher, ok := prepSSEStream(w, h.logger)
	if !ok {
		return
	}

	// The session is fixed for the stream's life, and so is what it may read.
	scope := rbac.NotificationScope(sess.Permissions)

	events, unsubscribe := h.broker.Subscribe(orgID)
	defer unsubscribe()

	ticker := time.NewTicker(h.keepalive)
	defer ticker.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			if !scope.Allows(ev.TaskID, ev.RunnerID) {
				continue
			}
			if h.unread != nil {
				n, err := h.unread(ctx, orgID, sess.UserID, scope)
				if err != nil {
					h.logger.Warn("sse: inbox unread count", "orgId", orgID, "err", err)
				}
				ev.UnreadCount = n
			}
			if !writeDataFrame(w, flusher, ev) {
				return
			}
		case <-ticker.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}
