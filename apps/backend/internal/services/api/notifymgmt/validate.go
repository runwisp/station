package notifymgmt

import (
	"cmp"
	"fmt"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/notifyx"
)

// typeSpec declares, per notifier type, which secret fields it accepts and
// which config/secret fields are required. Config keys are intentionally NOT
// whitelisted (extra keys are stored as-is for forward-compatibility) but
// required keys are enforced so a half-configured channel can't be saved.
//
// Webhook custom headers arrive as "header.<Name>" fields and are sealed with
// the secrets (they often carry a bearer token); see isHeaderKey.
type typeSpec struct {
	secretFields   []string
	requiredSecret []string
	requiredConfig []string
}

var typeSpecs = map[domain.NotifierType]typeSpec{
	domain.NotifierInApp: {},
	domain.NotifierWebhook: {
		secretFields:   []string{"url", "signing_secret"},
		requiredSecret: []string{"url"},
	},
	domain.NotifierSlack: {
		secretFields:   []string{"webhook_url"},
		requiredSecret: []string{"webhook_url"},
	},
	domain.NotifierDiscord: {
		secretFields:   []string{"webhook_url"},
		requiredSecret: []string{"webhook_url"},
	},
	domain.NotifierTeams: {
		secretFields:   []string{"webhook_url"},
		requiredSecret: []string{"webhook_url"},
	},
	domain.NotifierPagerDuty: {
		secretFields:   []string{"routing_key"},
		requiredSecret: []string{"routing_key"},
	},
	domain.NotifierTelegram: {
		secretFields:   []string{"bot_token"},
		requiredSecret: []string{"bot_token"},
		requiredConfig: []string{"chat_id"},
	},
	domain.NotifierNtfy: {
		secretFields:   []string{"token"},
		requiredConfig: []string{"topic"},
	},
	domain.NotifierGotify: {
		secretFields:   []string{"token"},
		requiredSecret: []string{"token"},
		requiredConfig: []string{"url"},
	},
	domain.NotifierPushover: {
		secretFields:   []string{"token"},
		requiredSecret: []string{"token"},
		requiredConfig: []string{"user"},
	},
	// host and from may be empty: such a channel sends through the
	// station's own SMTP relay (notifyx deliverSMTP).
	domain.NotifierSMTP: {
		secretFields:   []string{"password"},
		requiredConfig: []string{"recipients"},
	},
	domain.NotifierSendmail: {
		requiredConfig: []string{"recipients"},
	},
}

// destinationFields say where a channel sends its stored secrets. An admin
// can't read a secret back, but could point the channel at their own server
// and let the next send carry it there, so a changed destination needs the
// secrets entered again (staleSecret).
var destinationFields = map[domain.NotifierType][]string{
	domain.NotifierWebhook:   {"url"},
	domain.NotifierNtfy:      {"url"},
	domain.NotifierGotify:    {"url"},
	domain.NotifierSMTP:      {"host", "port"},
	domain.NotifierPagerDuty: {"region"},
}

// staleSecret names a stored secret an update would carry to a changed
// destination without it being re-entered, "" when there is none. A
// destination field may itself be a secret (a webhook's url): blank in the
// update means it is kept.
func staleSecret(t domain.NotifierType, oldConfig, oldSecrets, config, newSecrets map[string]string) string {
	dest := destinationFields[t]
	changed := false
	for _, f := range dest {
		before, after := oldConfig[f], config[f]
		if v, isSecret := oldSecrets[f]; isSecret {
			before, after = v, cmp.Or(newSecrets[f], v)
		} else if v, isSecret := newSecrets[f]; isSecret {
			after = v
		}
		if strings.TrimSpace(before) != strings.TrimSpace(after) {
			changed = true
		}
	}
	if !changed {
		return ""
	}
	for _, k := range slices.Sorted(maps.Keys(oldSecrets)) {
		if _, fresh := newSecrets[k]; !fresh && !slices.Contains(dest, k) {
			return k
		}
	}
	return ""
}

// ntfyTopicPattern is the topic shape an ntfy server accepts (same check as
// the daemon's config validation).
var ntfyTopicPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// pagerDutyKeyPattern is the shape of an Events API v2 integration key.
var pagerDutyKeyPattern = regexp.MustCompile(`^[A-Za-z0-9]{32}$`)

// retiredConnector reports whether host serves the Office 365 connectors
// Teams webhooks used to be, which stopped working in May 2026.
func retiredConnector(host string) bool {
	return strings.HasSuffix(host, ".webhook.office.com") || host == "outlook.office.com" || host == "outlook.office365.com"
}

// validateType reports whether t is a known notifier type.
func validateType(t domain.NotifierType) error {
	if _, ok := typeSpecs[t]; !ok {
		return fmt.Errorf("%w: %q", ErrInvalidType, t)
	}
	return nil
}

// splitSecrets partitions an incoming field map into (config, secrets) by the
// type's declared secret fields. Unknown keys stay in config. Empty-string
// secret values are dropped (an empty secret is "not provided", which lets an
// update preserve the existing value).
func splitSecrets(t domain.NotifierType, fields map[string]string) (config, secrets map[string]string) {
	secretSet := make(map[string]struct{})
	for _, f := range typeSpecs[t].secretFields {
		secretSet[f] = struct{}{}
	}
	config = map[string]string{}
	secrets = map[string]string{}
	for k, v := range fields {
		if _, isSecret := secretSet[k]; isSecret || isHeaderKey(k) {
			if strings.TrimSpace(v) != "" {
				secrets[k] = v
			}
			continue
		}
		config[k] = v
	}
	return config, secrets
}

