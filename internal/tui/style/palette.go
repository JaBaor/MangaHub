// Package style holds the MangaHub TUI palette and small text helpers. It has
// no tview or tcell imports, so everything here is unit-testable on its own.
package style

import "fmt"

// Palette (hex RGB): neutral grays, one accent, one set of status colors.
const (
	Bg      uint32 = 0x0f1115 // app background
	Surface uint32 = 0x171a22 // input fields, buttons
	Raised  uint32 = 0x222733 // selected row, focused field
	Border  uint32 = 0x2e3440 // idle borders, dividers, empty bar cells
	Text    uint32 = 0xe6e8ee // primary text
	Muted   uint32 = 0x8b91a0 // secondary text, hints, timestamps
	Accent  uint32 = 0x5eead4 // focus, selection, active tab
	Success uint32 = 0x4ade80
	Warn    uint32 = 0xfbbf24
	Danger  uint32 = 0xf87171
)

// Hex formats c as "#rrggbb", the form tview color tags expect.
func Hex(c uint32) string { return fmt.Sprintf("#%06x", c) }
