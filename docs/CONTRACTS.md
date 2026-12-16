# MangaHub Contracts (Phase 0)

The single source of truth for what Member A and Member B agree on. Types live in
`internal/contracts/`, the gRPC contract in `proto/catalog.proto`. If you change
a field, change it there, update this file, and tell your partner.

## 1. Processes and ports (all configurable via `.env`)

| Program | Listens on | Owns |
|---|---|---|
| `cmd/catalog` | gRPC `:9092` | catalog SQLite (`manga`) |
| `cmd/backend` | HTTP + WS `:8080`, TCP `:9090`, UDP `:9091` | backend SQLite (`users`, `user_library`, `chat_messages`) |
| `cmd/tui` | none | nothing persistent (JWT held in memory) |

Request path for discovery: TUI -> (HTTP) Gin -> (gRPC, with deadline) Catalog.
The TUI never talks to the catalog directly, and Gin never reads the catalog DB.

## 2. HTTP error format

Every non-2xx response is JSON:

```json
{"error":{"code":"invalid_input","message":"chapter must be between 0 and 1100"}}
```

| Status | `code` | When |
|---|---|---|
| 400 | `invalid_input` | bad JSON, bad status, chapter out of range |
| 401 | `unauthenticated` | missing/invalid/expired JWT, wrong password |
| 403 | `forbidden` | not an admin, or not the owner |
| 404 | `not_found` | unknown manga |
| 409 | `conflict` | username taken, manga already in library |
| 503 | `catalog_unavailable` | gRPC unavailable or deadline exceeded |
| 500 | `internal` | anything unexpected |

Auth: `Authorization: Bearer <jwt>`. The user identity always comes from the
verified JWT, never from a client-supplied user ID. Login returns `role: user`
or `role: admin`; admin usernames are configured by `MANGAHUB_ADMIN_USERS` and
provisioned locally, never through public registration.

Admin endpoints: `GET /api/admin/users` lists usernames, configured role, and
active state. `PUT /api/admin/users/:username/active` with `{"active":false}`
disables a regular account; configured admins cannot be disabled. Disabled
accounts cannot log in or use authenticated HTTP routes. Existing TCP and
WebSocket sessions are revalidated every 10 seconds and then closed. UDP
subscriptions are revalidated and removed on the next release broadcast. An
account status change increments its token version, so re-enabled users must
sign in again.

Library statuses: `plan-to-read`, `reading`, `completed`.

## 3. TCP progress sync (Member B owns the hub)

- One JSON object per line, terminated by `\n`. The reader must buffer until it
  sees the newline, because TCP is a byte stream and one `Read` may return half
  a message or several messages.
- First client message must authenticate; otherwise the server closes the connection.

```
client -> {"type":"auth","token":"<jwt>"}
server -> {"type":"auth_ok","session_id":"<random hex>"} (or {"type":"error","message":"..."} then close)
server -> {"type":"progress_updated","manga_id":"one-piece","chapter":25,"version":2}
```

- Events go **only** to other TCP sessions of the same user. Other users get nothing.
- The auth line must arrive within 5 seconds and be at most 64 KiB; incomplete lines are rejected.
- Hand-off: Member A calls `contracts.ProgressPublisher.PublishProgress(...)`
  after the SQLite write succeeds. Member B implements it in the hub.
- `version` is the monotonically increasing value of that `user_library` row.

## 4. UDP notifications (Member A owns the server, Member B the client)

One JSON object per datagram.

```
client -> {"type":"subscribe","token":"<jwt>"}      server records the sender's address
server -> {"type":"subscribed"}                     (ack; or {"type":"error","message":"..."})
client -> {"type":"unsubscribe","token":"<jwt>"}
server -> {"type":"unsubscribed"}
server -> {"type":"new_chapter","manga_id":"one-piece","chapter":26,"title":"One Piece"}
```

- Best-effort: no retries, no delivery guarantee. Never claim otherwise in the report.
- A send error to one address must not stop the broadcast or crash the server.
- The TUI shows the event in the Notifications screen, not only in a log.
- Admin trigger: `POST /api/admin/manga/:id/release` with `{"chapter": 26}` ->
  gRPC `UpdateChapters` -> `contracts.ChapterNotifier.NotifyNewChapter(...)`.

## 5. WebSocket discussion (Member B)

`GET /ws` with `Authorization: Bearer <jwt>` (or `?token=<jwt>`), one JSON text frame per message.

```
client -> {"type":"join","room":"general"}
client -> {"type":"chat","room":"general","text":"Chapter 26 is out!"}
client -> {"type":"leave","room":"general"}
server -> {"type":"chat","room":"general","user":"alice","text":"...","ts":1765456789}
server -> {"type":"info","room":"general","text":"bob joined"}
server -> {"type":"error","text":"..."}
server -> {"type":"history","room":"general","messages":[...recent chat messages...]}
```

- The server sets `user` and `ts`; it ignores any `user` sent by the client.
- A client receives only messages for rooms it has joined. Messages to a room
  the sender has not joined are rejected.
- Max text length: 500 characters. A disconnected client is removed from every room.
- Accepted chat messages are persisted in backend SQLite. Joining a room returns
  its latest 200 messages to that client only. History is room-scoped and survives
  client and backend restarts.

## 6. gRPC catalog (Member A)

See `proto/catalog.proto`. Unary RPCs: `SearchManga`, `GetManga`, `UpdateChapters`.

| Condition | gRPC status | HTTP status from Gin |
|---|---|---|
| unknown manga id | `NotFound` | 404 |
| empty id, bad limit, total below current | `InvalidArgument` | 400 |
| catalog stopped | `Unavailable` | 503 |
| deadline exceeded | `DeadlineExceeded` | 503 |

Gin sets a deadline on every call (`MANGAHUB_GRPC_TIMEOUT`, default 2s).
Regenerate stubs with `make proto` and commit the generated files.

## 7. Data ownership

| Table | Owner | Notes |
|---|---|---|
| `manga` | catalog service | seed JSON imported only if empty |
| `users` | Gin backend | bcrypt hash, never plaintext |
| `user_library` | Gin backend | `UNIQUE(user_id, manga_id)`, `version`, `updated_at` |
| `chat_messages` | Gin backend | room, verified user, text, and Unix timestamp |

## 8. Working agreements

- Branches or at least separate directories: A works in `cmd/catalog`,
  `cmd/backend`, `internal/catalog`, `internal/api`, `internal/udp`;
  B works in `cmd/tui`, `internal/tui`, `internal/tcphub`, `internal/wshub`.
- Shared packages `internal/config` and `internal/contracts`: change them in a
  small commit and tell the other person.
- Both members must be able to explain every part. Review each other's code.
