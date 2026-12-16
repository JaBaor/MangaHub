// Package contracts holds the wire formats shared by the backend and the TUI.
// Both members code against these types, so a field is renamed here once and
// the compiler catches every mismatch.
//
// Framing rules (see docs/CONTRACTS.md):
//   - TCP: one JSON object per line, terminated by '\n' (TCP is a byte stream).
//   - UDP: exactly one JSON object per datagram.
//   - WebSocket: one JSON object per text frame.
package contracts

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Message type names.
const (
	// TCP
	TypeAuth            = "auth"             // client -> server, first message
	TypeAuthOK          = "auth_ok"          // server -> client
	TypeProgressUpdated = "progress_updated" // server -> client

	// UDP
	TypeSubscribe    = "subscribe"    // client -> server
	TypeUnsubscribe  = "unsubscribe"  // client -> server
	TypeSubscribed   = "subscribed"   // server -> client (ack)
	TypeUnsubscribed = "unsubscribed" // server -> client (ack)
	TypeNewChapter   = "new_chapter"  // server -> client

	// WebSocket
	TypeJoin    = "join"    // client -> server
	TypeLeave   = "leave"   // client -> server
	TypeChat    = "chat"    // both directions
	TypeInfo    = "info"    // server -> client (joined/left notices)
	TypeHistory = "history" // server -> client (persisted room history)

	// Shared
	TypeError = "error"
)

// Library statuses allowed by the assignment.
const (
	StatusPlanToRead = "plan-to-read"
	StatusReading    = "reading"
	StatusCompleted  = "completed"
)

// ValidStatus reports whether s is one of the three allowed library statuses.
func ValidStatus(s string) bool {
	switch s {
	case StatusPlanToRead, StatusReading, StatusCompleted:
		return true
	}
	return false
}

// ---------- TCP: progress sync ----------

