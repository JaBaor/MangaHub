package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"mangahub/internal/contracts"
)

const libraryPath = "/api/library"
const progressPath = "/api/library/one-piece/progress"
const addOnePiece = `{"manga_id":"one-piece","status":"reading"}`

type recordedProgress struct {
	userID  int64
	exclude string
	event   contracts.TCPMessage
}
type recordingPublisher struct {
	db     *sql.DB
	events []recordedProgress
	fail   bool
	t      *testing.T
}

func (p *recordingPublisher) PublishProgress(ctx context.Context, userID int64, exclude string, ev contracts.TCPMessage) error {
	// A separate query must see the committed version before the hook executes.
	var chapter int
	var version int64
	if err := p.db.QueryRowContext(ctx, "SELECT current_chapter,version FROM user_library WHERE user_id=? AND manga_id=?", userID, ev.MangaID).Scan(&chapter, &version); err != nil {
		p.t.Errorf("publisher cannot read committed row: %v", err)
		return err
	}
	if ev.Chapter == nil || *ev.Chapter != chapter || ev.Version != version || ev.Type != contracts.TypeProgressUpdated {
		p.t.Errorf("unexpected published event: %+v, stored chapter=%d version=%d", ev, chapter, version)
	}
	p.events = append(p.events, recordedProgress{userID, exclude, ev})
	if p.fail {
		return errors.New("simulated publisher failure")
	}
	return nil
}
func libraryFixture(t *testing.T) (*sql.DB, *gin.Engine, string, *recordingPublisher, func()) {
	t.Helper()
	client, stop := discoveryCatalog(t, 2*time.Second)
	db, _, auth, r := fixture(t)
	pub := &recordingPublisher{db: db, t: t}
	MountLibrary(r, auth, NewLibraryRepository(db), client, pub)
	request(t, r, "POST", "/api/auth/register", credentials("alice", testPassword), "", 201, "")
	return db, r, login(t, r, "alice"), pub, stop
}
func decodeEntry(t *testing.T, w *httptest.ResponseRecorder) contracts.LibraryEntry {
	t.Helper()
	var e contracts.LibraryEntry
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatal(err)
	}
	return e
}
func decodeLibrary(t *testing.T, w *httptest.ResponseRecorder) []contracts.LibraryEntry {
	t.Helper()
	var items []contracts.LibraryEntry
	if err := json.Unmarshal(w.Body.Bytes(), &items); err != nil || items == nil {
		t.Fatalf("invalid library list: %s", w.Body.String())
	}
	return items
}
func TestLibraryListAndAdd(t *testing.T) {
	_, r, token, pub, _ := libraryFixture(t)
	if len(decodeLibrary(t, request(t, r, "GET", libraryPath, "", token, 200, ""))) != 0 {
		t.Fatal("new library not empty")
	}
	e := decodeEntry(t, request(t, r, "POST", libraryPath, addOnePiece, token, 201, ""))
	if e.MangaID != "one-piece" || e.Title != "One Piece" || e.TotalChapters != 1100 || e.Status != "reading" || e.CurrentChapter != 0 || e.Version != 1 || e.UpdatedAt == "" {
		t.Fatalf("bad initial entry: %+v", e)
	}
	if _, err := time.Parse(time.RFC3339Nano, e.UpdatedAt); err != nil {
		t.Fatal(err)
	}
	got := decodeLibrary(t, request(t, r, "GET", libraryPath, "", token, 200, ""))
	if len(got) != 1 || got[0] != e {
		t.Fatalf("bad list: %+v", got)
	}
	request(t, r, "POST", libraryPath, addOnePiece, token, 409, contracts.CodeConflict)
	request(t, r, "POST", libraryPath, `{"manga_id":"missing-manga-xyz","status":"reading"}`, token, 404, contracts.CodeNotFound)
	request(t, r, "GET", libraryPath, "", "", 401, contracts.CodeUnauthenticated)
	request(t, r, "POST", libraryPath, addOnePiece, "", 401, contracts.CodeUnauthenticated)
	if len(pub.events) != 0 {
		t.Fatal("add must not publish progress")
	}
}

