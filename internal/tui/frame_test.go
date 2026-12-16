package tui

import (
	"testing"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestTabMovesFocusAroundScreenControls(t *testing.T) {
	app := tview.NewApplication()
	f := NewFrame(app)
	a, b, c := tview.NewButton("A"), tview.NewButton("B"), tview.NewButton("C")
	f.AddScreen(Screen{
		Name: "controls", Body: tview.NewFlex().AddItem(a, 1, 0, true).AddItem(b, 1, 0, true).AddItem(c, 1, 0, true),
		FocusOrder: []tview.Primitive{a, b, c}, InitialFocus: a,
	})
	f.SetLocked(false)
	f.Show("controls")
	if app.GetFocus() != a {
		t.Fatal("screen did not receive initial focus")
	}
	f.handleKey(tcell.NewEventKey(tcell.KeyTab, 0, tcell.ModNone))
	if app.GetFocus() != b {
		t.Fatal("Tab did not advance focus")
	}
	f.handleKey(tcell.NewEventKey(tcell.KeyBacktab, 0, tcell.ModNone))
	if app.GetFocus() != a {
		t.Fatal("Shift+Tab did not move focus backward")
	}
	f.handleKey(tcell.NewEventKey(tcell.KeyBacktab, 0, tcell.ModNone))
	if app.GetFocus() != c {
		t.Fatal("backward focus did not wrap")
	}
	f.handleKey(tcell.NewEventKey(tcell.KeyTab, 0, tcell.ModNone))
	if app.GetFocus() != a {
		t.Fatal("forward focus did not wrap")
	}
}

func TestTabLeavesNativeFormNavigationAlone(t *testing.T) {
	app := tview.NewApplication()
	f := NewFrame(app)
	f.SetLocked(false)
	f.AddScreen(Screen{Name: "form", Body: tview.NewForm()})
	f.Show("form")
	ev := tcell.NewEventKey(tcell.KeyTab, 0, tcell.ModNone)
	if got := f.handleKey(ev); got != ev {
		t.Fatal("Tab was intercepted without a focus order")
	}
}

func TestCtrlLInvokesLogoutOnlyWhenUnlocked(t *testing.T) {
	app := tview.NewApplication()
	f := NewFrame(app)
	called := false
	f.SetLogoutHandler(func() { called = true })
	ev := tcell.NewEventKey(tcell.KeyCtrlL, 0, tcell.ModNone)
	if got := f.handleKey(ev); got != ev || called {
		t.Fatal("Ctrl+L should not log out while the frame is locked")
	}
	f.SetLocked(false)
	if got := f.handleKey(ev); got != nil || !called {
		t.Fatal("Ctrl+L did not invoke logout on an unlocked frame")
	}
}
