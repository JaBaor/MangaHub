// Package tui holds the shared look and the application frame of the MangaHub
// terminal client. Screens (browser, library, chat, alerts) plug into Frame.
package tui

import (
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"mangahub/internal/tui/style"
)

// color converts a palette value to a tcell color (truecolor; terminals
// without it fall back to the nearest 256-color approximation).
func color(c uint32) tcell.Color { return tcell.NewHexColor(int32(c)) }

// ApplyTheme sets tview's global styles and rounded borders.
//
// Call it ONCE at startup, BEFORE creating any widget: tview widgets read
// tview.Styles when they are constructed, so widgets built earlier keep the
// default colors.
func ApplyTheme() {
	s := &tview.Styles
	s.PrimitiveBackgroundColor = color(style.Bg)
	s.ContrastBackgroundColor = color(style.Surface)
	s.MoreContrastBackgroundColor = color(style.Raised)
	s.BorderColor = color(style.Border)
	s.TitleColor = color(style.Muted)
	s.GraphicsColor = color(style.Border)
	s.PrimaryTextColor = color(style.Text)
	s.SecondaryTextColor = color(style.Muted)
	s.TertiaryTextColor = color(style.Accent)
	s.InverseTextColor = color(style.Bg)
	s.ContrastSecondaryTextColor = color(style.Muted)

	// Rounded corners. tview draws focused boxes with double lines by default,
	// so the *Focus variants are set to the same runes. Focus is shown with the
	// accent color instead (see StylePanel).
	b := &tview.Borders
	b.Horizontal, b.HorizontalFocus = '─', '─'
	b.Vertical, b.VerticalFocus = '│', '│'
	b.TopLeft, b.TopLeftFocus = '╭', '╭'
	b.TopRight, b.TopRightFocus = '╮', '╮'
	b.BottomLeft, b.BottomLeftFocus = '╰', '╰'
	b.BottomRight, b.BottomRightFocus = '╯', '╯'
}

// StylePanel gives a widget the standard panel look: rounded dim border with a
// small muted title, one column of inner padding, and an accent-colored border
// while the widget has focus.
//
// Pass the widget's embedded box, e.g. StylePanel(list.Box, "Results").
// Use it on leaf widgets (List, Table, TextView, InputField); container widgets
// such as Flex or Form delegate focus to their children, so they never receive
// the focus callback.
func StylePanel(b *tview.Box, title string) *tview.Box {
	b.SetBorder(true).
		SetBorderColor(color(style.Border)).
		SetBorderPadding(0, 0, 1, 1)
	if title != "" {
		b.SetTitle(" " + title + " ").SetTitleAlign(tview.AlignLeft)
	}
	b.SetFocusFunc(func() { b.SetBorderColor(color(style.Accent)) })
	b.SetBlurFunc(func() { b.SetBorderColor(color(style.Border)) })
	return b
}
