// Package passkey holds the domain model of passkeys: the WebAuthn credentials
// a user can sign in with instead of a wallet signature.
package passkey

import (
	"database/sql"
	"time"
	"uuid"
)

// MaxNameLength is the longest label a passkey can be given.
const MaxNameLength = 50

// Passkey is one WebAuthn credential registered by a user.
type Passkey struct {
	ID     uuid.UUID // primary key (UUIDv7, assigned by the repository on create)
	UserID uuid.UUID // owning user
	Name   string    // label the user chose, to tell their passkeys apart
	// CredentialID is the ID the authenticator gave the credential. A sign-in
	// names its credential by this ID, so it is how a passkey is looked up.
	CredentialID []byte
	// Record is the WebAuthn credential record (public key, signature counter,
	// backup flags) serialized as JSON by whoever verifies the ceremonies. The
	// domain stores it and hands it back; it does not look inside.
	Record     []byte
	LastUsedAt sql.NullTime // last successful sign-in
	CreatedAt  time.Time
	UpdatedAt  time.Time
}
