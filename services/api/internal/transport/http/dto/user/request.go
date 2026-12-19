package user

// CreateRequest is the request for creating a user (wallet registration).
type CreateRequest struct {
	WalletAddress string `json:"wallet_address" binding:"required,len=42"` // Wallet address
}
