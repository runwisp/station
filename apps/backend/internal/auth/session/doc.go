// Package session is the session store with per-user cap (10) and 30-day
// sliding TTL, persisted in the platform DB (DBStore, store.go). It shares the
// policy constants below and the token codec in token.go.
//
// Tokens are bearer secrets the dashboard stores in an HttpOnly cookie. A
// token is "{userID}.v2.{base64url(32 random bytes)}": 256 bits of entropy with
// no predictable prefix. Only the SHA-256 digest of the secret is persisted
// (the session row's id), so a store dump yields digests, not live tokens.
// See token.go for the codec.
package session

import "time"

// Session policy: sliding lifetime, per-user cap and touch throttle.
const (
	TTL = 30 * 24 * time.Hour
	Cap = 10

	// TouchEvery throttles the sliding-TTL write: a session's platform
	// DB row is refreshed at most this often, so a browsing user costs one DB
	// write a day, not one per request, and the stored expiry still tracks
	// real activity to within a day.
	TouchEvery = 24 * time.Hour

	// MaxAge ends a session this long after sign-in however active it
	// stays: a stolen token replayed now and then would otherwise never
	// expire. The cookie lasts TTL from sign-in, so a browser signs in
	// again well before this.
	MaxAge = 90 * 24 * time.Hour
)
