// Command tui is the tview terminal client. Member B implements this.
//
// Right now it starts in DEMO MODE: fake data, no network.
package main

import (
	"log"
	"time"

	"github.com/rivo/tview"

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
	app := tview.NewApplication()
	frame := tui.NewFrame(app)

	// TODO(Member B): replace the demo screens with the real ones (login first,
	// frame.SetLocked(true) until login succeeds). All network goroutines must
	// update widgets through app.QueueUpdateDraw.
	tui.AddDemoScreens(frame)
	frame.SetLocked(false)
	frame.SetUser("demo")
	frame.SetConnection(tui.Connected)
	frame.SetBadge("alerts", 2)
	frame.Show("browse")
	frame.Toast("demo mode · API would be "+cfg.APIURL, tui.LevelInfo, 6*time.Second)

	if err := frame.Run(); err != nil {
		log.Fatalf("tui: %v", err)
	}
}
