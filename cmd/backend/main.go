// Command backend is the Gin server: REST + WebSocket on one port, plus the
// TCP hub and UDP notifier. Member A owns REST/auth/UDP; Member B owns the
// TCP and WebSocket hubs. Both plug in here.
package main

import (
	"log"

	"mangahub/internal/config"
)

func main() {
	if err := config.LoadDotEnv(".env"); err != nil {
		log.Fatalf("backend: reading .env: %v", err)
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("backend: config: %v", err)
	}
	if err := cfg.ValidateBackend(); err != nil {
		log.Fatalf("backend: %v", err)
	}
	// TODO(Member A): open cfg.BackendDB, dial cfg.CatalogAddr (with
	//   cfg.GRPCTimeout deadlines), start Gin on cfg.HTTPAddr, start UDP on cfg.UDPAddr.
	// TODO(Member B): start the TCP hub on cfg.TCPAddr (implements
	//   contracts.ProgressPublisher) and mount the WebSocket hub at /ws.
	log.Printf("backend: http=%s tcp=%s udp=%s catalog=%s - not implemented yet",
		cfg.HTTPAddr, cfg.TCPAddr, cfg.UDPAddr, cfg.CatalogAddr)
}
