package auth

// WalletNonceRequest is the request for obtaining a wallet signing nonce.
type WalletNonceRequest struct {
	WalletAddress string `json:"wallet_address" binding:"required,len=42"` // Wallet address
}

// WalletLoginRequest is the request for wallet-based login.
type WalletLoginRequest struct {
	WalletAddress string `json:"wallet_address" binding:"required,len=42"` // Wallet address
	Signature     string `json:"signature" binding:"required"`             // Signature
	Message       string `json:"message" binding:"required"`               // Signed message
}

// RefreshTokenRequest is the request for refreshing tokens.
type RefreshTokenRequest struct {
	RefreshToken string `json:"refresh_token" binding:"required"` // Refresh token
}