// isHeaderKey reports whether a field key is a webhook custom header.
func isHeaderKey(k string) bool { return strings.HasPrefix(k, "header.") }

// fieldLabels name channel fields the way the dashboard's channel form does
// (apps/dash/src/lib/notifications/catalog.ts), for error messages. A "type.field"
// entry wins over a bare "field" one.
var fieldLabels = map[string]string{
	"webhook.url":       "Endpoint URL",
	"slack.webhook_url": "Incoming webhook URL",
	"teams.webhook_url": "Workflow URL",
	"webhook_url":       "Webhook URL",
	"signing_secret":    "Signing secret",
	"routing_key":       "Integration key",
	"region":            "Service region",
	"bot_token":         "Bot token",
	"chat_id":           "Chat ID",
	"topic":             "Topic",
	"url":               "Server URL",
	"ntfy.token":        "Access token",
	"token":             "Application token",
	"user":              "User or group key",
	"from":              "From address",
	"recipients":        "Recipients",
}

func fieldLabel(t domain.NotifierType, f string) string {
	return cmp.Or(fieldLabels[string(t)+"."+f], fieldLabels[f], f)
}

// validateRequired checks the type's required config/secret fields are present
// in the merged maps (after an update has merged preserved secrets).
func (s *Service) validateRequired(t domain.NotifierType, config, secrets map[string]string) error {
	spec := typeSpecs[t]
	for _, f := range spec.requiredConfig {
		if strings.TrimSpace(config[f]) == "" {
			return fmt.Errorf("%w: %s", ErrMissingField, fieldLabel(t, f))
		}
	}
	for _, f := range spec.requiredSecret {
		if strings.TrimSpace(secrets[f]) == "" {
			return fmt.Errorf("%w: %s", ErrMissingField, fieldLabel(t, f))
		}
	}
	for _, f := range []string{"url", "webhook_url"} {
		v := cmp.Or(secrets[f], config[f])
		if v == "" {
			continue
		}
		u, ok := parseHTTPURL(v)
		if !ok {
			return fmt.Errorf("%w: %s must be an http:// or https:// URL", ErrInvalidField, fieldLabel(t, f))
		}
		if !s.allowPrivate && !notifyx.PublicHost(u.Host) {
			return fmt.Errorf("%w: %s points at a private address. Set RUNWISP_NOTIFY_ALLOW_PRIVATE=true on the station to allow it", ErrInvalidField, fieldLabel(t, f))
		}
		if t == domain.NotifierTeams && retiredConnector(strings.ToLower(u.Hostname())) {
			return fmt.Errorf("%w: %s is an Office 365 connector, which Microsoft has shut down. Create a webhook with the Workflows app in Teams", ErrInvalidField, fieldLabel(t, f))
		}
	}
	switch t {
	case domain.NotifierNtfy:
		if !ntfyTopicPattern.MatchString(config["topic"]) {
			return fmt.Errorf("%w: Topic must be 1-64 letters, digits, - or _", ErrInvalidField)
		}
	case domain.NotifierPagerDuty:
		if !pagerDutyKeyPattern.MatchString(secrets["routing_key"]) {
			return fmt.Errorf("%w: Integration key must be the 32 letters and digits of an Events API V2 integration", ErrInvalidField)
		}
		if r := config["region"]; r != "" && r != "us" && r != "eu" {
			return fmt.Errorf("%w: Service region must be us or eu", ErrInvalidField)
		}
	case domain.NotifierWebhook:
		if k := secrets["signing_secret"]; k != "" {
			if _, err := notifyx.SigningKey(k); err != nil {
				return fmt.Errorf("%w: Signing secret must be whsec_ followed by 24 to 64 base64-encoded bytes", ErrInvalidField)
			}
		}
	}
	return nil
}

// validateRoute checks a route's kinds, severity, and glob are well-formed.
func validateRoute(r domain.NotificationRoute) error {
	for _, k := range r.Kinds {
		if !slices.Contains(domain.AllNotificationKinds, domain.NotificationKind(k)) {
			return fmt.Errorf("%w: %q", ErrInvalidKind, k)
		}
	}
	if r.MinSeverity != "" && !slices.Contains(domain.AllSeverities, domain.Severity(r.MinSeverity)) {
		return fmt.Errorf("%w: %q", ErrInvalidSeverity, r.MinSeverity)
	}
	if r.TaskGlob != "" {
		// Comma-separated globs: any one matching is enough.
		for g := range strings.SplitSeq(r.TaskGlob, ",") {
			if _, err := path.Match(strings.TrimSpace(g), ""); err != nil {
				return fmt.Errorf("%w: task pattern %q is not a valid glob", ErrInvalidField, strings.TrimSpace(g))
			}
		}
	}
	return nil
}

// parseHTTPURL parses raw as an absolute http or https URL. The save-time
// private-address check only catches literal hosts; which addresses a send
// may reach is enforced at connect time by notifyx.
func parseHTTPURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	return u, err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
