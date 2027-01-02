// Package rkeys centralizes Redis key construction for Spotto so every key
// carries the "spotto:" ACL prefix required by the shared redis-central host.
//
// Spotto Redis key inventory (DB 1, ACL user "spotto"):
//   - spotto:places:all          (cache, TTL ~30s + jitter)
//   - spotto:categories:all      (cache, TTL ~5m + jitter)
//   - spotto:categories:meta     (segments + review questions, TTL ~60s + jitter; busted on admin write)
//   - spotto:signup-options:active (cache, TTL ~60s + jitter)
//   - spotto:destinations:active (cache, TTL ~5m + jitter; busted on admin write)
//   - spotto:rl:<bucket>:<id>    (ephemeral rate-limit window, TTL = window)
//   - spotto:guide:websearch:<YYYY-MM-DD> (Local Guide web searches that Sri Lanka day, TTL 26h)
//   - spotto:googlephoto:day:<YYYY-MM-DD> (live Google place photo lookups that UTC day, GOOGLE_PHOTO_DAILY_CAP, TTL 26h)
//   - spotto:googlecontact:day:<YYYY-MM-DD> (live Google phone/website lookups that UTC day, GOOGLE_CONTACT_DAILY_CAP, TTL 26h)
//   - spotto:email:automation   (email on/off switches and timings, TTL ~60s + jitter)
//
// Durable keys: none. Sessions, bookings, outbox, and tokens live in Postgres.
package rkeys

import "strings"

// Prefix is the ACL-enforced namespace for every Spotto key on redis-central.
const Prefix = "spotto:"

// K builds a prefixed Redis key from colon-delimited segments.
func K(parts ...string) string {
	cleaned := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			cleaned = append(cleaned, p)
		}
	}
	return Prefix + strings.Join(cleaned, ":")
}

// HasPrefix reports whether key already starts with Prefix.
func HasPrefix(key string) bool {
	return strings.HasPrefix(key, Prefix)
}
