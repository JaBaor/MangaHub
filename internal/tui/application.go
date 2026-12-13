package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"mangahub/internal/config"
	"mangahub/internal/contracts"
	"mangahub/internal/tui/style"
)

const requestTimeout = 5 * time.Second

type application struct {
	app   *tview.Application
	frame *Frame
	api   *APIClient

	loginName, loginPassword       *tview.InputField
	registerName, registerPassword *tview.InputField
	searchInput                    *tview.InputField
	mangaList                      *tview.List
	mangaDetails                   *tview.TextView
	libraryList                    *tview.List
	libraryDetails                 *tview.TextView
	connectionView                 *tview.TextView
	notificationsView              *tview.TextView
	chatView                       *tview.TextView

	mangaResults   []contracts.Manga
	libraryEntries []contracts.LibraryEntry
	searchSequence uint64
}

// NewApplication builds the real TUI and selects the login screen.
func NewApplication(cfg *config.Config) (*Frame, error) {
	client, err := NewAPIClient(cfg.APIURL, requestTimeout)
	if err != nil {
		return nil, err
	}
	app := tview.NewApplication()
	frame := NewFrame(app)
	a := &application{app: app, frame: frame, api: client}
	a.addLoginScreen()
	a.addRegisterScreen()
	a.addBrowseScreen()
	a.addLibraryScreen()
	a.addDiscussionScreen()
	a.addNotificationsScreen()
	a.addConnectionScreen()
	frame.Show("login")
	return frame, nil
}

func (a *application) addLoginScreen() {
	a.loginName = tview.NewInputField().SetLabel("Username  ").SetFieldWidth(28)
	a.loginPassword = tview.NewInputField().SetLabel("Password  ").SetFieldWidth(28).SetMaskCharacter('*')
	form := tview.NewForm().
		AddFormItem(a.loginName).
		AddFormItem(a.loginPassword).
		AddButton("Sign in", a.login).
		AddButton("Create account", func() { a.frame.Show("register") }).
		AddButton("Quit", a.app.Stop)
	form.SetBorder(true).SetTitle(" Sign in ").SetBorderPadding(1, 1, 2, 2)
	a.frame.AddScreen(Screen{
		Name: "login", Title: "Sign in", Body: center(form, 58, 12), Hidden: true,
		Hints: []Hint{{"enter", "sign in"}, {"tab", "move between fields"}},
	})
}

func (a *application) addRegisterScreen() {
	a.registerName = tview.NewInputField().SetLabel("Username  ").SetFieldWidth(28)
	a.registerPassword = tview.NewInputField().SetLabel("Password  ").SetFieldWidth(28).SetMaskCharacter('*')
	form := tview.NewForm().
		AddFormItem(a.registerName).
		AddFormItem(a.registerPassword).
		AddButton("Register", a.register).
		AddButton("Back to sign in", func() { a.frame.Show("login") })
	form.SetBorder(true).SetTitle(" Create account ").SetBorderPadding(1, 1, 2, 2)
	a.frame.AddScreen(Screen{
		Name: "register", Title: "Register", Body: center(form, 58, 12), Hidden: true,
		Hints: []Hint{{"enter", "register"}, {"esc", "return to sign in"}},
	})
}

func (a *application) login() {
	username, password := strings.TrimSpace(a.loginName.GetText()), a.loginPassword.GetText()
	if username == "" || password == "" {
		a.frame.Toast("Enter your username and password.", LevelWarn, 4*time.Second)
		return
	}
	a.frame.SetConnection(Connecting)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		response, err := a.api.Login(ctx, username, password)
		a.frame.QueueUpdateDraw(func() {
			if err != nil {
				a.frame.SetConnection(Disconnected)
				a.frame.Toast(err.Error(), LevelError, 6*time.Second)
				return
			}
			a.frame.SetUser(response.Username)
			a.frame.SetConnection(Connected)
			a.frame.SetLocked(false)
			a.frame.Show("browse")
			a.frame.Toast("Signed in successfully.", LevelSuccess, 3*time.Second)
		})
	}()
}

func (a *application) register() {
	username, password := strings.TrimSpace(a.registerName.GetText()), a.registerPassword.GetText()
	if username == "" || password == "" {
		a.frame.Toast("Enter a username and password.", LevelWarn, 4*time.Second)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		err := a.api.Register(ctx, username, password)
		a.frame.QueueUpdateDraw(func() {
			if err != nil {
				a.frame.Toast(err.Error(), LevelError, 6*time.Second)
				return
			}
			a.loginName.SetText(username)
			a.loginPassword.SetText("")
			a.frame.Show("login")
			a.frame.Toast("Account created. Sign in to continue.", LevelSuccess, 5*time.Second)
		})
	}()
}

