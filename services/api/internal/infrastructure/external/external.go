package external

import (
	"context"
	"time"
)

// ==================== Third-party service interfaces ====================

// SMSService defines the SMS service interface.
type SMSService interface {
	// SendVerificationCode sends a verification code.
	SendVerificationCode(ctx context.Context, phone string, code string) error

	// SendNotification sends a notification SMS.
	SendNotification(ctx context.Context, phone string, message string) error
}

// EmailService defines the email service interface.
type EmailService interface {
	// SendVerificationEmail sends a verification email.
	SendVerificationEmail(ctx context.Context, email string, code string) error

	// SendNotification sends a notification email.
	SendNotification(ctx context.Context, email string, subject string, body string) error
}

// PaymentService defines the payment service interface.
type PaymentService interface {
	// CreatePayment creates a payment order.
	CreatePayment(ctx context.Context, req *CreatePaymentRequest) (*PaymentResult, error)

	// QueryPayment queries the payment status.
	QueryPayment(ctx context.Context, orderID string) (*PaymentStatus, error)

	// Refund refunds a payment.
	Refund(ctx context.Context, orderID string, amount float64) error
}

// StorageService defines the object storage service interface.
type StorageService interface {
	// Upload uploads a file.
	Upload(ctx context.Context, key string, data []byte, contentType string) (string, error)

	// GetURL returns an access URL for the file.
	GetURL(ctx context.Context, key string, expiration time.Duration) (string, error)

	// Delete deletes a file.
	Delete(ctx context.Context, key string) error
}

// ==================== DTO ====================

// CreatePaymentRequest is the request to create a payment.
type CreatePaymentRequest struct {
	OrderID     string  `json:"orderId"`
	Amount      float64 `json:"amount"`
	Currency    string  `json:"currency"`
	Description string  `json:"description"`
	ReturnURL   string  `json:"returnUrl"`
	NotifyURL   string  `json:"notifyUrl"`
}

// PaymentResult is the result of creating a payment.
type PaymentResult struct {
	PaymentID  string `json:"paymentId"`
	PaymentURL string `json:"paymentUrl"`
	QRCode     string `json:"qrCode,omitempty"`
}

// PaymentStatus describes the status of a payment.
type PaymentStatus struct {
	OrderID   string    `json:"orderId"`
	Status    string    `json:"status"` // pending, paid, failed, refunded
	Amount    float64   `json:"amount"`
	PaidAt    time.Time `json:"paidAt"`
	PaymentID string    `json:"paymentId"`
}
