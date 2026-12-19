package bootstrap

import (
	"net/http"
	"net/http/pprof"
	"time"
)

// debugReadHeaderTimeout bounds how long the diagnostics server waits for
// request headers.
const debugReadHeaderTimeout = 5 * time.Second

// newDebugServer builds the optional diagnostics server that exposes
// net/http/pprof on its own listener, separate from the public API port.
// It returns nil when addr is empty, which keeps diagnostics disabled.
//
// Besides the classic profiles this serves /debug/pprof/goroutineleak, which
// reports goroutines blocked on concurrency primitives that can never be
// unblocked (WebSocket pumps, stream consumers, ...).
//
// The handlers are registered on a private mux: importing net/http/pprof also
// registers them on http.DefaultServeMux, which this service never serves.
func newDebugServer(addr string) *http.Server {
	if addr == "" {
		return nil
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)

	return &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: debugReadHeaderTimeout,
	}
}
