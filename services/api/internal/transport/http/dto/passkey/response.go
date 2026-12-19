package passkey

import (
	"time"

	"dexter/services/api/internal/domain/passkey"
)

// Response is one passkey of the current user. It carries nothing of the
// credential itself: the public key and counters stay on the server.
type Response struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

// ToResponse converts a passkey entity to its response.
func ToResponse(p *passkey.Passkey) Response {
	resp := Response{
		ID:        p.ID.String(),
		Name:      p.Name,
		CreatedAt: p.CreatedAt,
	}
	if p.LastUsedAt.Valid {
		resp.LastUsedAt = &p.LastUsedAt.Time
	}
	return resp
}
