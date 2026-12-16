# MangaHub

MangaHub is a Go application with three programs: a terminal UI, an HTTP backend, and a gRPC catalog service. The backend also runs the TCP progress sync, UDP chapter alerts, and WebSocket chat services.

## Authors

- JaBaor
- pleiku6565-beep

## Requirements

- Go 1.25 or later
- Redis is optional. It is used by the backend cache when enabled; client computers do not connect to Redis.
- Protocol Buffers compiler and Go generators are only needed to regenerate the committed gRPC files.

## Get the project ready

Run these commands in the project directory. Keep any existing `.env` file; copy the template only if you do not already have one.

```powershell
if (-not (Test-Path .env)) { Copy-Item .env.example .env }
notepad .env
go mod tidy
```

Set `MANGAHUB_JWT_SECRET` in `.env` to a private value of at least 16 characters. Do not share the server's `.env` or commit it. The server and catalog use the same project `.env` when started from this directory.

## Run on one computer

Open three terminals in the project directory and start these programs in order:

```powershell
go run ./cmd/catalog
```

```powershell
go run ./cmd/backend
```

```powershell
go run ./cmd/tui
```

The catalog must be running before the backend. On the TUI's first screen, register an account and then sign in. There are no preconfigured demo accounts. To test multiple sessions on the same computer, start `go run ./cmd/tui` in another terminal.

Use **Ctrl+C** in each terminal to stop its program. Redis is not required for the catalog, backend, or TUI to run.

## Run with multiple computers

Use one computer as the **server** and the other computers as **clients**. The server runs both the catalog and backend. Each client runs only the TUI, so each client computer needs a copy of this project and Go 1.25 or later.

### Server computer

Use the default server listener addresses in `.env` so the services listen on the computer's network interfaces:

```env
MANGAHUB_HTTP_ADDR=:8080
MANGAHUB_TCP_ADDR=:9090
MANGAHUB_UDP_ADDR=:9091
MANGAHUB_GRPC_ADDR=:9092
MANGAHUB_CATALOG_ADDR=localhost:9092
```

Find the server's private IPv4 address with `ipconfig` on Windows. For example, the address might be `192.168.1.50`. Keep that address stable during the demo, such as by reserving it in the router.

Allow inbound connections to the server on TCP ports **8080** (HTTP and WebSocket) and **9090** (progress sync), and UDP port **9091** (chapter alerts). Windows Firewall may prompt when you start the programs; allow them on the Private network. The client computers do not need direct access to catalog gRPC port 9092 or Redis port 6379.

