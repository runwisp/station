package providers

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/runwisp/station-backend/internal/platform/config"
	"github.com/runwisp/station-backend/internal/platform/fsblob"
)

// LogStore is the signed-URL issuer surface the dispatch and download paths
// consume (fsblob.Store). It is the union of the narrow interfaces
// dispatchmgmt and scheduler/dispatch define locally.
type LogStore interface {
	Key(orgID, executionID string) string
	LogPutURL(ctx context.Context, orgID, executionID string, ttl time.Duration) (string, error)
	LogGetURL(ctx context.Context, orgID, executionID string, ttl time.Duration) (string, error)
	PresignGetByKey(ctx context.Context, key string, ttl time.Duration) (string, error)
	// PresignPutByKey signs a PUT URL for an explicit key (the streamed-log
	// chunks, see logobject.ChunkKey). Like LogPutURL it may be path-only; the
	// hub completes it per daemon connection.
	PresignPutByKey(ctx context.Context, key string, ttl time.Duration) (string, error)
	// ListKeys returns every stored key under prefix, in key order.
	ListKeys(ctx context.Context, prefix string) ([]string, error)
	// OpenKey opens a stored object (log search over stored archives).
	OpenKey(ctx context.Context, key string) (io.ReadCloser, error)
	// OpenRange opens n bytes of a stored object from offset off.
	OpenRange(ctx context.Context, key string, off, n int64) (io.ReadCloser, error)
	// Put stores an object the station writes itself (log index shards,
	// logobject.IndexKey), replacing any object at key. It counts against
	// the org's quota.
	Put(ctx context.Context, key string, r io.Reader, size int64) error
}

// Deleter is the retention consumer's narrow delete surface (retention defines
// the same shape).
type Deleter interface {
	DeleteBatch(ctx context.Context, keys []string) error
	// DeleteOrg removes every object of a purged org.
	DeleteOrg(ctx context.Context, orgID string) error
}

// Storage is the log-archive store provider set. Store + Deleter are consumed by
// services; main mounts Handler at PathPrefix on its HTTP server so the daemon
// can PUT and the dashboard can GET (origin-relative URL) log
// archives. A nil Handler mounts nothing.
type Storage struct {
	Store      LogStore
	Deleter    Deleter
	Handler    http.Handler
	PathPrefix string
	Close      func()
}

// OpenStorage builds the filesystem storage driver: signed URLs to the
// station's own Handler. authSecret feeds the URL-signing key when
// RUNWISP_STORAGE_SECRET is unset.
func OpenStorage(cfg config.StorageConfig, authSecret string) (*Storage, error) {
	key, err := cfg.SigningKey(authSecret)
	if err != nil {
		return nil, err
	}
	store := fsblob.New(cfg.BlobsDir(), cfg.PublicBase, key)
	store.SetOrgQuota(cfg.OrgQuota)
	return &Storage{
		Store:      store,
		Deleter:    store,
		Handler:    store.Handler(),
		PathPrefix: fsblob.URLPathPrefix,
		Close:      func() {},
	}, nil
}
