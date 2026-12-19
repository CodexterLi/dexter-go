package main

import (
	"flag"
	"log"

	"dexter/services/worker/internal/bootstrap"
	"dexter/services/worker/internal/config"
)

// Worker is a standalone program that listens for blockchain events
// and dispatches them to the api service via gRPC.
func main() {
	// Parse command-line flags
	configPath := flag.String("config", "config/config.yaml", "path to the config file")
	flag.Parse()

	// Load configuration
	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// Create the application instance
	app, err := bootstrap.NewApp(cfg)
	if err != nil {
		log.Fatalf("Failed to initialize worker: %v", err)
	}

	// Run the application
	if err := app.Run(); err != nil {
		log.Fatalf("Worker error: %v", err)
	}
}