func (a *application) addBrowseScreen() {
	a.searchInput = tview.NewInputField().SetLabel("Search  ").SetPlaceholder("Title, author, or genre").SetFieldWidth(0)
	a.searchInput.SetDoneFunc(func(key tcell.Key) {
		if key == tcell.KeyEnter {
			a.searchManga(a.searchInput.GetText())
		}
	})
	searchButton := tview.NewButton("Search").SetSelectedFunc(func() { a.searchManga(a.searchInput.GetText()) })
	searchRow := tview.NewFlex().AddItem(a.searchInput, 0, 1, true).AddItem(searchButton, 10, 0, false)

	a.mangaList = tview.NewList().ShowSecondaryText(false).SetHighlightFullLine(true)
	a.mangaList.SetSelectedFunc(func(index int, _, _ string, _ rune) {
		if index >= 0 && index < len(a.mangaResults) {
			a.showMangaDetails(a.mangaResults[index])
		}
	})
	a.mangaList.SetChangedFunc(func(index int, _, _ string, _ rune) {
		if index >= 0 && index < len(a.mangaResults) {
			a.showMangaDetails(a.mangaResults[index])
		}
	})
	a.mangaList.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyRune && event.Rune() == 'a' {
			a.addSelectedManga()
			return nil
		}
		return event
	})
	StylePanel(a.mangaList.Box, "Results")
	a.mangaDetails = tview.NewTextView().SetDynamicColors(true).SetWrap(true)
	StylePanel(a.mangaDetails.Box, "Details")
	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(searchRow, 3, 0, true).
		AddItem(tview.NewFlex().AddItem(a.mangaList, 0, 2, true).AddItem(a.mangaDetails, 0, 3, false), 0, 1, true)
	a.frame.AddScreen(Screen{
		Name: "browse", Title: "Browse", Body: body,
		Hints: []Hint{{"↑↓", "select manga"}, {"enter", "show details"}, {"a", "add to library"}},
		OnShow: func() {
			if len(a.mangaResults) == 0 {
				a.searchManga(a.searchInput.GetText())
			}
		},
	})
}

func (a *application) searchManga(query string) {
	a.searchSequence++
	sequence := a.searchSequence
	a.frame.Toast("Searching catalog…", LevelInfo, 2*time.Second)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		results, err := a.api.SearchManga(ctx, strings.TrimSpace(query))
		a.frame.QueueUpdateDraw(func() {
			if sequence != a.searchSequence {
				return
			}
			if err != nil {
				a.frame.SetConnection(Disconnected)
				a.mangaResults = nil
				a.mangaList.Clear()
				a.mangaDetails.SetText("[red]Catalog unavailable.[-]\n" + tview.Escape(err.Error()))
				a.frame.Toast(err.Error(), LevelError, 6*time.Second)
				return
			}
			a.frame.SetConnection(Connected)
			a.mangaResults = results
			a.mangaList.Clear()
			if len(results) == 0 {
				a.mangaDetails.SetText("[::b]No results[-:-:-]\nTry a different title, author, or genre.")
				a.frame.Toast("No manga matched that search.", LevelInfo, 4*time.Second)
				return
			}
			for _, manga := range results {
				a.mangaList.AddItem(manga.Title, manga.Author, 0, nil)
			}
			a.mangaList.SetCurrentItem(0)
			a.showMangaDetails(results[0])
			a.frame.Toast(fmt.Sprintf("Found %d manga.", len(results)), LevelSuccess, 3*time.Second)
		})
	}()
}

func (a *application) showMangaDetails(manga contracts.Manga) {
	genres := strings.Join(manga.Genres, " · ")
	a.mangaDetails.SetText(fmt.Sprintf(
		"[::b]%s[-:-:-]\n%s\n\n%s\n%s · %d chapters\n\n%s\n\n[::b]a[-:-:-]  Add to library",
		tview.Escape(manga.Title),
		style.Tag(style.Muted, tview.Escape(manga.Author)),
		style.StatusTag(tview.Escape(manga.Status)),
		style.Tag(style.Muted, tview.Escape(genres)),
		manga.TotalChapters,
		tview.Escape(manga.Description),
	))
}

