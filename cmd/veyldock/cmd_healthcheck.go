package main

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/dml-labs/veyldock/internal/config"
)

// runHealthcheck checks the local VeylDock HTTP server's /api/v1/health endpoint
// and exits 0 if healthy or 1 otherwise. Used as a distroless Docker HEALTHCHECK.
func runHealthcheck(_ []string) {
	cfg := config.Load()
	url := fmt.Sprintf("http://127.0.0.1:%d/api/v1/health", cfg.HTTPPort)
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck failed: %v\n", err)
		os.Exit(1)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "healthcheck returned status %d\n", resp.StatusCode)
		os.Exit(1)
	}
}
