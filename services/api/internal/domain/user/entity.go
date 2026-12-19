package user

import (
	"database/sql"
	"time"
	"uuid"
)

// User represents a user account authenticated via wallet login.
type User struct {
	ID uuid.UUID // user ID (UUIDv7, assigned by the repository on create)

	// Wallet login
	WalletAddress string // wallet address (unique identifier)

	// Status
	IsActive bool // account status: true=active, false=disabled

	// Timestamps
	CreatedAt   time.Time
	UpdatedAt   time.Time
	LastLoginAt sql.NullTime
}
