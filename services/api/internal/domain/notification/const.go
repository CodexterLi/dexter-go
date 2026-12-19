// Package notification holds pure domain concepts for notifications
// (type and channel constants). Wire contracts live in
// infrastructure/messaging and transport/websocket.
package notification

// Notification type constants.
const (
	TypePaymentSuccess    = "payment_success"
	TypeWithdrawalSuccess = "withdrawal_success"
	TypeNotification      = "notification"
	TypeAlert             = "alert"
	TypeSystemMaintenance = "system_maintenance"
	TypeSystemUpdate      = "system_update"
)

// Channel type constants.
const (
	ChannelUser   = "user"
	ChannelGlobal = "global"
	ChannelSystem = "system"
)
