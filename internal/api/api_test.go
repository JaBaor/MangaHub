package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"mangahub/internal/config"
	"mangahub/internal/contracts"
)

const testPassword = "DemoPassword123!"

func fixture(t *testing.T) (*sql.DB, *Users, *Auth, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{JWTSecret: "test-only-secret-not-for-production", JWTTTL: time.Hour, AdminUsers: []string{"admin"}}
	db, err := OpenDatabase(context.Background(), filepath.Join(t.TempDir(), "backend.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	users, err := NewUsers(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	auth, err := NewAuth(cfg)
	if err != nil {
		t.Fatal(err)
	}
	auth.SetUsers(users)
	r := NewRouter(users, auth)
	// Test-only routes exercise middleware without exposing extra production APIs.
	r.GET("/test/private", auth.Middleware(), func(c *gin.Context) {
		i, _ := CurrentIdentity(c)
		c.JSON(200, gin.H{"user_id": i.UserID, "username": i.Username})
	})
	r.GET("/test/admin", auth.Middleware(), auth.RequireAdmin(), func(c *gin.Context) { c.JSON(200, gin.H{"status": "ok"}) })
	return db, users, auth, r
}
func request(t *testing.T, r *gin.Engine, method, path, body, token string, want int, code string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("%s %s: want %d, got %d: %s", method, path, want, w.Code, w.Body.String())
	}
	if code != "" {
		var e contracts.ErrorResponse
		if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil || e.Error.Code != code {
			t.Fatalf("want error %s, got %s", code, w.Body.String())
		}
	}
	t.Logf("%s %s -> %d %s", method, path, w.Code, code)
	return w
}
func credentials(name, password string) string {
	b, _ := json.Marshal(contracts.AuthRequest{Username: name, Password: password})
	return string(b)
}
func login(t *testing.T, r *gin.Engine, name string) string {
	t.Helper()
	w := request(t, r, "POST", "/api/auth/login", credentials(name, testPassword), "", 200, "")
	var p contracts.LoginResponse
	wantRole := contracts.RoleUser
	if name == "admin" {
		wantRole = contracts.RoleAdmin
	}
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || p.Username != name || p.Token == "" || p.Role != wantRole {
		t.Fatal("invalid login response")
	}
	return p.Token
}
func TestHealth(t *testing.T) {
	_, _, _, r := fixture(t)
	w := request(t, r, "GET", "/api/health", "", "", 200, "")
	if !strings.Contains(w.Body.String(), `"status":"ok"`) {
		t.Fatal(w.Body.String())
	}
	request(t, r, "GET", "/unknown", "", "", 404, contracts.CodeNotFound)
}
func TestRegister(t *testing.T) {
	db, _, _, r := fixture(t)
	request(t, r, "POST", "/api/auth/register", credentials("alice", testPassword), "", 201, "")
	request(t, r, "POST", "/api/auth/register", credentials("alice", testPassword), "", 409, contracts.CodeConflict)
	request(t, r, "POST", "/api/auth/register", credentials("ab", "short"), "", 400, contracts.CodeInvalidInput)
	request(t, r, "POST", "/api/auth/register", `{`, "", 400, contracts.CodeInvalidInput)
	request(t, r, "POST", "/api/auth/register", credentials("admin", testPassword), "", 403, contracts.CodeForbidden)
	var hash string
	if err := db.QueryRow("SELECT password_hash FROM users WHERE username='alice'").Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash == testPassword || bcrypt.CompareHashAndPassword([]byte(hash), []byte(testPassword)) != nil {
		t.Fatal("password not properly hashed")
	}
	t.Log("bcrypt hash verified; no plaintext stored")
}
func TestLogin(t *testing.T) {
	_, _, auth, r := fixture(t)
	request(t, r, "POST", "/api/auth/register", credentials("alice", testPassword), "", 201, "")
	token := login(t, r, "alice")
	i, err := auth.Verify(token)
	if err != nil || i.UserID <= 0 || i.Username != "alice" {
		t.Fatal("invalid JWT identity", err)
	}
	request(t, r, "POST", "/api/auth/login", credentials("alice", "WrongPassword123"), "", 401, contracts.CodeUnauthenticated)
	request(t, r, "POST", "/api/auth/login", credentials("missing", testPassword), "", 401, contracts.CodeUnauthenticated)
}
func TestJWTMiddleware(t *testing.T) {
	_, _, auth, r := fixture(t)
	request(t, r, "POST", "/api/auth/register", credentials("alice", testPassword), "", 201, "")
	token := login(t, r, "alice")
	w := request(t, r, "GET", "/test/private?user_id=999", "", token, 200, "")
	var body struct {
		UserID   int64  `json:"user_id"`
		Username string `json:"username"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.UserID == 999 || body.UserID <= 0 || body.Username != "alice" {
		t.Fatal("client controlled identity")
	}
	request(t, r, "GET", "/test/private", "", "", 401, contracts.CodeUnauthenticated)
	request(t, r, "GET", "/test/private", "", "bad.token.value", 401, contracts.CodeUnauthenticated)
	c := claims{Username: "alice", RegisteredClaims: jwt.RegisteredClaims{Issuer: issuer, Subject: "1", IssuedAt: jwt.NewNumericDate(time.Now().Add(-time.Hour)), ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Minute))}}
	expired, err := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString(auth.secret)
	if err != nil {
		t.Fatal(err)
	}
	request(t, r, "GET", "/test/private", "", expired, 401, contracts.CodeUnauthenticated)
	c.ExpiresAt = jwt.NewNumericDate(time.Now().Add(time.Hour))
	wrong, err := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString([]byte("wrong signing secret"))
	if err != nil {
		t.Fatal(err)
	}
	request(t, r, "GET", "/test/private", "", wrong, 401, contracts.CodeUnauthenticated)
	otherAlg, err := jwt.NewWithClaims(jwt.SigningMethodHS384, c).SignedString(auth.secret)
	if err != nil {
		t.Fatal(err)
	}
	request(t, r, "GET", "/test/private", "", otherAlg, 401, contracts.CodeUnauthenticated)
}
func TestAdminAuthorization(t *testing.T) {
	_, users, _, r := fixture(t)
	request(t, r, "POST", "/api/auth/register", credentials("alice", testPassword), "", 201, "")
	request(t, r, "GET", "/test/admin", "", login(t, r, "alice"), 403, contracts.CodeForbidden)
	if err := users.ProvisionAdmin(context.Background(), "admin", testPassword); err != nil {
		t.Fatal(err)
	}
	request(t, r, "GET", "/test/admin", "", login(t, r, "admin"), 200, "")
	if err := users.ProvisionAdmin(context.Background(), "alice", testPassword); err == nil {
		t.Fatal("non-admin provisioned")
	}
}

func TestAdminCanViewAndDisableUserAccounts(t *testing.T) {
	_, users, _, r := fixture(t)
	request(t, r, "POST", "/api/auth/register", credentials("alice", testPassword), "", 201, "")
	adminToken := ""
	if err := users.ProvisionAdmin(context.Background(), "admin", testPassword); err != nil {
		t.Fatal(err)
	}
	adminToken = login(t, r, "admin")
	aliceToken := login(t, r, "alice")
	request(t, r, "GET", "/api/admin/users", "", aliceToken, 403, contracts.CodeForbidden)
	w := request(t, r, "GET", "/api/admin/users", "", adminToken, 200, "")
	if !strings.Contains(w.Body.String(), `"username":"alice"`) || !strings.Contains(w.Body.String(), `"role":"user"`) {
		t.Fatal(w.Body.String())
	}
	request(t, r, "PUT", "/api/admin/users/alice/active", `{"active":false}`, adminToken, 200, "")
	request(t, r, "GET", "/test/private", "", aliceToken, 401, contracts.CodeUnauthenticated)
	request(t, r, "POST", "/api/auth/login", credentials("alice", testPassword), "", 401, contracts.CodeUnauthenticated)
	request(t, r, "PUT", "/api/admin/users/alice/active", `{"active":true}`, adminToken, 200, "")
	request(t, r, "GET", "/test/private", "", aliceToken, 401, contracts.CodeUnauthenticated)
	newAliceToken := login(t, r, "alice")
	request(t, r, "GET", "/test/private", "", newAliceToken, 200, "")
	request(t, r, "PUT", "/api/admin/users/admin/active", `{"active":false}`, adminToken, 403, contracts.CodeForbidden)
	request(t, r, "PUT", "/api/admin/users/admin/active", `{"active":true}`, adminToken, 403, contracts.CodeForbidden)
}
func TestBackendPersistence(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "backend.db")
	cfg := &config.Config{}
	db, err := OpenDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	users, err := NewUsers(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := users.Register(ctx, "alice", testPassword); err != nil {
		t.Fatal(err)
	}
	u, err := users.Authenticate(ctx, "alice", testPassword)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO user_library(user_id,manga_id,status) VALUES(?,?,'reading')`, u.ID, "one-piece"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO user_library(user_id,manga_id,status) VALUES(?,?,'reading')`, u.ID, "one-piece"); err == nil {
		t.Fatal("duplicate library row accepted")
	}
	if _, err = db.Exec(`INSERT INTO user_library(user_id,manga_id,status) VALUES(99999,'one-piece','reading')`); err == nil {
		t.Fatal("foreign key not enforced")
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db2, err := OpenDatabase(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()
	users2, err := NewUsers(db2, cfg)
	if err != nil {
		t.Fatal(err)
	}
	u2, err := users2.Authenticate(ctx, "alice", testPassword)
	if err != nil || u.ID != u2.ID {
		t.Fatal("user did not persist", err)
	}
	var version int
	var chapter int
	if err = db2.QueryRow(`SELECT version,current_chapter FROM user_library WHERE user_id=?`, u.ID).Scan(&version, &chapter); err != nil || version != 1 || chapter != 0 {
		t.Fatal("library did not persist", err)
	}
	t.Log("user and library row survived database restart")
}

func TestOpenDatabaseMigratesExistingUsersTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`CREATE TABLE users (id INTEGER PRIMARY KEY, username TEXT NOT NULL UNIQUE, password_hash TEXT NOT NULL, created_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`INSERT INTO users(id,username,password_hash,created_at) VALUES(1,'legacy','hash','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := OpenDatabase(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var active bool
	var version int64
	if err := db.QueryRow(`SELECT active,auth_version FROM users WHERE username='legacy'`).Scan(&active, &version); err != nil || !active || version != 1 {
		t.Fatalf("existing account was not migrated: active=%v version=%d err=%v", active, version, err)
	}
	if _, err := NewChatRepository(db).ListChat(context.Background(), "general", maxRoomHistory); err != nil {
		t.Fatalf("chat storage schema missing after migration: %v", err)
	}
}
