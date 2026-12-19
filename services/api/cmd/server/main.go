package main

import (
	"flag"
	"log"

	"dexter/services/api/internal/bootstrap"
)

func main() {
	// Parse command-line flags
	configPath := flag.String("config", "config/config.yaml", "path to the config file")
	flag.Parse()

	// Assemble the application (internal/bootstrap/assemble.go)
	application, err := bootstrap.InitializeApp(*configPath)
	if err != nil {
		log.Fatalf("Failed to initialize application: %v", err)
	}

	// Run the application
	if err := application.Run(); err != nil {
		log.Fatalf("Application error: %v", err)
	}
}
