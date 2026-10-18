// Package core declares the ports modules and transport use instead of
// touching internal/db or each other directly (SessionStore, the live
// registry readers, messaging, license, ...). Implementations live in adapter
// packages (internal/db/...repo, internal/platform/memstate, etc.).
package core
