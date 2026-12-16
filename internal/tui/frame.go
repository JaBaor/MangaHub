package tui

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"mangahub/internal/tui/style"
)

// ConnState is the single connection indicator shown in the header.
type ConnState int

// Connection states.
const (
	Disconnected ConnState = iota
	Connecting
	Connected
)

// Level picks the color of a toast.
type Level int

// Toast levels.
const (
	LevelInfo Level = iota
	LevelSuccess
	LevelWarn
	LevelError
)

func levelColor(l Level) uint32 {
	switch l {
	case LevelSuccess:
		return style.Success
	case LevelWarn:
		return style.Warn
	case LevelError:
		return style.Danger
	}
	return style.Accent
}

// Hint is one entry of the bottom key-hint bar.
type Hint struct{ Key, Action string }

// Screen is one page of the application.
type Screen struct {
	Name  string          // unique id used with Show and SetBadge, e.g. "browse"
	Title string          // tab label, e.g. "Browse"
	Body  tview.Primitive // the page content
	// FocusOrder lists the controls visited by Tab and Shift+Tab. When empty,
	// tview's native form navigation remains in control.
	FocusOrder   []tview.Primitive
	InitialFocus tview.Primitive
	Hints        []Hint // shown in the footer while this screen is active
	Hidden       bool   // true = no tab (e.g. the login screen)
	OnShow       func() // optional; runs on the UI goroutine after the screen is shown
}

const helpPage = "__help"

// Frame is the persistent chrome around every screen:
//
//	header   app name (left), connection + user (right)
//	tabs     one row, numbered, with unread badges
//	body     the active screen
//	footer   key hints, or a transient toast message
//
// Threading: the Set* methods and Toast are safe to call from any goroutine
// (they only store state and queue a redraw). AddScreen and Show must be
// called before Run, or from the UI goroutine (an input handler or a
// QueueUpdateDraw callback).
type Frame struct {
	App  *tview.Application
	Root *tview.Flex

	brand, status, tabs, footer *tview.TextView
	pages                       *tview.Pages
	helpView                    *tview.TextView

	mu       sync.Mutex
	screens  []Screen
	active   string
	conn     ConnState
	user     string
	badges   map[string]int
	locked   bool // true = before login: no tabs, no global shortcuts
	toast    string
	toastLvl Level
	toastSeq int

	helpOpen          bool // only touched on the UI goroutine
	onStop            func()
	logoutHandler     func()
	contextKeyHandler func(active string, ev *tcell.EventKey) bool
}

// NewFrame builds the layout. Call ApplyTheme first.
func NewFrame(app *tview.Application) *Frame {
	f := &Frame{App: app, badges: map[string]int{}, locked: true}

	f.brand = newLabel(tview.AlignLeft)
	f.status = newLabel(tview.AlignRight)
	f.tabs = newLabel(tview.AlignLeft)
	f.footer = newLabel(tview.AlignLeft)
	f.pages = tview.NewPages()

	top := tview.NewFlex().
		AddItem(f.brand, 0, 1, false).
		AddItem(f.status, 0, 2, false)

	f.Root = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(top, 1, 0, false).
		AddItem(newDivider(), 1, 0, false).
		AddItem(f.tabs, 1, 0, false).
		AddItem(f.pages, 0, 1, true).
		AddItem(newDivider(), 1, 0, false).
		AddItem(f.footer, 1, 0, false)

	f.helpView = newLabel(tview.AlignLeft)
	f.helpView.SetText(helpText())
	StylePanel(f.helpView.Box, "Keys")

	f.render()
	return f
}

// AddScreen registers a screen. It does not show it; call Show.
func (f *Frame) AddScreen(s Screen) {
	f.mu.Lock()
	f.screens = append(f.screens, s)
	f.mu.Unlock()
	f.pages.AddPage(s.Name, s.Body, true, false)
}

// SetScreenHidden controls whether a screen appears in the tab bar and keyboard cycle.
func (f *Frame) SetScreenHidden(name string, hidden bool) {
	f.mu.Lock()
	for i := range f.screens {
		if f.screens[i].Name == name {
			f.screens[i].Hidden = hidden
			break
		}
	}
	f.mu.Unlock()
	f.render()
}

