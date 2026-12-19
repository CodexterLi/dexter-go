package messaging

import (
	"time"
	"uuid"
)

// The payloads below follow the wire conventions of the HTTP API: snake_case
// fields, IDs as UUID strings, and amounts as decimal strings, never as JSON
// floats.

// PaymentSuccessData is the payload for payment-success messages.
type PaymentSuccessData struct {
	OrderID       uuid.UUID `json:"order_id"`
	WalletAddress string    `json:"wallet_address"`
	TxHash        string    `json:"tx_hash"`
	Amount        string    `json:"amount"` // decimal string, e.g. "12.50"
	PaidAt        time.Time `json:"paid_at"`
}

// WithdrawalSuccessData is the payload for withdrawal-success messages.
type WithdrawalSuccessData struct {
	WithdrawalID  uuid.UUID `json:"withdrawal_id"`
	WalletAddress string    `json:"wallet_address"`
	TxHash        string    `json:"tx_hash"`
	Amount        string    `json:"amount"` // decimal string, e.g. "12.50"
	WithdrawnAt   time.Time `json:"withdrawn_at"`
}

// CommonNotification is the payload for general-purpose notification messages.
type CommonNotification struct {
	Title    string         `json:"title"`
	Message  string         `json:"message"`
	Level    string         `json:"level"`
	Action   string         `json:"action,omitempty"`
	Link     string         `json:"link,omitempty"`
	Data     map[string]any `json:"data,omitempty"`
	ExpireAt *time.Time     `json:"expire_at,omitempty"`
}
