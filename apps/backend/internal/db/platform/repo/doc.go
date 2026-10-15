// Package platformrepo wraps the sqlc-generated platformsqlc.Queries with
// intent-revealing methods that return internal/domain types. Handlers and
// services call these methods through interfaces declared in
// internal/core/, never sqlc directly.
package platformrepo