// Show switches to the named screen and focuses its body.
func (f *Frame) Show(name string) {
	f.mu.Lock()
	var body tview.Primitive
	var initialFocus tview.Primitive
	var onShow func()
	found := false
	for i := range f.screens {
		if f.screens[i].Name == name {
			body, onShow, initialFocus, found = f.screens[i].Body, f.screens[i].OnShow, f.screens[i].InitialFocus, true
			break
		}
	}
	if found {
		f.active = name
	}
	f.mu.Unlock()
	if !found {
		return
	}
	f.pages.SwitchToPage(name)
	if initialFocus != nil {
		f.App.SetFocus(initialFocus)
	} else {
		f.App.SetFocus(body)
	}
	f.render()
	if onShow != nil {
		onShow()
	}
}

// SetLocked hides the tabs and global shortcuts. Use true on the login screen
// and false after a successful login.
func (f *Frame) SetLocked(locked bool) {
	f.mu.Lock()
	f.locked = locked
	f.mu.Unlock()
	f.refresh()
}

// SetConnection updates the dot in the header.
func (f *Frame) SetConnection(s ConnState) {
	f.mu.Lock()
	f.conn = s
	f.mu.Unlock()
	f.refresh()
}

// SetUser shows the logged-in username in the header ("" hides it).
func (f *Frame) SetUser(name string) {
	f.mu.Lock()
	f.user = name
	f.mu.Unlock()
	f.refresh()
}

// SetBadge shows an unread count next to a tab (0 clears it).
func (f *Frame) SetBadge(screen string, n int) {
	f.mu.Lock()
	f.badges[screen] = n
	f.mu.Unlock()
	f.refresh()
}

// Toast replaces the key hints with a message for duration d, then restores
// them. The message is escaped, so user text is safe to pass.
func (f *Frame) Toast(msg string, level Level, d time.Duration) {
	f.mu.Lock()
	f.toast, f.toastLvl = msg, level
	f.toastSeq++
	seq := f.toastSeq
	f.mu.Unlock()
	f.refresh()

	time.AfterFunc(d, func() {
		f.mu.Lock()
		if f.toastSeq == seq { // a newer toast keeps its own timer
			f.toast = ""
		}
		f.mu.Unlock()
		f.refresh()
	})
}

// Run installs the global key handling and starts the application. It blocks
// until the app stops.
func (f *Frame) Run() error {
	f.App.SetInputCapture(f.handleKey)
	f.App.EnableMouse(true)
	err := f.App.SetRoot(f.Root, true).Run()
	f.mu.Lock()
	onStop := f.onStop
	f.mu.Unlock()
	if onStop != nil {
		onStop()
	}
	return err
}

// SetOnStop installs cleanup that runs after the application exits.
func (f *Frame) SetOnStop(fn func()) {
	f.mu.Lock()
	f.onStop = fn
	f.mu.Unlock()
}

// SetContextKeyHandler registers an application shortcut handler. It runs on
// the UI goroutine after the frame's reserved shortcuts and only when focus is
// not in a text input.
func (f *Frame) SetContextKeyHandler(fn func(active string, ev *tcell.EventKey) bool) {
	f.contextKeyHandler = fn
}

// SetLogoutHandler registers the Ctrl+L action for authenticated screens.
func (f *Frame) SetLogoutHandler(fn func()) { f.logoutHandler = fn }

// QueueUpdateDraw marshals a callback onto tview's UI goroutine. Call it from
// network goroutines; callbacks already running on the UI goroutine must not
// call it synchronously.
func (f *Frame) QueueUpdateDraw(fn func()) {
	f.App.QueueUpdateDraw(fn)
}

// refresh redraws from any goroutine. QueueUpdateDraw runs in its own
// goroutine so this never blocks, even when called from a tview callback.
func (f *Frame) refresh() { go f.App.QueueUpdateDraw(f.render) }

