// Package idempotency is the Idempotency-Key middleware for mutating
// endpoints (POST/PUT/PATCH/DELETE), keyed per (user, Idempotency-Key).
//
// The first request atomically reserves the key and executes; concurrent
// duplicates 409. Deterministic outcomes (<500) are cached 24h and replayed
// with a method+path fingerprint check; 5xx and panics release the
// reservation so a retry re-executes.
package idempotency
