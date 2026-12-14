package runnershandlers

import (
	"maps"
	"slices"

	"github.com/danielgtaylor/huma/v2"
	"github.com/runwisp/station-backend/internal/domain"
)

// SecretDTO names a secret; its value never leaves the station.
type SecretDTO struct {
	Name   string `json:"name"`
	Source string `json:"source" enum:"station,toml" doc:"station: set in Station, write-only; toml: the task's runwisp.toml secrets on its runner"`
}

// SecretInputDTO is one entry of a secrets patch; null removes the secret.
type SecretInputDTO struct {
	Value    *string `json:"value,omitempty" doc:"the new value"`
	CopyFrom string  `json:"copyFrom,omitempty" doc:"another secret of the same task or runner whose value to take, to rename one without sending it"`
}

// TransformSchema lets a patch entry be null (remove the secret).
func (SecretInputDTO) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	s.Nullable = true
	return s
}

// SecretPatch maps a secrets patch to the services' input.
func SecretPatch(in map[string]*SecretInputDTO) map[string]*domain.SecretInput {
	if in == nil {
		return nil
	}
	out := make(map[string]*domain.SecretInput, len(in))
	for name, c := range in {
		if c != nil {
			out[name] = &domain.SecretInput{Value: c.Value, CopyFrom: c.CopyFrom}
		} else {
			out[name] = nil
		}
	}
	return out
}

// SecretDTOs lists sealed's names as source station, then the names in toml
// as source toml; never nil.
func SecretDTOs(sealed map[string]string, toml []string) []SecretDTO {
	out := []SecretDTO{}
	for _, name := range slices.Sorted(maps.Keys(sealed)) {
		out = append(out, SecretDTO{Name: name, Source: "station"})
	}
	for _, name := range toml {
		out = append(out, SecretDTO{Name: name, Source: "toml"})
	}
	return out
}