// render rewrites the header, tabs and footer from the current state.
func (f *Frame) render() {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.brand.SetText(" " + style.Tag(style.Accent, "◆") + " [::b]MangaHub[-:-:-]")

	var conn string
	switch f.conn {
	case Connected:
		conn = style.Tag(style.Success, "●") + " " + style.Tag(style.Muted, "connected")
	case Connecting:
		conn = style.Tag(style.Warn, "◌") + " " + style.Tag(style.Muted, "connecting…")
	default:
		conn = style.Tag(style.Danger, "●") + " " + style.Tag(style.Muted, "offline")
	}
	if f.user != "" {
		conn += style.Tag(style.Border, "  │  ") + style.Tag(style.Text, tview.Escape(f.user))
	}
	f.status.SetText(conn + " ")

	// Tabs
	if f.locked {
		f.tabs.SetText("")
	} else {
		var b strings.Builder
		b.WriteString(" ")
		n := 0
		for _, s := range f.screens {
			if s.Hidden {
				continue
			}
			n++
			label := fmt.Sprintf(" %d %s ", n, tview.Escape(s.Title))
			if s.Name == f.active {
				b.WriteString("[" + style.Hex(style.Accent) + "::bu]" + label + "[-:-:-]")
			} else {
				b.WriteString(style.Tag(style.Muted, label))
			}
			if c := f.badges[s.Name]; c > 0 {
				b.WriteString(style.Tag(style.Warn, fmt.Sprintf("+%d", c)))
			}
			b.WriteString(" ")
		}
		f.tabs.SetText(b.String())
	}

	// Footer: toast wins over hints.
	if f.toast != "" {
		f.footer.SetText(" " + style.Tag(levelColor(f.toastLvl), "● ") + tview.Escape(f.toast))
		return
	}
	var hints []Hint
	for _, s := range f.screens {
		if s.Name == f.active {
			hints = append(hints, s.Hints...)
		}
	}
	if !f.locked {
		hints = append(hints, Hint{"ctrl+l", "log out"}, Hint{"h", "help"}, Hint{"q", "quit"})
	}
	parts := make([]string, 0, len(hints))
	for _, h := range hints {
		parts = append(parts, style.Tag(style.Accent, tview.Escape(h.Key))+" "+style.Tag(style.Muted, tview.Escape(h.Action)))
	}
	f.footer.SetText(" " + strings.Join(parts, "   "))
}

// ---- keyboard ----

// typing reports whether the focused widget takes text input, in which case
// single-key shortcuts must not be stolen from it.
func typing(p tview.Primitive) bool {
	switch p.(type) {
	case *tview.InputField, *tview.TextArea:
		return true
	}
	return false
}

func (f *Frame) handleKey(ev *tcell.EventKey) *tcell.EventKey {
	if f.helpOpen {
		if ev.Key() == tcell.KeyEscape || (ev.Key() == tcell.KeyRune && (ev.Rune() == '?' || ev.Rune() == 'h' || ev.Rune() == 'q')) {
			f.closeHelp()
		}
		return nil // swallow everything while the overlay is open
	}

	f.mu.Lock()
	locked := f.locked
	f.mu.Unlock()
	if locked {
		return ev
	}
	if ev.Key() == tcell.KeyCtrlL {
		if f.logoutHandler != nil {
			f.logoutHandler()
			return nil
		}
		return ev
	}
	if ev.Key() == tcell.KeyTab || ev.Key() == tcell.KeyBacktab || (ev.Key() == tcell.KeyRune && ev.Rune() == '\t') {
		if f.moveFocus(ev.Key() == tcell.KeyBacktab || ev.Modifiers()&tcell.ModShift != 0) {
			return nil
		}
		return ev
	}

	switch ev.Key() {
	case tcell.KeyCtrlN:
		f.cycle(1)
		return nil
	case tcell.KeyCtrlP:
		f.cycle(-1)
		return nil
	case tcell.KeyRune:
		if typing(f.App.GetFocus()) {
			return ev
		}
		f.mu.Lock()
		active, handler := f.active, f.contextKeyHandler
		f.mu.Unlock()
		if handler != nil && handler(active, ev) {
			return nil
		}
		r := ev.Rune()
		switch {
		case r >= '1' && r <= '9':
			f.showNth(int(r - '1'))
			return nil
		case r == '?' || r == 'h':
			f.openHelp()
			return nil
		case r == 'q':
			f.App.Stop()
			return nil
		}
	}
	return ev
}

