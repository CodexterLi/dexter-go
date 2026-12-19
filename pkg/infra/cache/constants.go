package cache

import "time"

// Common Redis constants.
// Note: business-specific prefixes and TTLs should be defined in their own domain packages,
// e.g. internal/domain/order/cache_keys.go.

// Distributed lock constants (shared across modules).
const (
	PrefixLock = "lock"           // Distributed lock key prefix
	TTLLock    = 10 * time.Second // Distributed lock expiration
)
