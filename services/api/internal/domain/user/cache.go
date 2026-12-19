package user

import "time"

// Cache constants.
const (
	CacheKeyUser = "user:%s"        // user cache key format; argument: userID
	CacheTTLUser = 10 * time.Minute // user cache TTL
)
