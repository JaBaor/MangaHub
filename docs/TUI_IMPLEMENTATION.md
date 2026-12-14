# TUI Implementation

## Implemented

- Sign-in and registration through the backend HTTP API.
- Catalog search, manga details, and adding titles to the personal library.
- Library status and chapter progress updates with validation and live TCP progress events from the user's other sessions.
- WebSocket discussion with a selectable `general`, `announcements`, or `recommendations` room. The client rejoins its selected room after reconnecting.
- UDP chapter alerts with an in-app Notifications screen and a subscribe/unsubscribe control. UDP delivery is best-effort.
- Connection status and help screens, navigation shortcuts, status feedback, and error toasts.
- Network callbacks queue widget changes through the frame's `QueueUpdateDraw` helper.

## Validation

Run `go test ./...` and `go test -race ./...` from the repository root to validate the full project. The WebSocket hub tests include room isolation and concurrent sends from two clients.
