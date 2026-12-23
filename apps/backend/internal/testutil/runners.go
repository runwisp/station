package testutil

import (
	"cmp"
	"context"

	"github.com/runwisp/station-backend/internal/domain"
	"github.com/runwisp/station-backend/internal/platform/memstate"
)

// LiveRegistry returns a registry with conns live; a conn without an org or
// runner is org1's r1.
func LiveRegistry(conns ...domain.RunnerConnection) *memstate.ConnectionRegistry {
	reg := memstate.NewConnectionRegistry(memstate.ConnRegistryDeps{})
	for _, c := range conns {
		c.OrgID = cmp.Or(c.OrgID, "org1")
		c.RunnerID = cmp.Or(c.RunnerID, "r1")
		_ = reg.Register(context.Background(), c)
	}
	return reg
}

// Archives is a log archive store that records the paths of each Delete call
// and returns Err from it.
type Archives struct {
	Deletes [][]string
	Err     error
}

func (a *Archives) Delete(_ context.Context, _ string, paths []string) error {
	a.Deletes = append(a.Deletes, paths)
	return a.Err
}
