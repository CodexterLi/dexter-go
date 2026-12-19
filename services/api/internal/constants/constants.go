package constants

// Context keys
const (
	ContextKeyUserID        = "user_id"
	ContextKeyWalletAddress = "wallet_address"
	ContextKeyIsSuperuser   = "is_superuser"
)

// Auth headers and cookies
const (
	AuthorizationHeader = "Authorization"
	BearerPrefix        = "Bearer "
	CookieAccessToken   = "access_token"
	CookieRefreshToken  = "refresh_token"
)
