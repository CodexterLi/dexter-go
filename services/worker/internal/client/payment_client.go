package client

import (
	"context"
	"fmt"
	"time"

	paymentv1 "dexter/pkg/proto/payment/v1"

	"google.golang.org/grpc"
)

// PaymentNotification carries the payment notification data.
type PaymentNotification struct {
	OrderID     string
	UserAddress string
	Amount      string
	Timestamp   int64
	TxHash      string
	BlockNumber uint64
}

// PaymentClient is the gRPC client for the payment service.
type PaymentClient struct {
	conn    *grpc.ClientConn
	client  paymentv1.PaymentServiceClient
	timeout time.Duration
}

// NewPaymentClient creates a gRPC client. opts carry the transport credentials
// and the interceptors that attach the service token and the trace context
// (pkg/grpc/grpcutil.DialOptions).
func NewPaymentClient(addr string, timeout time.Duration, opts ...grpc.DialOption) (*PaymentClient, error) {
	conn, err := grpc.NewClient(addr, opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to api: %w", err)
	}

	return &PaymentClient{
		conn:    conn,
		client:  paymentv1.NewPaymentServiceClient(conn),
		timeout: timeout,
	}, nil
}

// NotifyPayment notifies the api service of a payment event.
func (c *PaymentClient) NotifyPayment(ctx context.Context, notification *PaymentNotification) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	req := &paymentv1.NotifyPaymentRequest{
		OrderId:     notification.OrderID,
		UserAddress: notification.UserAddress,
		Amount:      notification.Amount,
		Timestamp:   notification.Timestamp,
		TxHash:      notification.TxHash,
		BlockNumber: notification.BlockNumber,
	}

	resp, err := c.client.NotifyPayment(ctx, req)
	if err != nil {
		return fmt.Errorf("gRPC call failed: %w", err)
	}

	if !resp.Success {
		return fmt.Errorf("payment notification failed: %s", resp.Message)
	}

	return nil
}

// Close closes the connection.
func (c *PaymentClient) Close() error {
	if c.conn != nil {
		return c.conn.Close()
	}
	return nil
}
