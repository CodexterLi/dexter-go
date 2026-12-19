// Package passkey holds the HTTP DTOs of the passkey endpoints.
package passkey

import "encoding/json"

// RegisterRequest completes a passkey registration.
type RegisterRequest struct {
	// Name labels the passkey so its owner can tell their passkeys apart.
	Name string `json:"name" binding:"omitempty,max=50"`
	// Credential is the browser's PublicKeyCredential for navigator.credentials.create(),
	// serialized with toJSON() (the WebAuthn RegistrationResponseJSON).
	Credential json.RawMessage `json:"credential" binding:"required"`
}

// SignInRequest completes a passkey sign-in.
type SignInRequest struct {
	// Credential is the browser's PublicKeyCredential for navigator.credentials.get(),
	// serialized with toJSON() (the WebAuthn AuthenticationResponseJSON).
	Credential json.RawMessage `json:"credential" binding:"required"`
}
