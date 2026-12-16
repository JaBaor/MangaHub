package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"mangahub/internal/config"
	"mangahub/internal/contracts"
)

const identityKey = "mangahub.identity"
const issuer = "mangahub"

type Identity struct {
	UserID   int64
	Username string
}
type claims struct {
	Username    string `json:"username"`
	AuthVersion int64  `json:"auth_version"`
	jwt.RegisteredClaims
}
type Auth struct {
	secret []byte
	ttl    time.Duration
	cfg    *config.Config
	users  *Users
}

func NewAuth(cfg *config.Config) (*Auth, error) {
	if err := cfg.ValidateBackend(); err != nil {
		return nil, err
	}
	if cfg.JWTTTL < time.Second {
		return nil, errors.New("JWT TTL must be at least one second")
	}
	return &Auth{secret: []byte(cfg.JWTSecret), ttl: cfg.JWTTTL, cfg: cfg}, nil
}

func (a *Auth) Role(username string) string {
	if a.cfg.IsAdmin(username) {
		return contracts.RoleAdmin
	}
	return contracts.RoleUser
}

func (a *Auth) SetUsers(users *Users) { a.users = users }

func (a *Auth) Issue(user User) (string, error) {
	now := time.Now()
	c := claims{Username: user.Username, AuthVersion: user.AuthVersion, RegisteredClaims: jwt.RegisteredClaims{Issuer: issuer, Subject: strconv.FormatInt(user.ID, 10), IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(a.ttl))}}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString(a.secret)
}

// Verify is reusable by the TCP, UDP and WebSocket hubs.
func (a *Auth) Verify(raw string) (Identity, error) {
	c := new(claims)
	t, err := jwt.ParseWithClaims(raw, c, func(t *jwt.Token) (any, error) { return a.secret, nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer(issuer), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	if err != nil || !t.Valid {
		return Identity{}, errors.New("invalid or expired token")
	}
	id, err := strconv.ParseInt(c.Subject, 10, 64)
	if err != nil || id <= 0 || c.AuthVersion <= 0 || !usernamePattern.MatchString(c.Username) {
		return Identity{}, errors.New("invalid identity")
	}
	if a.users != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		active := c.AuthVersion > 0 && a.users.IsActive(ctx, id, c.Username, c.AuthVersion)
		cancel()
		if !active {
			return Identity{}, errors.New("account is disabled or no longer exists")
		}
	}
	return Identity{UserID: id, Username: c.Username}, nil
}

// VerifyToken adapts Auth to contracts.TokenVerifier for the TCP hub.
func (a *Auth) VerifyToken(raw string) (int64, error) {
	identity, err := a.Verify(raw)
	return identity.UserID, err
}

// VerifyIdentityToken exposes the authenticated identity to protocol hubs.
func (a *Auth) VerifyIdentityToken(raw string) (int64, string, error) {
	identity, err := a.Verify(raw)
	return identity.UserID, identity.Username, err
}

func (a *Auth) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		parts := strings.Fields(c.GetHeader("Authorization"))
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			fail(c, http.StatusUnauthorized, contracts.CodeUnauthenticated, "Bearer token required")
			return
		}
		identity, err := a.Verify(parts[1])
		if err != nil {
			fail(c, http.StatusUnauthorized, contracts.CodeUnauthenticated, "invalid or expired token")
			return
		}
		c.Set(identityKey, identity)
		c.Next()
	}
}

func CurrentIdentity(c *gin.Context) (Identity, bool) {
	v, ok := c.Get(identityKey)
	if !ok {
		return Identity{}, false
	}
	i, ok := v.(Identity)
	return i, ok
}
func (a *Auth) RequireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		i, ok := CurrentIdentity(c)
		if !ok {
			fail(c, 401, contracts.CodeUnauthenticated, "authentication required")
			return
		}
		if !a.cfg.IsAdmin(i.Username) {
			fail(c, 403, contracts.CodeForbidden, "admin access required")
			return
		}
		c.Next()
	}
}
