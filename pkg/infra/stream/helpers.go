package stream

import (
	"encoding/json"
	"maps"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// ============ Common field names ============

const (
	// FieldRetryCount is the retry count field.
	FieldRetryCount = "retry_count"
	// FieldNextRetryAt is the next retry time field (Unix timestamp).
	FieldNextRetryAt = "next_retry_at"
	// FieldCreatedAt is the creation time field (Unix timestamp).
	FieldCreatedAt = "created_at"
)

// ============ Message helpers ============

// GetRetryCount extracts the retry count from a message.
func GetRetryCount(msg redis.XMessage) int {
	return GetIntField(msg, FieldRetryCount)
}

// GetNextRetryTime extracts the next retry time from a message.
func GetNextRetryTime(msg redis.XMessage) (int64, bool) {
	nextRetryAt, ok := msg.Values[FieldNextRetryAt]
	if !ok {
		return 0, false
	}
	return parseToInt64(nextRetryAt), true
}

// IsReadyForRetry reports whether a message is due for retry.
func IsReadyForRetry(msg redis.XMessage) bool {
	nextRetryTime, ok := GetNextRetryTime(msg)
	if !ok {
		return true // No retry time set; process immediately
	}
	return time.Now().Unix() >= nextRetryTime
}

// GetIntField extracts an integer field from a message.
func GetIntField(msg redis.XMessage, field string) int {
	val, ok := msg.Values[field]
	if !ok {
		return 0
	}
	return parseToInt(val)
}

// GetStringField extracts a string field from a message.
func GetStringField(msg redis.XMessage, field string) string {
	val, ok := msg.Values[field]
	if !ok {
		return ""
	}
	if s, ok := val.(string); ok {
		return s
	}
	return ""
}

// ============ Value copying and serialization ============

// CopyMessageValues copies message values into a new map.
func CopyMessageValues(msg redis.XMessage) map[string]any {
	values := make(map[string]any, len(msg.Values))
	maps.Copy(values, msg.Values)
	return values
}

// MarshalValues serializes a map to a JSON string.
func MarshalValues(values map[string]any) string {
	data, _ := json.Marshal(values)
	return string(data)
}

// UnmarshalValues deserializes a JSON string into a map.
func UnmarshalValues(data string) (map[string]any, error) {
	var values map[string]any
	err := json.Unmarshal([]byte(data), &values)
	return values, err
}

// ============ Message building helpers ============

// WithRetry adds retry metadata to message values.
func WithRetry(values map[string]any, retryCount int, nextRetryAt time.Time) map[string]any {
	values[FieldRetryCount] = retryCount
	values[FieldNextRetryAt] = nextRetryAt.Unix()
	return values
}

// WithTimestamp adds the creation time to message values.
func WithTimestamp(values map[string]any) map[string]any {
	values[FieldCreatedAt] = time.Now().Unix()
	return values
}

// ============ Internal helpers ============

func parseToInt(val any) int {
	switch v := val.(type) {
	case string:
		i, _ := strconv.Atoi(v)
		return i
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return 0
}

func parseToInt64(val any) int64 {
	switch v := val.(type) {
	case string:
		i, _ := strconv.ParseInt(v, 10, 64)
		return i
	case int:
		return int64(v)
	case int64:
		return v
	case float64:
		return int64(v)
	}
	return 0
}
