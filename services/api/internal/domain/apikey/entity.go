package apikey

import (
	"database/sql"
	"time"
	"uuid"
)

// ApiKey represents an API key entity.
type ApiKey struct {
	ID         uuid.UUID    // primary key (UUIDv7, assigned by the repository on create)
	UserID     uuid.UUID    // owning user
	Name       string       // key name (user-defined label)
	Key        string       // API Key (plaintext, prefix + random string)
	SecretHash string       // bcrypt hash of the API secret
	IsActive   bool         // whether the key is active
	ExpiresAt  sql.NullTime // expiry time; NULL means never expires
	LastUsedAt sql.NullTime // last-used time
	CreatedAt  time.Time
	UpdatedAt  time.Time
}
