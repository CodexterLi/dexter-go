package grpc

import (
	"context"

	"dexter/pkg/core/logger"
	paymentv1 "dexter/pkg/proto/payment/v1"
)

// PaymentHandler implements the gRPC payment service.
type PaymentHandler struct {
	paymentv1.UnimplementedPaymentServiceServer
	// Business services can be injected here, e.g.:
	// orderService *order.Service
}

// NewPaymentHandler creates a PaymentHandler.
func NewPaymentHandler() *PaymentHandler {
	return &PaymentHandler{}
}

// NotifyPayment handles payment notifications from the worker.
func (h *PaymentHandler) NotifyPayment(
	ctx context.Context,
	req *paymentv1.NotifyPaymentRequest,
) (*paymentv1.NotifyPaymentResponse, error) {
	logger.Info(logger.BuildLogBox("gRPC Request: NotifyPayment", map[string]any{
		"amount":       req.Amount,
		"block_number": req.BlockNumber,
		"order_id":     req.OrderId,
		"tx_hash":      req.TxHash,
		"user_address": req.UserAddress,
	}))

	// TODO: implement the real business logic: must be write application path
	// 1. Validate the order
	// 2. Update the payment status
	// 3. Trigger downstream workflows

	// Simulate successful processing
	logger.Info(logger.BuildLogBox("gRPC Response: NotifyPayment", map[string]any{
		"order_id": req.OrderId,
	}, logger.WithLogBoxStatus(true)))

	return &paymentv1.NotifyPaymentResponse{
		Success: true,
		Message: "Payment processed successfully",
	}, nil
}