func (f *Frame) moveFocus(backward bool) bool {
	f.mu.Lock()
	var order []tview.Primitive
	for _, s := range f.screens {
		if s.Name == f.active {
			order = s.FocusOrder
			break
		}
	}
	f.mu.Unlock()
	if len(order) == 0 {
		return false
	}
	current := f.App.GetFocus()
	index := -1
	for i, p := range order {
		if p == current {
			index = i
			break
		}
	}
	if index < 0 {
		if backward {
			index = 0
		} else {
			index = -1
		}
	}
	delta := 1
	if backward {
		delta = -1
	}
	f.App.SetFocus(order[(index+delta+len(order))%len(order)])
	return true
}

func (f *Frame) visibleLocked() []string {
	var names []string
	for _, s := range f.screens {
		if !s.Hidden {
			names = append(names, s.Name)
		}
	}
	return names
}

func (f *Frame) showNth(n int) {
	f.mu.Lock()
	names := f.visibleLocked()
	f.mu.Unlock()
	if n >= 0 && n < len(names) {
		f.Show(names[n])
	}
}

func (f *Frame) cycle(delta int) {
	f.mu.Lock()
	names := f.visibleLocked()
	cur := -1
	for i, n := range names {
		if n == f.active {
			cur = i
		}
	}
	f.mu.Unlock()
	if cur < 0 {
		return
	}
	f.Show(names[(cur+delta+len(names))%len(names)])
}

func (f *Frame) openHelp() {
	f.helpOpen = true
	// AddPage with an existing name replaces it and moves it to the end,
	// so the overlay is drawn on top of the current screen.
	f.pages.AddPage(helpPage, center(f.helpView, 48, 11), true, true)
	f.App.SetFocus(f.helpView)
}

func (f *Frame) closeHelp() {
	f.helpOpen = false
	f.pages.HidePage(helpPage)
	f.mu.Lock()
	var body tview.Primitive
	for _, s := range f.screens {
		if s.Name == f.active {
			body = s.Body
		}
	}
	f.mu.Unlock()
	if body != nil {
		f.App.SetFocus(body)
	}
}

func helpText() string {
	row := func(k, d string) string {
		return " " + style.Tag(style.Accent, fmt.Sprintf("%-10s", k)) + style.Tag(style.Muted, d) + "\n"
	}
	return row("1-9", "switch screen") +
		row("ctrl+n/p", "next / previous screen") +
		row("ctrl+l", "log out") +
		row("h or ?", "toggle this help") +
		row("q", "quit (not while typing)") +
		row("esc", "close overlay / go back") +
		row("ctrl+c", "quit from anywhere")
}

// ---- small building blocks ----

func newLabel(align int) *tview.TextView {
	tv := tview.NewTextView()
	tv.SetDynamicColors(true).SetTextAlign(align)
	return tv
}

// newDivider draws a one-row horizontal rule across its whole width.
func newDivider() *tview.Box {
	st := tcell.StyleDefault.Foreground(color(style.Border)).Background(color(style.Bg))
	return tview.NewBox().SetDrawFunc(func(s tcell.Screen, x, y, w, h int) (int, int, int, int) {
		for i := 0; i < w; i++ {
			s.SetContent(x+i, y, '─', nil, st)
		}
		return x, y, w, h
	})
}

// center places p in the middle of the screen at a fixed size.
func center(p tview.Primitive, w, h int) tview.Primitive {
	col := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 0, 1, false).
		AddItem(p, h, 0, true).
		AddItem(nil, 0, 1, false)
	return tview.NewFlex().
		AddItem(nil, 0, 1, false).
		AddItem(col, w, 0, true).
		AddItem(nil, 0, 1, false)
}
