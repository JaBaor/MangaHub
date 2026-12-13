# MangaHub (IT096IIU Net-Centric Programming)

Go + Gin backend, Go tview TUI, and a separate gRPC Catalog Service.
HTTP, TCP, UDP, WebSocket and gRPC each do a real MangaHub job.

> Short run guide only. Design details are in `docs/CONTRACTS.md` and `REPORT.pdf`.

## Prerequisites

- Go 1.25 or later
- Protocol Buffers compiler `protoc` plus `protoc-gen-go` and `protoc-gen-go-grpc` (only to regenerate stubs; generated files are committed)
- Redis 6379 (optional, only for the cache extension)

## Setup

```
cp .env.example .env     # then set MANGAHUB_JWT_SECRET
go mod tidy
```

## Run (three separate terminals, in this order)

```
make catalog    # gRPC Catalog Service   :9092
make backend    # Gin REST + WS + TCP + UDP  :8080 / :9090 / :9091
make tui        # terminal client (start a second one for multi-client demos)
```

## Ports (all configurable in `.env`)

| Service | Default |
|---|---|
| HTTP + WebSocket | 8080 |
| TCP progress sync | 9090 |
| UDP notifications | 9091 |
| gRPC catalog | 9092 |
| Redis (optional) | 6379 |

## Demo accounts

TODO: list the demo usernames and passwords here (not real credentials).

## Tests

```
make test
make race
```

## TUI

- Sign in or create an account from the first screen.
- Search the catalog, select a manga for details, and press `a` to add it to your library.
- In the library, press `u` to update chapter progress and reading status; chapter bounds are validated before saving.
- Use `1`-`9` or `Ctrl+N` / `Ctrl+P` to switch screens, `h` for help, and `q` to quit.
- The token is held in memory for the current TUI process only.

## Known limitations

- The TUI's discussion and notification pages are placeholders until the backend WebSocket and UDP transports are mounted.
- TCP progress sync and live multi-client updates are not integrated yet.
- Redis caching is optional and is not required for the current TUI flows.
