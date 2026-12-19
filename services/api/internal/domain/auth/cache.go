package auth

// Redis keys of the authentication domain.
const (
	CacheKeySession       = "auth:session:%s"       // hash holding one session; argument: session ID
	CacheKeySessionPrefix = "auth:session:"         // CacheKeySession without its argument, for scripts that build keys
	CacheKeyUserSessions  = "auth:user_sessions:%s" // sorted set of a user's session IDs scored by expiry; argument: user ID
	CacheKeyChallenge     = "auth:challenge:%s:%s"  // one pending sign-in challenge; arguments: kind, challenge ID
)
