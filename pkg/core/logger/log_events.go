package logger

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"go.uber.org/zap"
)

// Event logs a critical business event (e.g. deposit confirmation, withdrawal
// disbursement, and other significant fund movements) at Info level. It always
// emits an "event" field whose name follows the stable "domain.action" convention
// (e.g. payment.confirmed, withdrawal.broadcasted), so production JSON logs can be
// searched, aggregated, and alerted on directly by the event field.
func Event(event string, fields ...zap.Field) {
	Info("business event", append([]zap.Field{zap.String("event", event)}, fields...)...)
}

// EventError logs a failed critical business event (e.g. an on-chain disbursement
// failure) at Error level, following the same field conventions as Event.
func EventError(event string, fields ...zap.Field) {
	Error("business event", append([]zap.Field{zap.String("event", event)}, fields...)...)
}

const (
	defaultLogBoxFieldWidth = 18
	defaultVisibleChars     = 8
	logBoxBorder            = "══════════════════════════════════════════════════════════════════════════════"
)

// SensitiveFields lists the log field names that are masked by default.
var SensitiveFields = map[string]struct{}{
	"encrypted_key": {},
	"private_key":   {},
	"secret":        {},
	"password":      {},
	"token":         {},
	"api_key":       {},
	"api_secret":    {},
}

type logBoxConfig struct {
	success    *bool
	maskFields map[string]struct{}
	fieldWidth int
	now        func() time.Time
}

// LogBoxOption configures the log box output.
type LogBoxOption func(*logBoxConfig)

// WithLogBoxStatus sets the success/failure status of the logged event.
func WithLogBoxStatus(success bool) LogBoxOption {
	return func(cfg *logBoxConfig) {
		cfg.success = &success
	}
}

// WithLogBoxMaskFields sets the set of field names to mask.
func WithLogBoxMaskFields(maskFields map[string]struct{}) LogBoxOption {
	return func(cfg *logBoxConfig) {
		cfg.maskFields = normalizeMaskFields(maskFields)
	}
}

// WithLogBoxFieldWidth sets the width of the field-name column.
func WithLogBoxFieldWidth(width int) LogBoxOption {
	return func(cfg *logBoxConfig) {
		if width > 0 {
			cfg.fieldWidth = width
		}
	}
}

// withLogBoxTime sets the log box timestamp; intended for tests.
func withLogBoxTime(t time.Time) LogBoxOption {
	return func(cfg *logBoxConfig) {
		cfg.now = func() time.Time { return t }
	}
}

// BuildLogBox builds a boxed log message suited for troubleshooting critical business events.
func BuildLogBox(title string, fields map[string]any, opts ...LogBoxOption) string {
	cfg := logBoxConfig{
		maskFields: normalizeMaskFields(SensitiveFields),
		fieldWidth: defaultLogBoxFieldWidth,
		now:        time.Now,
	}
	for _, opt := range opts {
		opt(&cfg)
	}

	status := ""
	if cfg.success != nil {
		if *cfg.success {
			status = " (success)"
		} else {
			status = " (failure)"
		}
	}

	lines := []string{
		"",
		"╔" + logBoxBorder + "╗",
		fmt.Sprintf("║ [%s] %s%s", cfg.now().Format("2006-01-02 15:04:05"), title, status),
		"╠" + logBoxBorder + "╣",
	}

	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		value := fields[key]
		if shouldMaskField(key, cfg.maskFields) && value != nil {
			value = MaskSensitive(fmt.Sprint(value), defaultVisibleChars)
		}
		lines = append(lines, fmt.Sprintf("║ %-*s %v", cfg.fieldWidth, key+":", value))
	}

	lines = append(lines, "╚"+logBoxBorder+"╝")
	return strings.Join(lines, "\n")
}

// MaskSensitive masks a sensitive string, keeping only a few leading and trailing characters.
func MaskSensitive(value string, visibleChars ...int) string {
	visible := defaultVisibleChars
	if len(visibleChars) > 0 && visibleChars[0] > 0 {
		visible = visibleChars[0]
	}
	if len(value) <= visible*2 {
		return strings.Repeat("*", len(value))
	}
	return fmt.Sprintf("%s...%s (len=%d)", value[:visible], value[len(value)-visible:], len(value))
}

func normalizeMaskFields(fields map[string]struct{}) map[string]struct{} {
	normalized := make(map[string]struct{}, len(fields))
	for field := range fields {
		normalized[strings.ToLower(field)] = struct{}{}
	}
	return normalized
}

func shouldMaskField(field string, maskFields map[string]struct{}) bool {
	_, ok := maskFields[strings.ToLower(field)]
	return ok
}
