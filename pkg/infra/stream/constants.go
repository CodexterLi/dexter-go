package stream

// ============ Stream key naming convention ============
// Format: {service}:{module}:{action}
// Example: user:notification:events

// ============ User Service Streams ============

const (
	// StreamUserNotification is the user notification queue.
	StreamUserNotification = "user:notification:events"
)

// ============ Consumer group naming convention ============
// Format: {service}-workers or {service}-{module}-workers

const (
	// GroupUserWorkers is the user service consumer group.
	GroupUserWorkers = "user-workers"
)
