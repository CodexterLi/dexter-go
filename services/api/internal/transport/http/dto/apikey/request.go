package apikey

// CreateApiKeyRequest is the request for creating an API key.
type CreateApiKeyRequest struct {
	Name      string `json:"name" binding:"required,min=1,max=50"` // Key name
	ExpiresIn *int   `json:"expires_in,omitempty"`                 // TTL in seconds; never expires if omitted
}
