package logger

import (
	"context"
	"os"
	"sync/atomic"

	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// log holds the process-wide logger. It is an atomic pointer so the lazy
// default in Get is safe when the first log calls come from several goroutines.
var log atomic.Pointer[zap.Logger]

// Init initializes the logger.
func Init(level string, format string) error {
	log.Store(newLogger(level, format))
	return nil
}

// newLogger builds a logger for the given level and output format.
func newLogger(level string, format string) *zap.Logger {
	var zapLevel zapcore.Level
	switch level {
	case "debug":
		zapLevel = zapcore.DebugLevel
	case "info":
		zapLevel = zapcore.InfoLevel
	case "warn":
		zapLevel = zapcore.WarnLevel
	case "error":
		zapLevel = zapcore.ErrorLevel
	default:
		zapLevel = zapcore.InfoLevel
	}

	encoderConfig := zapcore.EncoderConfig{
		TimeKey:        "time",
		LevelKey:       "level",
		NameKey:        "logger",
		CallerKey:      "caller",
		MessageKey:     "msg",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.CapitalColorLevelEncoder, // colored output
		EncodeTime:     zapcore.TimeEncoderOfLayout("2006-01-02 15:04:05"),
		EncodeDuration: zapcore.SecondsDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	}

	var encoder zapcore.Encoder
	if format == "json" {
		encoderConfig.EncodeLevel = zapcore.LowercaseLevelEncoder // no colors needed for JSON format
		encoder = zapcore.NewJSONEncoder(encoderConfig)
	} else {
		encoder = zapcore.NewConsoleEncoder(encoderConfig)
	}

	core := zapcore.NewCore(
		encoder,
		zapcore.AddSync(os.Stdout),
		zapLevel,
	)

	return zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1))
}

// Get returns the logger instance, falling back to a default info/console
// logger when Init has not been called yet.
func Get() *zap.Logger {
	if l := log.Load(); l != nil {
		return l
	}

	// CompareAndSwap keeps a concurrent Init (or another first use) from being
	// overwritten by this default.
	log.CompareAndSwap(nil, newLogger("info", "console"))
	return log.Load()
}

// Ctx returns the logger for work done on behalf of ctx: its entries carry the
// trace_id and span_id of the span active in ctx, so the log lines of one
// request, job run or message can be found from its trace and the other way
// round. Without an active span it is the plain logger.
//
//	logger.Ctx(ctx).Info("order settled", zap.Stringer("order_id", id))
func Ctx(ctx context.Context) *zap.Logger {
	// The stored logger skips one frame for the package-level helpers below;
	// the returned one is called directly.
	l := Get().WithOptions(zap.AddCallerSkip(-1))
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return l
	}
	return l.With(zap.String("trace_id", sc.TraceID().String()), zap.String("span_id", sc.SpanID().String()))
}

// Replace swaps the process-wide logger and returns the function that puts the
// previous one back. It exists for tests that assert on what is logged.
func Replace(l *zap.Logger) (restore func()) {
	previous := log.Swap(l)
	return func() { log.Store(previous) }
}

// Debug logs a debug message.
func Debug(msg string, fields ...zap.Field) {
	Get().Debug(msg, fields...)
}

// Info logs an info message.
func Info(msg string, fields ...zap.Field) {
	Get().Info(msg, fields...)
}

// Warn logs a warning message.
func Warn(msg string, fields ...zap.Field) {
	Get().Warn(msg, fields...)
}

// Error logs an error message.
func Error(msg string, fields ...zap.Field) {
	Get().Error(msg, fields...)
}

// Fatal logs a fatal message and exits.
func Fatal(msg string, fields ...zap.Field) {
	Get().Fatal(msg, fields...)
}

// Sync flushes any buffered log entries.
func Sync() error {
	if l := log.Load(); l != nil {
		return l.Sync()
	}
	return nil
}