func TestLibraryRemoveHTTP(t *testing.T) {
	_, r, token, pub, _ := libraryFixture(t)
	request(t, r, "POST", libraryPath, addOnePiece, token, 201, "")

	request(t, r, "DELETE", progressPath[:len(progressPath)-len("/progress")], "", token, 204, "")
	if len(decodeLibrary(t, request(t, r, "GET", libraryPath, "", token, 200, ""))) != 0 {
		t.Fatal("removed manga remains in library")
	}
	request(t, r, "DELETE", "/api/library/one-piece", "", token, 403, contracts.CodeForbidden)
	request(t, r, "DELETE", "/api/library/one-piece", "", "", 401, contracts.CodeUnauthenticated)
	if len(pub.events) != 0 {
		t.Fatal("remove must not publish progress")
	}
}
func TestLibraryProgressHTTP(t *testing.T) {
	_, r, token, pub, _ := libraryFixture(t)
	initial := decodeEntry(t, request(t, r, "POST", libraryPath, addOnePiece, token, 201, ""))
	// Ensure a visible timestamp change even on coarse system clocks.
	time.Sleep(20 * time.Millisecond)
	e := decodeEntry(t, request(t, r, "PUT", progressPath, `{"current_chapter":25}`, token, 200, ""))
	if e.CurrentChapter != 25 || e.Version != 2 || e.Status != "reading" || e.UpdatedAt == initial.UpdatedAt {
		t.Fatalf("bad updated entry: %+v", e)
	}
	e = decodeEntry(t, request(t, r, "PUT", progressPath, `{"current_chapter":1100,"status":"completed"}`, token, 200, ""))
	if e.CurrentChapter != 1100 || e.Version != 3 || e.Status != "completed" {
		t.Fatalf("bad completion: %+v", e)
	}
	e = decodeEntry(t, request(t, r, "PUT", progressPath, `{"current_chapter":0,"status":"plan-to-read"}`, token, 200, ""))
	if e.CurrentChapter != 0 || e.Version != 4 || e.Status != "plan-to-read" {
		t.Fatalf("bad zero update: %+v", e)
	}
	if len(pub.events) != 3 || pub.events[0].exclude != "" || pub.events[0].userID <= 0 || pub.events[2].event.Chapter == nil || *pub.events[2].event.Chapter != 0 {
		t.Fatalf("bad events: %+v", pub.events)
	}
	t.Log("versions 1 -> 2 -> 3 -> 4; publish verified after commit, including chapter zero")
}
func TestLibraryValidationHTTP(t *testing.T) {
	_, r, token, pub, _ := libraryFixture(t)
	request(t, r, "POST", libraryPath, addOnePiece, token, 201, "")
	for _, body := range []string{`{}`, `{"manga_id":"one-piece","status":"bad"}`, `{"manga_id":"","status":"reading"}`, `{`, `null`} {
		request(t, r, "POST", libraryPath, body, token, 400, contracts.CodeInvalidInput)
	}
	for _, body := range []string{`{}`, `{"current_chapter":null}`, `{"current_chapter":-1}`, `{"current_chapter":1101}`, `{"current_chapter":1.5}`, `{"current_chapter":"2"}`, `{"current_chapter":1,"status":"bad"}`, `{"current_chapter":1} {}`, `null`} {
		request(t, r, "PUT", progressPath, body, token, 400, contracts.CodeInvalidInput)
	}
	request(t, r, "PUT", "/api/library/missing-manga-xyz/progress", `{"current_chapter":1}`, token, 404, contracts.CodeNotFound)
	request(t, r, "PUT", progressPath, `{"current_chapter":1}`, "", 401, contracts.CodeUnauthenticated)
	got := decodeLibrary(t, request(t, r, "GET", libraryPath, "", token, 200, ""))
	if len(pub.events) != 0 || len(got) != 1 || got[0].CurrentChapter != 0 || got[0].Version != 1 {
		t.Fatal("failed input changed state or published")
	}
}
func TestLibraryOwnershipHTTP(t *testing.T) {
	db, r, alice, pub, _ := libraryFixture(t)
	request(t, r, "POST", "/api/auth/register", credentials("bob", testPassword), "", 201, "")
	bob := login(t, r, "bob")
	var aliceID, bobID int64
	if err := db.QueryRow("SELECT id FROM users WHERE username='alice'").Scan(&aliceID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT id FROM users WHERE username='bob'").Scan(&bobID); err != nil {
		t.Fatal(err)
	}
	request(t, r, "POST", libraryPath, addOnePiece, alice, 201, "")
	if len(decodeLibrary(t, request(t, r, "GET", libraryPath, "", bob, 200, ""))) != 0 {
		t.Fatal("bob saw alice's row")
	}
	request(t, r, "PUT", progressPath, `{"current_chapter":25}`, bob, 403, contracts.CodeForbidden)
	request(t, r, "POST", libraryPath, addOnePiece, bob, 201, "")
	request(t, r, "PUT", progressPath, `{"current_chapter":25,"user_id":`+jsonNumber(aliceID)+`}`, bob, 200, "")
	a := decodeLibrary(t, request(t, r, "GET", libraryPath+"?user_id="+jsonNumber(bobID), "", alice, 200, ""))
	b := decodeLibrary(t, request(t, r, "GET", libraryPath, "", bob, 200, ""))
	if len(a) != 1 || len(b) != 1 || a[0].CurrentChapter != 0 || b[0].CurrentChapter != 25 || len(pub.events) != 1 || pub.events[0].userID != bobID {
		t.Fatal("ownership violated")
	}
	t.Log("alice and bob can own same manga independently; client-supplied user ID ignored")
}
func jsonNumber(n int64) string { b, _ := json.Marshal(n); return string(b) }
func TestLibraryCatalogUnavailable(t *testing.T) {
	db, r, token, pub, stop := libraryFixture(t)
	request(t, r, "POST", libraryPath, addOnePiece, token, 201, "")
	stop()
	request(t, r, "GET", libraryPath, "", token, 503, contracts.CodeCatalogUnavailable)
	request(t, r, "POST", libraryPath, `{"manga_id":"naruto","status":"reading"}`, token, 503, contracts.CodeCatalogUnavailable)
	request(t, r, "PUT", progressPath, `{"current_chapter":25}`, token, 503, contracts.CodeCatalogUnavailable)
	var count, chapter, version int
	if err := db.QueryRow("SELECT COUNT(*), MAX(current_chapter), MAX(version) FROM user_library").Scan(&count, &chapter, &version); err != nil {
		t.Fatal(err)
	}
	if count != 1 || chapter != 0 || version != 1 || len(pub.events) != 0 {
		t.Fatal("catalog failure changed database or published")
	}
	request(t, r, "GET", "/api/health", "", "", 200, "")
}
func TestLibraryPublisherFailure(t *testing.T) {
	_, r, token, pub, _ := libraryFixture(t)
	request(t, r, "POST", libraryPath, addOnePiece, token, 201, "")
	pub.fail = true
	e := decodeEntry(t, request(t, r, "PUT", progressPath, `{"current_chapter":25}`, token, 200, ""))
	got := decodeLibrary(t, request(t, r, "GET", libraryPath, "", token, 200, ""))
	if e.Version != 2 || len(got) != 1 || got[0] != e || len(pub.events) != 1 {
		t.Fatal("publish failure lost committed data")
	}
	t.Log("publisher failure leaves committed update successful")
}
func TestLibraryVersionPersistence(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "backend.db")
	db, err := OpenDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	result, err := db.Exec("INSERT INTO users(username,password_hash) VALUES('alice','test-only')")
	if err != nil {
		t.Fatal(err)
	}
	uid, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	repo := NewLibraryRepository(db)
	if _, err := repo.Add(ctx, uid, "one-piece", "reading"); err != nil {
		t.Fatal(err)
	}
	// Concurrent writes must allocate distinct versions without losing increments.
	const n = 8
	var wg sync.WaitGroup
	versions := make(chan int64, n)
	errs := make(chan error, n)
	for i := 1; i <= n; i++ {
		wg.Add(1)
		go func(ch int) {
			defer wg.Done()
			e, err := repo.Update(ctx, uid, "one-piece", ch, "")
			if err != nil {
				errs <- err
				return
			}
			versions <- e.Version
		}(i)
	}
	wg.Wait()
	close(versions)
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	seen := map[int64]bool{}
	for v := range versions {
		seen[v] = true
	}
	for v := int64(2); v <= n+1; v++ {
		if !seen[v] {
			t.Fatalf("missing version %d", v)
		}
	}
	e, err := repo.Update(ctx, uid, "one-piece", 25, "reading")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := NewLibraryRepository(reopened).List(ctx, uid)
	if err != nil || len(got) != 1 || got[0] != e || e.Version != n+2 || e.CurrentChapter != 25 {
		t.Fatalf("persistence: %+v %v", got, err)
	}
	t.Logf("%d concurrent writes; persisted chapter=%d version=%d after restart", n, e.CurrentChapter, e.Version)
}
