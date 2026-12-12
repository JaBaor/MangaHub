package style

import (
	"fmt"
	"hash/fnv"
	"strings"

	"mangahub/internal/contracts"
)

// Tag wraps text in a tview color tag, e.g. "[#5eead4]text[-]".
// The caller must escape untrusted text first with tview.Escape, otherwise a
// chat message like "[red]" would be interpreted as a style tag.
func Tag(c uint32, text string) string {
	return "[" + Hex(c) + "]" + text + "[-]"
}

// ProgressBar draws a plain-text bar of the given width, e.g. "████░░░░".
// cur is clamped to [0,total]. Any progress above zero shows at least one
// filled cell so a started series never looks untouched. total <= 0 draws an
// empty bar.
func ProgressBar(cur, total, width int) string {
	if width <= 0 {
		return ""
	}
	filled := 0
	if total > 0 && cur > 0 {
		if cur >= total {
			filled = width
		} else {
			filled = cur * width / total
			if filled == 0 {
				filled = 1
			}
		}
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

// ProgressLabel formats "25/37", or "25/?" when the total is unknown.
func ProgressLabel(cur, total int) string {
	if total <= 0 {
		return fmt.Sprintf("%d/?", cur)
	}
	return fmt.Sprintf("%d/%d", cur, total)
}

// StatusColor maps a library status (reading, completed, plan-to-read) or a
// manga status (ongoing, completed, hiatus) to a palette color.
func StatusColor(status string) uint32 {
	switch status {
	case contracts.StatusReading:
		return Accent
	case contracts.StatusCompleted, "ongoing":
		return Success
	case "hiatus":
		return Warn
	case contracts.StatusPlanToRead:
		return Muted
	}
	return Muted
}

// StatusTag returns the status word in its status color.
func StatusTag(status string) string { return Tag(StatusColor(status), status) }

// userColors are soft pastel tones that stay readable on the dark background.
var userColors = []uint32{
	0x7dd3fc, // sky
	0xc4b5fd, // violet
	0xf9a8d4, // pink
	0xfdba74, // orange
	0xa7f3d0, // mint
	0xfde68a, // yellow
	0x93c5fd, // blue
	0xfca5a5, // rose
}

// UserColor picks a stable color for a username (case-insensitive), so each
// person keeps the same color in the chat.
func UserColor(name string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(name)))
	return userColors[int(h.Sum32())%len(userColors)]
}

// Truncate shortens s to at most max runes, ending with "…" when cut.
// It counts runes, not terminal cells, so wide (CJK) characters may still
// overflow a column slightly.
func Truncate(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	return string(r[:max-1]) + "…"
}
