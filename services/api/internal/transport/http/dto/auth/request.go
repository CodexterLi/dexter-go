package auth

// WalletNonceRequest is the request for obtaining a wallet signing nonce.
type WalletNonceRequest struct {
	WalletAddress string `json:"wallet_address" binding:"required,len=42"`
}

// WalletLoginRequest is the request for wallet-based login.
type WalletLoginRequest struct {
	WalletAddress string `json:"wallet_address" binding:"required,len=42"`
	Signature     string `json:"signature" binding:"required"`
	Message       string `json:"message" binding:"required"`
}
