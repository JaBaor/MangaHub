// Command tui is the tview terminal client.
package main

import (
	"log"

	"mangahub/internal/config"
	"mangahub/internal/tui"
)

func main() {
	if err := config.LoadDotEnv(".env"); err != nil {
		log.Fatalf("tui: reading .env: %v", err)
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("tui: config: %v", err)
	}

	tui.ApplyTheme() // must run before any widget is created
	frame, err := tui.NewApplication(cfg)
	if err != nil {
		log.Fatalf("tui: application: %v", err)
	}

	if err := frame.Run(); err != nil {
		log.Fatalf("tui: %v", err)
	}
}
