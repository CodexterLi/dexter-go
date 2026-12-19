package auth

// WalletNonceResponse is the response containing the wallet signing nonce.
type WalletNonceResponse struct {
	Nonce   string `json:"nonce"`   // Nonce
	Message string `json:"message"` // Message to be signed
}

// LoginResponse is the response returned after a successful login.
type LoginResponse struct {
	User struct {
		ID            string `json:"id"`             // User ID (UUID)
		WalletAddress string `json:"wallet_address"` // Wallet address
	} `json:"user"` // User info
}
