package logger

import (
	"sync"
	"testing"

	"go.uber.org/zap"
)

// TestGet_ConcurrentFirstUse is a regression test for the lazy default logger:
// the first log calls may come from several goroutines before Init has run.
// Run with -race to catch unsynchronized initialization.
func TestGet_ConcurrentFirstUse(t *testing.T) {
	previous := log.Swap(nil)
	t.Cleanup(func() { log.Store(previous) })

	const goroutines = 16
	loggers := make([]*zap.Logger, goroutines)

	var wg sync.WaitGroup
	for i := range goroutines {
		wg.Go(func() {
			loggers[i] = Get()
		})
	}
	wg.Wait()

	for i, l := range loggers {
		if l == nil {
			t.Fatalf("goroutine %d got a nil logger", i)
		}
		if l != loggers[0] {
			t.Fatalf("goroutine %d got a different logger instance", i)
		}
	}
}

func TestInit_ReplacesDefaultLogger(t *testing.T) {
	previous := log.Swap(nil)
	t.Cleanup(func() { log.Store(previous) })

	fallback := Get()

	if err := Init("debug", "json"); err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	configured := Get()
	if configured == fallback {
		t.Fatal("Init() did not replace the default logger")
	}
	if !configured.Core().Enabled(zap.DebugLevel) {
		t.Error("Init(\"debug\", ...) logger does not enable debug level")
	}
}
