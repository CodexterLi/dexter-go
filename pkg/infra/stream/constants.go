package stream

// Stream key naming convention: {service}:{module}:{action} (e.g. user:notification:events).
const (
	// StreamUserNotification is the user notification queue.
	StreamUserNotification = "user:notification:events"
)

// Consumer group naming convention: {service}-workers or {service}-{module}-workers.
const (
	// GroupUserWorkers is the user service consumer group.
	GroupUserWorkers = "user-workers"
)