// TCPMessage is every JSON object exchanged on the TCP connection.
//
//	client -> server: {"type":"auth","token":"<jwt>"}
//	server -> client: {"type":"auth_ok"}  or  {"type":"error","message":"..."}
//	server -> client: {"type":"progress_updated","manga_id":"one-piece","chapter":25,"version":2}
type TCPMessage struct {
	Type      string `json:"type"`
	Token     string `json:"token,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	MangaID   string `json:"manga_id,omitempty"`
	Chapter   *int   `json:"chapter,omitempty"`
	Version   int64  `json:"version,omitempty"`
	Message   string `json:"message,omitempty"`
}

// NewProgressUpdated builds the event pushed to a user's other sessions.
func NewProgressUpdated(mangaID string, chapter int, version int64) TCPMessage {
	return TCPMessage{Type: TypeProgressUpdated, MangaID: mangaID, Chapter: &chapter, Version: version}
}

// EncodeLine marshals v as JSON and appends the mandatory '\n' delimiter.
func EncodeLine(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// DecodeLine parses one line (with or without the trailing newline) into v.
func DecodeLine(line []byte, v any) error {
	line = []byte(strings.TrimRight(string(line), "\r\n"))
	if len(line) == 0 {
		return errors.New("empty message")
	}
	return json.Unmarshal(line, v)
}

// ---------- UDP: new-chapter alerts ----------

// UDPMessage is the single datagram format.
//
//	client -> server: {"type":"subscribe","token":"<jwt>"}
//	client -> server: {"type":"unsubscribe","token":"<jwt>"}
//	server -> client: {"type":"subscribed"} / {"type":"unsubscribed"} / {"type":"error",...}
//	server -> client: {"type":"new_chapter","manga_id":"one-piece","chapter":26}
//
// UDP is best-effort: there is no delivery guarantee, so the TUI must not
// claim one.
type UDPMessage struct {
	Type    string `json:"type"`
	Token   string `json:"token,omitempty"`
	MangaID string `json:"manga_id,omitempty"`
	Chapter int    `json:"chapter,omitempty"`
	Title   string `json:"title,omitempty"`
	Message string `json:"message,omitempty"`
}

// ---------- WebSocket: discussion ----------

// WSMessage is the JSON text frame used on /ws. The server enforces room
// membership: a client only receives messages for rooms it has joined.
//
//	client -> server: {"type":"join","room":"general"}
//	client -> server: {"type":"chat","room":"general","text":"Chapter 26 is out!"}
//	server -> client: {"type":"chat","room":"general","user":"alice","text":"...","ts":1765456789}
type WSMessage struct {
	Type     string      `json:"type"`
	Room     string      `json:"room,omitempty"`
	User     string      `json:"user,omitempty"` // set by the server, never trusted from the client
	Text     string      `json:"text,omitempty"`
	TS       int64       `json:"ts,omitempty"` // unix seconds, set by the server
	Messages []WSMessage `json:"messages,omitempty"`
}

// MaxChatLen is the longest chat text the server accepts.
const MaxChatLen = 500
const MaxRoomLen = 64

// ValidateClient checks a message received from a WebSocket client.
func (m WSMessage) ValidateClient() error {
	switch m.Type {
	case TypeJoin, TypeLeave:
		if strings.TrimSpace(m.Room) == "" {
			return errors.New("room is required")
		}
		if len(m.Room) > MaxRoomLen {
			return fmt.Errorf("room longer than %d characters", MaxRoomLen)
		}
	case TypeChat:
		if strings.TrimSpace(m.Room) == "" {
			return errors.New("room is required")
		}
		if strings.TrimSpace(m.Text) == "" {
			return errors.New("text is required")
		}
		if len(m.Room) > MaxRoomLen {
			return fmt.Errorf("room longer than %d characters", MaxRoomLen)
		}
		if len(m.Text) > MaxChatLen {
			return fmt.Errorf("text longer than %d characters", MaxChatLen)
		}
	default:
		return fmt.Errorf("unknown message type %q", m.Type)
	}
	return nil
}

// ---------- HTTP: JSON shapes ----------

// ErrorResponse is the body of every non-2xx HTTP response.
//
//	{"error":{"code":"invalid_input","message":"chapter must be between 0 and 1100"}}
type ErrorResponse struct {
	Error ErrorBody `json:"error"`
}

// ErrorBody is the inner part of ErrorResponse.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// HTTP error codes, paired with the status each one is returned with.
const (
	CodeInvalidInput       = "invalid_input"       // 400
	CodeUnauthenticated    = "unauthenticated"     // 401
	CodeForbidden          = "forbidden"           // 403
	CodeNotFound           = "not_found"           // 404
	CodeConflict           = "conflict"            // 409
	CodeCatalogUnavailable = "catalog_unavailable" // 503
	CodeInternal           = "internal"            // 500
)

// NewError builds an ErrorResponse.
func NewError(code, message string) ErrorResponse {
	return ErrorResponse{Error: ErrorBody{Code: code, Message: message}}
}

// Manga is the JSON shape returned by GET /api/manga and /api/manga/:id.
type Manga struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Author        string   `json:"author"`
	Genres        []string `json:"genres"`
	Status        string   `json:"status"`
	TotalChapters int      `json:"total_chapters"`
	Description   string   `json:"description"`
}

// AuthRequest is the body of POST /api/auth/register and /api/auth/login.
type AuthRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// LoginResponse is returned by POST /api/auth/login.
type LoginResponse struct {
	Token    string `json:"token"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

const (
	RoleUser  = "user"
	RoleAdmin = "admin"
)

type ReleaseRequest struct {
	Chapter int `json:"chapter"`
}
type ReleaseResponse struct {
	MangaID       string `json:"manga_id"`
	Title         string `json:"title"`
	Chapter       int    `json:"chapter"`
	PreviousTotal int    `json:"previous_total"`
	Notified      int    `json:"notified"`
}

type AdminAccount struct {
	Username string `json:"username"`
	Role     string `json:"role"`
	Active   bool   `json:"active"`
}

// LibraryEntry is one row of GET /api/library.
type LibraryEntry struct {
	MangaID        string `json:"manga_id"`
	Title          string `json:"title,omitempty"`
	Status         string `json:"status"`
	CurrentChapter int    `json:"current_chapter"`
	TotalChapters  int    `json:"total_chapters,omitempty"`
	Version        int64  `json:"version"`
	UpdatedAt      string `json:"updated_at"`
}

// AddLibraryRequest is the body of POST /api/library.
type AddLibraryRequest struct {
	MangaID string `json:"manga_id"`
	Status  string `json:"status"`
}

// ProgressRequest is the body of PUT /api/library/:mangaId/progress.
// Status is optional; when empty the status is left unchanged.
type ProgressRequest struct {
	CurrentChapter int    `json:"current_chapter"`
	Status         string `json:"status,omitempty"`
}
