package blockchain

import (
	"context"
	"fmt"
	"math/big"
	"sync"
	"time"

	"dexter/pkg/core/logger"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient"
	"go.uber.org/zap"
)

// PaymentListener listens for contract events (WebSocket subscription plus catch-up queries).
type PaymentListener struct {
	client              *ethclient.Client
	contract            *PaymentContract
	subscription        ethereum.Subscription
	lastProcessedBlock  uint64
	isRunning           bool
	stopChan            chan struct{}
	mu                  sync.RWMutex
	healthCheckInterval time.Duration
	eventHandler        EventHandler // event handling callback
}

// EventHandler is the interface for handling payment events.
type EventHandler interface {
	HandlePaymentEvent(ctx context.Context, event *PaymentMadeEvent, txHash string, blockNumber uint64) error
}

// ListenerConfig holds the listener configuration.
type ListenerConfig struct {
	WSUrl                  string        // WebSocket URL
	PaymentContractAddress string        // contract address
	FromBlock              uint64        // starting block number (0 means the latest block)
	HealthCheckInterval    time.Duration // health check interval (defaults to 1 minute)
}

// NewPaymentListener creates an event listener.
func NewPaymentListener(config *ListenerConfig) (*PaymentListener, error) {
	// Connect via WebSocket
	client, err := ethclient.Dial(config.WSUrl)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to WebSocket: %w", err)
	}

	// Create the contract instance
	contract, err := NewPaymentContract(config.PaymentContractAddress)
	if err != nil {
		return nil, fmt.Errorf("failed to create contract instance: %w", err)
	}

	// Determine the starting block number
	fromBlock := config.FromBlock
	if fromBlock == 0 {
		currentBlock, err := client.BlockNumber(context.Background())
		if err != nil {
			return nil, fmt.Errorf("failed to get current block: %w", err)
		}
		fromBlock = currentBlock
	}

	// Set the health check interval
	healthCheckInterval := config.HealthCheckInterval
	if healthCheckInterval == 0 {
		healthCheckInterval = 1 * time.Minute
	}

	return &PaymentListener{
		client:              client,
		contract:            contract,
		lastProcessedBlock:  fromBlock,
		stopChan:            make(chan struct{}),
		healthCheckInterval: healthCheckInterval,
	}, nil
}

// SetEventHandler sets the event handler.
func (l *PaymentListener) SetEventHandler(handler EventHandler) {
	l.eventHandler = handler
}

// Start starts the listener.
func (l *PaymentListener) Start(ctx context.Context) error {
	if l.isRunning {
		return fmt.Errorf("listener is already running")
	}

	// 1. Scan historical events first
	logger.Info("Scanning historical events...", zap.Uint64("from_block", l.lastProcessedBlock))
	if err := l.scanHistoricalEvents(ctx); err != nil {
		logger.Error("Failed to scan historical events", zap.Error(err))
	}

	// 2. Subscribe to realtime events
	if err := l.subscribeEvents(ctx); err != nil {
		return fmt.Errorf("failed to subscribe events: %w", err)
	}

	l.isRunning = true
	logger.Info("Payment listener started (WebSocket mode)",
		zap.String("contract", l.contract.GetAddress().Hex()),
		zap.Uint64("from_block", l.lastProcessedBlock))

	// 3. Start the health check
	go l.healthCheck(ctx)

	return nil
}

// Stop stops the listener.
func (l *PaymentListener) Stop() {
	if !l.isRunning {
		return
	}

	logger.Info("Stopping payment listener...")
	close(l.stopChan)
	if l.subscription != nil {
		l.subscription.Unsubscribe()
	}
	l.client.Close()
	l.isRunning = false
}

// subscribeEvents subscribes to realtime events.
func (l *PaymentListener) subscribeEvents(ctx context.Context) error {
	query := ethereum.FilterQuery{
		Addresses: []common.Address{l.contract.GetAddress()},
	}

	logs := make(chan types.Log)

	sub, err := l.client.SubscribeFilterLogs(ctx, query, logs)
	if err != nil {
		return fmt.Errorf("failed to subscribe to logs: %w", err)
	}

	l.subscription = sub

	go l.handleRealtimeEvents(ctx, logs, sub)

	return nil
}

