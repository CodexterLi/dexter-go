package testkit

import (
	"context"
	"sync"
	"uuid"
)

// LoginRecorder is what a sign-in use case reports a completed sign-in to: it
// records who signed in, and fails on demand.
type LoginRecorder struct {
	mu       sync.Mutex
	recorded []uuid.UUID
	err      error
}

// NewLoginRecorder returns a recorder that has seen no sign-in.
func NewLoginRecorder() *LoginRecorder {
	return &LoginRecorder{}
}

// FailWith makes every following RecordLogin return err.
func (r *LoginRecorder) FailWith(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err = err
}

// RecordLogin notes that the user signed in.
func (r *LoginRecorder) RecordLogin(_ context.Context, userID uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return r.err
	}
	r.recorded = append(r.recorded, userID)
	return nil
}

// Recorded returns the users whose sign-in was recorded, in order.
func (r *LoginRecorder) Recorded() []uuid.UUID {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]uuid.UUID(nil), r.recorded...)
}
