package bootstrap

import (
	"context"

	"dexter/pkg/core/logger"
	"dexter/services/worker/internal/blockchain"
	"dexter/services/worker/internal/client"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// PaymentEventHandler handles payment events.
// It implements the blockchain.EventHandler interface.
type PaymentEventHandler struct {
	paymentClient *client.PaymentClient
}

// NewPaymentEventHandler creates a payment event handler.
func NewPaymentEventHandler(paymentClient *client.PaymentClient) *PaymentEventHandler {
	return &PaymentEventHandler{
		paymentClient: paymentClient,
	}
}

// tracerName names the spans this service starts itself.
const tracerName = "dexter/services/worker"

// HandlePaymentEvent processes a payment event by
// forwarding it to the api service via gRPC.
//
// Each event is handled in a span of its own. Nothing upstream started a
// trace for it, so the span begins one: the gRPC call below is its child and
// carries the trace to the api service, where the logs of handling this event
// show the same trace ID.
func (h *PaymentEventHandler) HandlePaymentEvent(
	ctx context.Context,
	event *blockchain.PaymentMadeEvent,
	txHash string,
	blockNumber uint64,
) error {
	ctx, span := otel.Tracer(tracerName).Start(ctx, "payment event",
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("payment.order_id", event.OrderID),
			attribute.String("blockchain.tx_hash", txHash),
			attribute.Int64("blockchain.block_number", int64(blockNumber)), //nolint:gosec // block numbers fit
		),
	)
	defer span.End()

	logger.Ctx(ctx).Info(logger.BuildLogBox("Worker Event: PaymentMade", map[string]any{
		"amount":       event.Amount.String(),
		"block_number": blockNumber,
		"order_id":     event.OrderID,
		"tx_hash":      txHash,
		"user":         event.User.Hex(),
	}))

	// Call the api service's gRPC endpoint
	err := h.paymentClient.NotifyPayment(ctx, &client.PaymentNotification{
		OrderID:     event.OrderID,
		UserAddress: event.User.Hex(),
		Amount:      event.Amount.String(),
		Timestamp:   event.Timestamp.Int64(),
		TxHash:      txHash,
		BlockNumber: blockNumber,
	})

	if err != nil {
		span.SetStatus(codes.Error, "notifying the api service failed")
		logger.Ctx(ctx).Error(logger.BuildLogBox("gRPC Call: NotifyPayment", map[string]any{
			"error":    err,
			"order_id": event.OrderID,
		}, logger.WithLogBoxStatus(false)))
		return err
	}

	logger.Ctx(ctx).Info(logger.BuildLogBox("gRPC Call: NotifyPayment", map[string]any{
		"order_id": event.OrderID,
	}, logger.WithLogBoxStatus(true)))

	return nil
}
