// Package schema embeds the goose-managed SQL migrations as the single
// source of truth for the platform schema and the org schema, applied by
// internal/db/migrate.
package schema

import "embed"

//go:embed platform/*.sql
var PlatformFS embed.FS

//go:embed org/*.sql
var OrgFS embed.FS
