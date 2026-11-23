package notifyx

import (
	"encoding/json"
	"errors"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
)

// ErrSecretsDisabled: the notifier carries a sealed secret blob but box has no
// key to open it (RUNWISP_NOTIFY_SECRET_KEY / RUNWISP_AUTH_SECRET_KEY changed).
var ErrSecretsDisabled = errors.New("notifyx: secrets present but no encryption key configured")

// Fields merges a notifier's plain config with its unsealed secrets into the
// field map Deliver takes.
func Fields(n domain.Notifier, box *secretbox.Box) (map[string]string, error) {
	fields := make(map[string]string, len(n.Config)+2)
	for k, v := range n.Config {
		fields[k] = v
	}
	if n.SecretEnc == "" {
		return fields, nil
	}
	if !box.Enabled() {
		return nil, ErrSecretsDisabled
	}
	pt, err := box.Open(n.SecretEnc)
	if err != nil {
		return nil, err
	}
	var secrets map[string]string
	if err := json.Unmarshal([]byte(pt), &secrets); err != nil {
		return nil, err
	}
	for k, v := range secrets {
		fields[k] = v
	}
	return fields, nil
}
