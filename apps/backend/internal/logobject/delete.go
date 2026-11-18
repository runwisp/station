package logobject

import (
	"context"
	"log/slog"
	"slices"
)

// maxDeleteBatch caps the keys handed to the storage Deleter per call. It is a
// conservative bound that keeps one call's work small; the filesystem blob
// store has no hard limit of its own.
const maxDeleteBatch = 1000

// Deleter deletes stored objects by key (the blob store's batch delete).
type Deleter interface {
	DeleteBatch(ctx context.Context, keys []string) error
}

// Lister lists the stored keys under a prefix, to expand the chunk prefix of a
// streamed run (a key ending in "/") into its chunks.
type Lister interface {
	ListKeys(ctx context.Context, prefix string) ([]string, error)
}

// DeleteArchives removes the log archives at paths (log_path values of orgID's
// executions), expanding chunk prefixes into their chunks through lister (nil
// skips them). Keys outside orgID's namespace are dropped. Every batch is
// attempted; the first failure, a chunk listing's included, is returned.
func DeleteArchives(ctx context.Context, deleter Deleter, lister Lister, orgID string, paths []string, logger *slog.Logger) error {
	keys, first := expand(ctx, lister, orgID, paths, logger)
	for chunk := range slices.Chunk(keys, maxDeleteBatch) {
		if err := deleter.DeleteBatch(ctx, chunk); err != nil {
			logger.Warn("logobject: delete batch failed", "orgId", orgID, "count", len(chunk), "err", err)
			if first == nil {
				first = err
			}
		}
	}
	return first
}

// expand replaces every chunk prefix in paths with the chunks stored under it.
// A prefix only reaches here for a streamed run whose archive never replaced
// it (or whose runner couldn't say how many chunks it uploaded), so listing
// stays rare.
func expand(ctx context.Context, lister Lister, orgID string, paths []string, logger *slog.Logger) ([]string, error) {
	var first error
	keys := make([]string, 0, len(paths))
	for _, key := range paths {
		// log_path values come from the org's own rows, but they can be
		// daemon-supplied. A key outside the org's namespace must never be
		// listed or deleted; drop it rather than widen one org's delete
		// into another's objects.
		if !OwnsKey(orgID, key) {
			logger.Warn("logobject: dropping log key outside the org", "orgId", orgID)
			continue
		}
		if !IsChunkPrefix(key) {
			keys = append(keys, key)
			continue
		}
		if lister == nil {
			continue
		}
		chunks, err := lister.ListKeys(ctx, key)
		if err != nil {
			logger.Warn("logobject: list chunks failed", "orgId", orgID, "prefix", key, "err", err)
			if first == nil {
				first = err
			}
			continue
		}
		keys = append(keys, chunks...)
	}
	return keys, first
}

// ArchiveDeleter deletes an org's log archives by log_path.
type ArchiveDeleter interface {
	Delete(ctx context.Context, orgID string, paths []string) error
}

// Archives is the blob store's ArchiveDeleter (DeleteArchives). The zero
// value deletes nothing, for wiring and tests without storage.
type Archives struct {
	Deleter Deleter
	Lister  Lister
	Logger  *slog.Logger
}

// Delete removes paths' archives; see DeleteArchives.
func (a Archives) Delete(ctx context.Context, orgID string, paths []string) error {
	if a.Deleter == nil || len(paths) == 0 {
		return nil
	}
	logger := a.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return DeleteArchives(ctx, a.Deleter, a.Lister, orgID, paths, logger)
}
