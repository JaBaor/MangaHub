package contracts

import "context"

// TokenVerifier validates an access token and returns its authenticated user ID.
type TokenVerifier interface {
	VerifyToken(token string) (int64, error)
}

// TokenIdentityVerifier optionally supplies the authenticated username for chat display.
type TokenIdentityVerifier interface {
	TokenVerifier
	VerifyIdentityToken(token string) (userID int64, username string, err error)
}

// ProgressPublisher is the seam between the HTTP handlers (Member A) and the
// TCP hub (Member B).
//
// Member A calls PublishProgress ONLY after the SQLite write has succeeded.
// Member B implements it in the TCP hub: the event goes to every connected TCP
// session of userID, and to nobody else. The call must not block the HTTP
// request on a slow client.
//
// excludeSession lets the originating client skip its own echo; pass "" to
// deliver to all of the user's sessions.
type ProgressPublisher interface {
	PublishProgress(ctx context.Context, userID int64, excludeSession string, ev TCPMessage) error
}

// ChapterNotifier is the seam between the admin release handler and the UDP
// notifier (both Member A). It broadcasts to every subscribed address and must
// not fail the caller when a receiver is unreachable.
type ChapterNotifier interface {
	NotifyNewChapter(ctx context.Context, mangaID string, chapter int, title string) (sent int)
}

// NopPublisher and NopNotifier let each member run their side before the
// other side exists.
type NopPublisher struct{}

// PublishProgress does nothing.
func (NopPublisher) PublishProgress(context.Context, int64, string, TCPMessage) error { return nil }

// NopNotifier does nothing.
type NopNotifier struct{}

// NotifyNewChapter does nothing.
func (NopNotifier) NotifyNewChapter(context.Context, string, int, string) int { return 0 }