func (a *application) addSelectedManga() {
	index := a.mangaList.GetCurrentItem()
	if index < 0 || index >= len(a.mangaResults) {
		a.frame.Toast("Select a manga first.", LevelWarn, 3*time.Second)
		return
	}
	manga := a.mangaResults[index]
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		_, err := a.api.AddToLibrary(ctx, manga.ID, contracts.StatusPlanToRead)
		a.frame.QueueUpdateDraw(func() {
			if err != nil {
				a.frame.Toast(err.Error(), LevelError, 6*time.Second)
				return
			}
			a.frame.Toast(manga.Title+" added to your library.", LevelSuccess, 4*time.Second)
			a.loadLibrary()
		})
	}()
}

func (a *application) addLibraryScreen() {
	a.libraryList = tview.NewList().ShowSecondaryText(false).SetHighlightFullLine(true)
	a.libraryList.SetChangedFunc(func(index int, _, _ string, _ rune) {
		if index >= 0 && index < len(a.libraryEntries) {
			a.showLibraryDetails(a.libraryEntries[index])
		}
	})
	a.libraryList.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyRune {
			switch event.Rune() {
			case 'u':
				a.updateSelectedProgress()
				return nil
			case 'r':
				a.loadLibrary()
				return nil
			}
		}
		return event
	})
	StylePanel(a.libraryList.Box, "My library")
	a.libraryDetails = tview.NewTextView().SetDynamicColors(true).SetWrap(true)
	StylePanel(a.libraryDetails.Box, "Progress")
	body := tview.NewFlex().
		AddItem(a.libraryList, 0, 2, true).
		AddItem(a.libraryDetails, 0, 3, false)
	a.frame.AddScreen(Screen{
		Name: "library", Title: "Library", Body: body,
		Hints:  []Hint{{"↑↓", "select manga"}, {"u", "update chapter/status"}, {"r", "refresh"}},
		OnShow: a.loadLibrary,
	})
}

func (a *application) loadLibrary() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		entries, err := a.api.MyLibrary(ctx)
		a.frame.QueueUpdateDraw(func() {
			if err != nil {
				a.frame.SetConnection(Disconnected)
				a.libraryEntries = nil
				a.libraryList.Clear()
				a.libraryDetails.SetText("[red]Could not load your library.[-]\n" + tview.Escape(err.Error()))
				a.frame.Toast(err.Error(), LevelError, 6*time.Second)
				return
			}
			a.frame.SetConnection(Connected)
			a.libraryEntries = entries
			a.libraryList.Clear()
			if len(entries) == 0 {
				a.libraryDetails.SetText("Your library is empty.\nBrowse manga and press [::b]a[-:-:-] to add one.")
				return
			}
			for _, entry := range entries {
				a.libraryList.AddItem(entry.Title, entry.Status, 0, nil)
			}
			a.libraryList.SetCurrentItem(0)
			a.showLibraryDetails(entries[0])
		})
	}()
}

func (a *application) showLibraryDetails(entry contracts.LibraryEntry) {
	a.libraryDetails.SetText(fmt.Sprintf(
		"[::b]%s[-:-:-]\n%s\n\n%s\nChapter %s\nVersion %d\nUpdated %s\n\nPress [::b]u[-:-:-] to change progress or status.",
		tview.Escape(entry.Title),
		style.StatusTag(tview.Escape(entry.Status)),
		style.Tag(style.Accent, style.ProgressBar(entry.CurrentChapter, entry.TotalChapters, 24)),
		style.ProgressLabel(entry.CurrentChapter, entry.TotalChapters),
		entry.Version,
		tview.Escape(entry.UpdatedAt),
	))
}

