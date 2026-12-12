package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"mangahub/internal/tui/style"
)

// AddDemoScreens fills the frame with four sample screens that use fake data,
// so the look can be judged before the real screens exist.
func AddDemoScreens(f *Frame) {
	f.AddScreen(Screen{
		Name: "browse", Title: "Browse", Body: demoBrowse(),
		Hints: []Hint{{"↑↓", "move"}, {"/", "search"}, {"a", "add to library"}},
	})
	f.AddScreen(Screen{
		Name: "library", Title: "Library", Body: demoLibrary(),
		Hints: []Hint{{"↑↓", "move"}, {"enter", "update chapter"}},
	})
	f.AddScreen(Screen{
		Name: "chat", Title: "Chat", Body: demoChat(f.App),
		Hints: []Hint{{"i", "type a message"}, {"esc", "stop typing"}},
	})
	f.AddScreen(Screen{
		Name: "alerts", Title: "Alerts", Body: demoAlerts(),
		Hints: []Hint{{"c", "clear"}},
	})
}

type demoManga struct {
	title, author, status, genres, blurb string
	chapters                             int
}

func demoBrowse() tview.Primitive {
	data := []demoManga{
		{"One Piece", "Eiichiro Oda", "ongoing", "action · adventure", "A pirate crew searches for the legendary treasure.", 1100},
		{"Naruto", "Masashi Kishimoto", "completed", "action · fantasy", "An outcast ninja dreams of becoming the village leader.", 700},
		{"Vagabond", "Takehiko Inoue", "hiatus", "historical · drama", "The long road of the swordsman Miyamoto Musashi.", 327},
		{"Monster", "Naoki Urasawa", "completed", "thriller · mystery", "A surgeon hunts the patient he once saved.", 162},
	}

	list := tview.NewList().ShowSecondaryText(false)
	list.SetHighlightFullLine(true).
		SetMainTextColor(color(style.Text)).
		SetSelectedTextColor(color(style.Accent)).
		SetSelectedBackgroundColor(color(style.Raised))
	StylePanel(list.Box, "Results")

	details := tview.NewTextView()
	details.SetDynamicColors(true).SetWrap(true)
	StylePanel(details.Box, "Details")

	show := func(i int) {
		m := data[i]
		details.SetText(fmt.Sprintf("[::b]%s[-:-:-]\n%s\n%s · %s · %d ch\n\n%s",
			tview.Escape(m.title),
			style.Tag(style.Muted, tview.Escape(m.author)),
			style.StatusTag(m.status), style.Tag(style.Muted, m.genres), m.chapters,
			tview.Escape(m.blurb)))
	}
	for _, m := range data {
		list.AddItem(m.title, "", 0, nil)
	}
	list.SetChangedFunc(func(i int, _, _ string, _ rune) { show(i) })
	show(0)

	return tview.NewFlex().
		AddItem(list, 0, 2, true).
		AddItem(details, 0, 3, false)
}

func demoLibrary() tview.Primitive {
	rows := []struct {
		title, status string
		cur, total    int
	}{
		{"One Piece", "reading", 25, 1100},
		{"Naruto", "completed", 700, 700},
		{"Vagabond", "plan-to-read", 0, 327},
		{"Monster", "reading", 120, 162},
	}

	t := tview.NewTable().SetSelectable(true, false)
	t.SetSelectedStyle(tcell.StyleDefault.
		Background(color(style.Raised)).
		Foreground(color(style.Accent)))

	for c, h := range []string{"Title", "Status", "Progress", ""} {
		t.SetCell(0, c, tview.NewTableCell(h).
			SetTextColor(color(style.Muted)).
			SetSelectable(false).
			SetExpansion(1))
	}
	for r, row := range rows {
		t.SetCell(r+1, 0, tview.NewTableCell(row.title).SetTextColor(color(style.Text)).SetExpansion(1))
		t.SetCell(r+1, 1, tview.NewTableCell(row.status).SetTextColor(color(style.StatusColor(row.status))).SetExpansion(1))
		t.SetCell(r+1, 2, tview.NewTableCell(style.ProgressBar(row.cur, row.total, 16)).SetTextColor(color(style.Accent)).SetExpansion(1))
		t.SetCell(r+1, 3, tview.NewTableCell(style.ProgressLabel(row.cur, row.total)).SetTextColor(color(style.Muted)).SetExpansion(1))
	}
	t.SetFixed(1, 0)
	t.Select(1, 0)
	StylePanel(t.Box, "My library")
	return t
}

func demoChat(app *tview.Application) tview.Primitive {
	line := func(user, text string, ts time.Time) string {
		return fmt.Sprintf("%s  %s  %s\n",
			style.Tag(style.Muted, ts.Format("15:04")),
			style.Tag(style.UserColor(user), tview.Escape(user)),
			tview.Escape(text))
	}

	feed := tview.NewTextView()
	feed.SetDynamicColors(true)
	StylePanel(feed.Box, "# general")
	now := time.Now()
	fmt.Fprint(feed, line("alice", "Chapter 26 is out!", now.Add(-4*time.Minute)))
	fmt.Fprint(feed, line("bob", "No spoilers please [red] (tags in messages are escaped)", now.Add(-3*time.Minute)))
	fmt.Fprint(feed, line("alice", "Too late, the ending is wild.", now.Add(-1*time.Minute)))

	input := tview.NewInputField().SetLabel("› ").SetPlaceholder("Press i to type · esc to stop")
	input.SetLabelColor(color(style.Accent))
	input.SetFieldBackgroundColor(color(style.Surface))
	input.SetDoneFunc(func(k tcell.Key) {
		switch k {
		case tcell.KeyEscape:
			app.SetFocus(feed)
		case tcell.KeyEnter:
			text := strings.TrimSpace(input.GetText())
			if text == "" {
				return
			}
			fmt.Fprint(feed, line("you", text, time.Now()))
			input.SetText("")
			feed.ScrollToEnd()
		}
	})

	// The feed has focus by default. "i" or Enter jumps into the input.
	feed.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyEnter || (ev.Key() == tcell.KeyRune && ev.Rune() == 'i') {
			app.SetFocus(input)
			return nil
		}
		return ev
	})

	return tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(feed, 0, 1, true).
		AddItem(input, 1, 0, false)
}

func demoAlerts() tview.Primitive {
	v := tview.NewTextView()
	v.SetDynamicColors(true)
	StylePanel(v.Box, "Notifications")
	dot := style.Tag(style.Warn, "●")
	fmt.Fprintf(v, "%s  New chapter  %s  ch. 1101   %s\n", dot, "One Piece", style.Tag(style.Muted, "2m ago"))
	fmt.Fprintf(v, "%s  New chapter  %s  ch. 328    %s\n", dot, "Vagabond", style.Tag(style.Muted, "1h ago"))
	return v
}
