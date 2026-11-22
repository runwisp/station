package notifymgmt

import (
	"context"
	"fmt"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/pagecursor"
)

// CreateNotifierInput is the create use-case payload. Fields holds all
// channel fields (config + secrets mixed); the service partitions secrets by
// the type's spec and seals them.
type CreateNotifierInput struct {
	OrgID       string
	Type        string
	Enabled     bool
	DisplayName string
	Fields      map[string]string
}

// UpdateNotifierInput is the update payload. Provided secret fields overwrite;
// omitted/empty secret fields preserve the stored value.
type UpdateNotifierInput struct {
	OrgID       string
	ID          string
	Enabled     bool
	DisplayName string
	Fields      map[string]string
}

// CreateNotifier validates, seals secrets, and persists a new notifier. The id
// is server-assigned (ULID).
func (s *Service) CreateNotifier(ctx context.Context, in CreateNotifierInput) (domain.Notifier, error) {
	t := domain.NotifierType(in.Type)
	if err := validateType(t); err != nil {
		return domain.Notifier{}, err
	}
	config, secrets := splitSecrets(t, in.Fields)
	if err := s.validateRequired(t, config, secrets); err != nil {
		return domain.Notifier{}, err
	}
	enc, err := s.sealSecrets(secrets)
	if err != nil {
		return domain.Notifier{}, err
	}
	now := s.now()
	n := domain.Notifier{
		ID:          s.idFunc(),
		Type:        t,
		Enabled:     in.Enabled,
		DisplayName: in.DisplayName,
		Config:      config,
		SecretEnc:   enc,
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	repo, closeFn, err := s.open(ctx, in.OrgID)
	if err != nil {
		return domain.Notifier{}, err
	}
	defer closeFn()

	if ns, err := repo.ListNotifiers(ctx); err != nil {
		return domain.Notifier{}, err
	} else if len(ns) >= maxOrgNotifiers {
		return domain.Notifier{}, ErrNotifierLimit
	}
	saved, err := repo.InsertNotifier(ctx, n)
	if err != nil {
		return domain.Notifier{}, err
	}
	s.record(ctx, in.OrgID, "notifier.create", "notifier", saved.ID, saved.DisplayName)
	return s.decorate(saved), nil
}

// UpdateNotifier merges provided secrets over the stored ones, re-validates,
// and persists. The notifier type is immutable (set at create).
func (s *Service) UpdateNotifier(ctx context.Context, in UpdateNotifierInput) (domain.Notifier, error) {
	repo, closeFn, err := s.open(ctx, in.OrgID)
	if err != nil {
		return domain.Notifier{}, err
	}
	defer closeFn()

	existing, err := repo.GetNotifierByID(ctx, in.ID)
	if err != nil {
		return domain.Notifier{}, mapNotifierNotFound(err)
	}

	config, newSecrets := splitSecrets(existing.Type, in.Fields)
	merged, err := s.openSecrets(existing.SecretEnc)
	if err != nil {
		return domain.Notifier{}, err
	}
	mergeHeaders(merged, in.Fields)
	if k := staleSecret(existing.Type, existing.Config, merged, config, newSecrets); k != "" {
		return domain.Notifier{}, fmt.Errorf("%w: %s", ErrMissingField, fieldLabel(existing.Type, k))
	}
	for k, v := range newSecrets {
		merged[k] = v
	}
	if err := s.validateRequired(existing.Type, config, merged); err != nil {
		return domain.Notifier{}, err
	}
	enc, err := s.sealSecrets(merged)
	if err != nil {
		return domain.Notifier{}, err
	}

	existing.Enabled = in.Enabled
	existing.DisplayName = in.DisplayName
	existing.Config = config
	existing.SecretEnc = enc
	existing.UpdatedAt = s.now()

