// Package rbac is the permission catalog and role definitions. Port of
// packages/station-common/{permissions,roles}.ts: 12 system permissions in 6
// groups plus DEFAULT_ORG_ROLES (Owner/Developer/Operator/Viewer). Glob matcher in
// match.go is what authz handlers call.
package rbac