Start the catalog and backend on the server using the commands in [Run on one computer](#run-on-one-computer). Leave both running.

### Client computers on the same LAN

On each client, copy `.env.example` to `.env` if that client does not already have a `.env`. Set the four TUI addresses to the server's IP. Replace `192.168.1.50` below with the actual address:

```env
MANGAHUB_API_URL=http://192.168.1.50:8080
MANGAHUB_WS_URL=ws://192.168.1.50:8080/ws
MANGAHUB_TCP_SERVER=192.168.1.50:9090
MANGAHUB_UDP_SERVER=192.168.1.50:9091
```

Install dependencies and run only the TUI on each client:

```powershell
go mod tidy
go run ./cmd/tui
```

Register or sign in from each TUI. All clients use the same backend and account database on the server.

### Clients using Tailscale

Tailscale is optional. It connects devices through a private network when they are not on the same LAN, without router port forwarding. Install and sign in to Tailscale on the server and each client, then use the server's Tailscale IP in the same four client settings above. Keep the server listener addresses bound to `:8080`, `:9090`, and `:9091`; make sure the server firewall allows those ports over the Tailscale network.

Tailscale only provides network connectivity. MangaHub still runs on the server, and each client still needs the project and Go to run the TUI.

## Multi-client demo route

1. Start catalog and backend on the server. Start the TUI on two client devices (or in two terminals on one computer) and sign in to the same account.
2. Search the catalog, add a title to the library, then update its chapter from the first TUI. The second TUI should show the pushed progress update without refreshing.
3. Sign in to a different account in another TUI and confirm it does not receive the first account's progress events.
4. In both signed-in TUIs, open Discussion, choose the same room, and exchange messages. Choose a different room in a third session to check room isolation.
5. Open Notifications and confirm chapter alerts are subscribed. Use the admin release endpoint described in [the protocol contract](docs/CONTRACTS.md) to publish a chapter release; the subscribed TUIs should show the alert. Toggle one client off and verify it no longer receives later releases.
6. Stop the catalog while the backend and TUI are running. Search or refresh the catalog to see the bounded service error, then restart the catalog and retry.
7. Restart the backend and sign in again to confirm account and library data persisted in SQLite.

This is a demo route, not a record that a live rehearsal has been performed.

## Redis

Redis is an optional backend cache. It is not part of the client setup and is not needed to use the core app. If Redis is run through WSL 2, configure `MANGAHUB_REDIS_ADDR` so the backend process can reach that Redis instance. The clients should continue to use the HTTP, WebSocket, TCP, and UDP server addresses above; they should not connect to Redis directly.

## Services and default ports

| Service | Program | Default address |
|---|---|---|
| HTTP API and WebSocket chat | Backend | `:8080` |
| TCP progress sync | Backend | `:9090` |
| UDP chapter alerts | Backend | `:9091` |
| gRPC catalog | Catalog | `:9092` |
| Redis cache | Optional external service | `localhost:6379` |

All addresses can be changed in `.env`. The client endpoints use `MANGAHUB_API_URL`, `MANGAHUB_WS_URL`, `MANGAHUB_TCP_SERVER`, and `MANGAHUB_UDP_SERVER`.

## TUI controls

- Sign in or create an account on the first screen.
- Search the catalog, select a title for details, and press `a` to add it to your library.
- In the library, press `u` to update chapter progress and status. Progress updates are pushed to the user's other connected sessions.
- Open **Discussion**, choose `general`, `announcements`, or `recommendations` from the room selector, and chat there. Messages are stored in the backend database and the most recent 200 messages for a room load when you join, including after signing out or restarting. The feed has focus by default; press `i` or Enter to focus the input, Enter to send, and Esc to return to the feed.
- The TUI subscribes to chapter alerts after sign-in. Use the button on **Notifications** to unsubscribe or subscribe again. New alerts appear in the screen and set its unread badge. UDP alerts are best-effort and do not guarantee delivery.
- Press `Tab` / `Shift+Tab` to move between focusable controls on a screen.
- Press `Ctrl+L` to log out and return to sign-in without stopping the server; press `q` to quit the TUI.
- Admin accounts see an **Admin** screen for account status and chapter releases. Configure admin usernames with `MANGAHUB_ADMIN_USERS`, create each admin locally with the `-create-admin` command below, and sign in again. Admins can view accounts, disable or re-enable regular accounts, and publish chapter releases that update the catalog and send best-effort UDP alerts to subscribers. Configured admin accounts cannot be disabled. Disabled accounts cannot sign in or make authenticated HTTP requests; existing TCP and WebSocket sessions are checked and closed within about 10 seconds, and UDP subscriptions are removed when the next release is broadcast. Re-enabled users must sign in again to get a new token.
- Use `1`-`9` or `Ctrl+N` / `Ctrl+P` to change screens, `h` for help, and `q` to quit.
- The JWT is held in memory by each TUI process.

## Tests and build

```powershell
go test ./...
go test -race ./...
go build ./...
```

The Makefile also provides `make test`, `make race`, `make build`, `make catalog`, `make backend`, and `make tui` on systems with Make installed.

Latest recorded verification in the development workspace (2026-12-16):

- `go test ./...` — passed.
- `go test -race -timeout 5m ./...` — passed.
- `git diff --check` — passed.

These are code checks. They do not count as a live multi-device rehearsal or as observed results for the report's integration test table.

## Known limitations

- UDP chapter notifications use best-effort datagrams and can be lost.
- Chat room choices are currently the three rooms listed in the TUI selector.
- Register an account on the running backend for the demo; the repository has no seeded demo credentials.

## Admin account

The `MANGAHUB_ADMIN_USERS` setting controls which usernames are admins. To provision a configured admin, set `MANGAHUB_ADMIN_PASSWORD` temporarily in the server environment and run:

```powershell
$env:MANGAHUB_ADMIN_PASSWORD = 'choose-a-local-password'
go run ./cmd/backend -create-admin admin
Remove-Item Env:MANGAHUB_ADMIN_PASSWORD
```

Replace `admin` with a username listed in `MANGAHUB_ADMIN_USERS`. The backend must be configured with the same `.env` used for normal operation.

Only usernames listed in `MANGAHUB_ADMIN_USERS` receive the admin role; regular users cannot grant themselves admin access. The Admin screen calls authenticated admin-only endpoints, and the backend checks the role on every HTTP request.