func (a *application) updateSelectedProgress() {
	index := a.libraryList.GetCurrentItem()
	if index < 0 || index >= len(a.libraryEntries) {
		a.frame.Toast("Select a library entry first.", LevelWarn, 3*time.Second)
		return
	}
	entry := a.libraryEntries[index]
	chapter := tview.NewInputField().
		SetLabel("Chapter  ").
		SetText(strconv.Itoa(entry.CurrentChapter)).
		SetFieldWidth(10)
	status := tview.NewDropDown().SetLabel("Status   ").SetOptions([]string{
		contracts.StatusPlanToRead, contracts.StatusReading, contracts.StatusCompleted,
	}, nil)
	for i, value := range []string{contracts.StatusPlanToRead, contracts.StatusReading, contracts.StatusCompleted} {
		if value == entry.Status {
			status.SetCurrentOption(i)
			break
		}
	}
	form := tview.NewForm().
		AddFormItem(chapter).
		AddFormItem(status).
		AddButton("Save", func() {
			nextChapter, err := strconv.Atoi(strings.TrimSpace(chapter.GetText()))
			if err != nil || nextChapter < 0 || nextChapter > entry.TotalChapters {
				a.frame.Toast(fmt.Sprintf("Chapter must be between 0 and %d.", entry.TotalChapters), LevelError, 5*time.Second)
				return
			}
			_, nextStatus := status.GetCurrentOption()
			a.frame.pages.HidePage("progress-form")
			a.saveProgress(entry, nextChapter, nextStatus)
		}).
		AddButton("Cancel", func() { a.frame.pages.HidePage("progress-form") })
	form.SetBorder(true).SetTitle(" Update progress ").SetBorderPadding(1, 1, 2, 2)
	form.SetCancelFunc(func() { a.frame.pages.HidePage("progress-form") })
	a.frame.pages.AddPage("progress-form", center(form, 58, 12), true, true)
	a.app.SetFocus(chapter)
}

func (a *application) saveProgress(entry contracts.LibraryEntry, chapter int, status string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		_, err := a.api.UpdateProgress(ctx, entry.MangaID, contracts.ProgressRequest{
			CurrentChapter: chapter,
			Status:         status,
		})
		a.frame.QueueUpdateDraw(func() {
			if err != nil {
				a.frame.Toast(err.Error(), LevelError, 6*time.Second)
				return
			}
			a.frame.Toast("Library progress updated.", LevelSuccess, 4*time.Second)
			a.loadLibrary()
		})
	}()
}

func (a *application) addDiscussionScreen() {
	a.chatView = tview.NewTextView().SetDynamicColors(true).SetWrap(true)
	StylePanel(a.chatView.Box, "Discussion")
	a.chatView.SetText(
		"[::b]Discussion is not connected yet.[-:-:-]\n\n" +
			"The WebSocket endpoint and room hub are not mounted in the backend yet. " +
			"When they are available, this page will host room selection and live messages.",
	)
	a.frame.AddScreen(Screen{
		Name: "chat", Title: "Discussion", Body: a.chatView,
	})
}

func (a *application) addNotificationsScreen() {
	a.notificationsView = tview.NewTextView().SetDynamicColors(true).SetWrap(true)
	StylePanel(a.notificationsView.Box, "Notifications")
	a.notificationsView.SetText(
		"[::b]No live notifications yet.[-:-:-]\n\n" +
			"The backend UDP release listener is not mounted yet. New-chapter events will appear here after that transport is integrated.",
	)
	a.frame.AddScreen(Screen{
		Name: "alerts", Title: "Notifications", Body: a.notificationsView,
	})
}

func (a *application) addConnectionScreen() {
	a.connectionView = tview.NewTextView().SetDynamicColors(true).SetWrap(true)
	StylePanel(a.connectionView.Box, "Connection status")
	check := tview.NewButton("Check backend").SetSelectedFunc(a.checkConnection)
	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.connectionView, 0, 1, true).
		AddItem(check, 3, 0, false)
	a.frame.AddScreen(Screen{
		Name: "connection", Title: "Connection", Body: body,
		Hints:  []Hint{{"enter", "check backend"}},
		OnShow: a.renderConnectionInfo,
	})
}

func (a *application) renderConnectionInfo() {
	a.connectionView.SetText(
		"Check whether the MangaHub backend is reachable.\n\n" +
			"No server addresses or credentials are displayed.\n" +
			"Press the button to run a health check.",
	)
}

func (a *application) checkConnection() {
	a.frame.SetConnection(Connecting)
	a.connectionView.SetText("[yellow]Checking backend…[-]")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		err := a.api.Health(ctx)
		a.frame.QueueUpdateDraw(func() {
			if err != nil {
				a.frame.SetConnection(Disconnected)
				a.connectionView.SetText("[red]Backend unavailable.[-]\n\nStart the backend service and try again.")
				a.frame.Toast("Backend unavailable.", LevelError, 6*time.Second)
				return
			}
			a.frame.SetConnection(Connected)
			a.connectionView.SetText("[green]Backend reachable.[-]\n\nHealth check succeeded.")
			a.frame.Toast("Backend is reachable.", LevelSuccess, 4*time.Second)
		})
	}()
}
