package taskmgmt

import (
	"fmt"
	"maps"
	"slices"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/secretbox"
)

// SetSecrets wires the box task secrets are sealed with and opened for a
// service apply. Without one, a request that sets a secret's value is refused.
func (s *Service) SetSecrets(b *secretbox.Box) { s.secrets = b }

// sealPatch checks a secrets patch and seals its values (domain.SealSecretPatch).
func (s *Service) sealPatch(in map[string]*domain.SecretInput) (map[string]*domain.SecretChange, error) {
	var seal func(string) (string, error)
	if s.secrets.Enabled() {
		seal = s.secrets.Seal
	}
	out, err := domain.SealSecretPatch(in, seal)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return out, nil
}

// applySecrets applies a sealed patch to t and checks its variables and
// secrets together, also when the patch is empty: a new plain variable may
// take the name of a secret.
func applySecrets(t *domain.Task, patch map[string]*domain.SecretChange) error {
	t.Secrets = domain.ApplySecretPatch(t.Secrets, patch)
	if err := domain.CheckVars(t.Env, t.Secrets); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	return nil
}

// secretNames is the sorted names of secrets, nil for none.
func secretNames(secrets map[string]string) []string {
	if len(secrets) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(secrets))
}
