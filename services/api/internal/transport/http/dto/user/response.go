package user

import (
	"time"

	userDomain "dexter/services/api/internal/domain/user"
)

// Response is the user response DTO.
type Response struct {
	ID            string     `json:"id"`
	WalletAddress string     `json:"wallet_address"`
	IsActive      bool       `json:"is_active"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	LastLoginAt   *time.Time `json:"last_login_at,omitempty"`
}

// ToResponse converts a User entity to a Response DTO.
func ToResponse(u *userDomain.User) *Response {
	resp := &Response{
		ID:            u.ID.String(),
		WalletAddress: u.WalletAddress,
		IsActive:      u.IsActive,
		CreatedAt:     u.CreatedAt,
		UpdatedAt:     u.UpdatedAt,
	}

	if u.LastLoginAt.Valid {
		resp.LastLoginAt = &u.LastLoginAt.Time
	}

	return resp
}
