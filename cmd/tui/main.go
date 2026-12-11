// Command tui is the tview terminal client. Member B implements this.
package main

import (
	"log"

	"mangahub/internal/config"
)

func main() {
	if err := config.LoadDotEnv(".env"); err != nil {
		log.Fatalf("tui: reading .env: %v", err)
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("tui: config: %v", err)
	}
	// TODO(Member B): build the tview app. All network goroutines must update
	// widgets through app.QueueUpdateDraw.
	log.Printf("tui: api=%s ws=%s tcp=%s udp=%s - not implemented yet",
		cfg.APIURL, cfg.WSURL, cfg.TCPServer, cfg.UDPServer)
}
