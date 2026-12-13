# TUI Implementation Progress

## Implemented

- Replaced the demo-mode startup with the real tview application, which opens on the sign-in screen.
- Added sign-in and account registration using the backend HTTP endpoints.
- Added an HTTP client that reads its base URL from configuration, keeps the JWT in memory, attaches bearer authentication to protected requests, applies request timeouts, and reports structured backend errors.
- Added the manga browser with catalog search, a no-results state, manga details, and an action to add a selected manga to the library.
- Added the library view with chapter progress and status, plus an update form that validates chapter bounds before saving.
- Connected the screens to the existing frame navigation, keyboard shortcuts, status indicator, and toast feedback.
- Added a minimal connection screen that checks backend health without displaying configured endpoints or credentials.
- Added a `QueueUpdateDraw` helper to marshal network-result UI updates onto tview's UI goroutine.
- Added HTTP client tests for missing authentication, bearer-token use, login token retention, structured backend errors, and invalid API configuration.

## Not Yet Implemented

- Discussion is currently an explanatory placeholder. WebSocket room selection, live messages, and sending chat messages still need implementation.
- Notifications is currently an explanatory placeholder. The TUI UDP subscriber and in-app new-chapter event list still need implementation.
- TCP progress synchronization and live library refresh across sessions still need implementation.
- The backend currently does not mount the WebSocket or UDP transport endpoints required by those screens.

## Validation

- `go test ./...` passed.
- `go test -race ./...` passed.
- `go build -o <temporary-path> ./cmd/tui` passed; the temporary executable was removed afterward.