// handleRealtimeEvents processes realtime events.
func (l *PaymentListener) handleRealtimeEvents(ctx context.Context, logs chan types.Log, sub ethereum.Subscription) {
	defer sub.Unsubscribe()

	for {
		select {
		case <-ctx.Done():
			logger.Info("Context cancelled, stopping realtime listener")
			return

		case <-l.stopChan:
			logger.Info("Stop signal received, stopping realtime listener")
			return

		case err := <-sub.Err():
			logger.Error("WebSocket subscription error", zap.Error(err))
			l.reconnect(ctx)
			return

		case vLog := <-logs:
			if err := l.handlePaymentMadeEvent(ctx, vLog); err != nil {
				logger.Error("Failed to handle PaymentMade event",
					zap.String("tx_hash", vLog.TxHash.Hex()),
					zap.Error(err))
			} else {
				l.updateLastProcessedBlock(vLog.BlockNumber)
			}
		}
	}
}

// scanHistoricalEvents scans events from blocks that have not been processed yet.
func (l *PaymentListener) scanHistoricalEvents(ctx context.Context) error {
	currentBlock, err := l.client.BlockNumber(ctx)
	if err != nil {
		return fmt.Errorf("failed to get current block: %w", err)
	}

	if currentBlock <= l.lastProcessedBlock {
		logger.Info("No new blocks to scan")
		return nil
	}

	query := ethereum.FilterQuery{
		FromBlock: big.NewInt(int64(l.lastProcessedBlock + 1)),
		ToBlock:   big.NewInt(int64(currentBlock)),
		Addresses: []common.Address{l.contract.GetAddress()},
	}

	logs, err := l.client.FilterLogs(ctx, query)
	if err != nil {
		return fmt.Errorf("failed to filter logs: %w", err)
	}

	logger.Info("Scanning historical events",
		zap.Uint64("from_block", l.lastProcessedBlock+1),
		zap.Uint64("to_block", currentBlock),
		zap.Int("events_found", len(logs)))

	for _, vLog := range logs {
		if err := l.handlePaymentMadeEvent(ctx, vLog); err != nil {
			logger.Error("Failed to handle historical PaymentMade event",
				zap.String("tx_hash", vLog.TxHash.Hex()),
				zap.Error(err))
			continue
		}
	}

	l.updateLastProcessedBlock(currentBlock)
	logger.Info("Historical events scan completed",
		zap.Uint64("processed_to_block", currentBlock),
		zap.Int("events_processed", len(logs)))

	return nil
}

// healthCheck periodically rescans to catch up on events missed during disconnections.
func (l *PaymentListener) healthCheck(ctx context.Context) {
	ticker := time.NewTicker(l.healthCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-l.stopChan:
			return
		case <-ticker.C:
			if err := l.scanHistoricalEvents(ctx); err != nil {
				logger.Error("Health check scan failed", zap.Error(err))
			}
		}
	}
}

// reconnect re-establishes the WebSocket subscription.
func (l *PaymentListener) reconnect(ctx context.Context) {
	logger.Warn("Attempting to reconnect WebSocket...")

	if err := l.scanHistoricalEvents(ctx); err != nil {
		logger.Error("Failed to scan events during reconnection", zap.Error(err))
	}

	if err := l.subscribeEvents(ctx); err != nil {
		logger.Error("Failed to resubscribe", zap.Error(err))
	} else {
		logger.Info("WebSocket reconnected successfully")
	}
}

// updateLastProcessedBlock updates the last processed block number.
func (l *PaymentListener) updateLastProcessedBlock(blockNumber uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if blockNumber > l.lastProcessedBlock {
		l.lastProcessedBlock = blockNumber
	}
}

// handlePaymentMadeEvent processes a PaymentMade event.
func (l *PaymentListener) handlePaymentMadeEvent(ctx context.Context, vLog types.Log) error {
	event, err := l.contract.ParsePaymentMadeEvent(vLog.Data)
	if err != nil {
		return fmt.Errorf("failed to parse event: %w", err)
	}

	logger.Info("PaymentMade event received",
		zap.String("order_id", event.OrderID),
		zap.String("user", event.User.Hex()),
		zap.String("amount", event.Amount.String()),
		zap.Uint64("block_number", vLog.BlockNumber),
		zap.String("tx_hash", vLog.TxHash.Hex()))

	// Invoke the event handler
	if l.eventHandler != nil {
		if err := l.eventHandler.HandlePaymentEvent(ctx, event, vLog.TxHash.Hex(), vLog.BlockNumber); err != nil {
			return fmt.Errorf("failed to handle payment event: %w", err)
		}
	}

	logger.Info("Payment event processed successfully",
		zap.String("order_id", event.OrderID),
		zap.Uint64("block_number", vLog.BlockNumber),
		zap.String("tx_hash", vLog.TxHash.Hex()))

	return nil
}

// GetLastProcessedBlock returns the last processed block number.
func (l *PaymentListener) GetLastProcessedBlock() uint64 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.lastProcessedBlock
}

// IsRunning reports whether the listener is running.
func (l *PaymentListener) IsRunning() bool {
	return l.isRunning
}
