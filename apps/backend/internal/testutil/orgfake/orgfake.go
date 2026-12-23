// Package orgfake holds in-memory org repositories that the tests of an api
// package and of the HTTP handlers over it share. It imports neither, so each
// adds the methods naming its own types.
package orgfake

import "sync"

// ByOrg keeps one R per org, made on first use, so every Open of an org sees
// the same data.
type ByOrg[R any] struct {
	mu      sync.Mutex
	repos   map[string]R
	newRepo func() R
}

// NewByOrg returns a ByOrg making its repos with newRepo.
func NewByOrg[R any](newRepo func() R) *ByOrg[R] {
	return &ByOrg[R]{repos: map[string]R{}, newRepo: newRepo}
}

// Get returns orgID's repo.
func (b *ByOrg[R]) Get(orgID string) R {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.repos[orgID]
	if !ok {
		r = b.newRepo()
		b.repos[orgID] = r
	}
	return r
}
