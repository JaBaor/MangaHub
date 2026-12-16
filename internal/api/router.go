package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"mangahub/internal/contracts"
)

func fail(c *gin.Context, status int, code, message string) {
	c.AbortWithStatusJSON(status, contracts.NewError(code, message))
}

// NewRouter leaves a single integration point for future catalog, library and WS routes.
func NewRouter(users *Users, auth *Auth) *gin.Engine {
	r := gin.New()
	_ = r.SetTrustedProxies(nil)
	r.Use(gin.Logger(), gin.CustomRecovery(func(c *gin.Context, _ any) { fail(c, 500, contracts.CodeInternal, "internal server error") }))
	r.NoRoute(func(c *gin.Context) { fail(c, 404, contracts.CodeNotFound, "route not found") })
	r.HandleMethodNotAllowed = true
	r.NoMethod(func(c *gin.Context) { fail(c, 405, contracts.CodeInvalidInput, "method not allowed") })
	r.GET("/api/health", func(c *gin.Context) { c.JSON(200, gin.H{"status": "ok"}) })
	r.POST("/api/auth/register", func(c *gin.Context) {
		req, ok := readAuth(c)
		if !ok {
			return
		}
		if err := ValidateCredentials(req.Username, req.Password); err != nil {
			fail(c, 400, contracts.CodeInvalidInput, err.Error())
			return
		}
		err := users.Register(c.Request.Context(), req.Username, req.Password)
		switch {
		case errors.Is(err, ErrDuplicate):
			fail(c, 409, contracts.CodeConflict, "username already exists")
		case errors.Is(err, ErrReserved):
			fail(c, 403, contracts.CodeForbidden, "reserved username")
		case err != nil:
			log.Printf("register: database operation failed: %v", err)
			fail(c, 500, contracts.CodeInternal, "could not register user")
		default:
			c.JSON(201, gin.H{"username": req.Username})
		}
	})
	r.POST("/api/auth/login", func(c *gin.Context) {
		req, ok := readAuth(c)
		if !ok {
			return
		}
		if req.Username == "" || req.Password == "" {
			fail(c, 400, contracts.CodeInvalidInput, "username and password are required")
			return
		}
		if ValidateCredentials(req.Username, req.Password) != nil {
			fail(c, 401, contracts.CodeUnauthenticated, "invalid username or password")
			return
		}
		u, err := users.Authenticate(c.Request.Context(), req.Username, req.Password)
		if errors.Is(err, ErrInvalidCredentials) {
			fail(c, 401, contracts.CodeUnauthenticated, "invalid username or password")
			return
		}
		if err != nil {
			log.Printf("login: database operation failed: %v", err)
			fail(c, 500, contracts.CodeInternal, "could not authenticate user")
			return
		}
		token, err := auth.Issue(u)
		if err != nil {
			fail(c, 500, contracts.CodeInternal, "could not issue token")
			return
		}
		c.JSON(200, contracts.LoginResponse{Token: token, Username: u.Username, Role: auth.Role(u.Username)})
	})
	r.GET("/api/admin/users", auth.Middleware(), auth.RequireAdmin(), func(c *gin.Context) {
		accounts, err := users.ListAccounts(c.Request.Context())
		if err != nil {
			fail(c, 500, contracts.CodeInternal, "could not load accounts")
			return
		}
		c.JSON(200, accounts)
	})
	r.PUT("/api/admin/users/:username/active", auth.Middleware(), auth.RequireAdmin(), func(c *gin.Context) {
		username := c.Param("username")
		if !usernamePattern.MatchString(username) {
			fail(c, 400, contracts.CodeInvalidInput, "invalid username")
			return
		}
		var req struct {
			Active *bool `json:"active"`
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
		dec := json.NewDecoder(c.Request.Body)
		if err := dec.Decode(&req); err != nil || req.Active == nil || dec.Decode(new(any)) != io.EOF {
			fail(c, 400, contracts.CodeInvalidInput, "active must be a boolean")
			return
		}
		if users.IsAdmin(username) {
			fail(c, 403, contracts.CodeForbidden, "configured admin accounts cannot be disabled")
			return
		}
		identity, _ := CurrentIdentity(c)
		if username == identity.Username && !*req.Active {
			fail(c, 400, contracts.CodeInvalidInput, "you cannot disable your own account")
			return
		}
		if err := users.SetAccountActive(c.Request.Context(), username, *req.Active); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				fail(c, 404, contracts.CodeNotFound, "account not found")
				return
			}
			if errors.Is(err, ErrProtectedAdmin) {
				fail(c, 403, contracts.CodeForbidden, err.Error())
				return
			}
			fail(c, 500, contracts.CodeInternal, "could not update account")
			return
		}
		c.JSON(200, gin.H{"username": username, "active": *req.Active})
	})
	return r
}

func readAuth(c *gin.Context) (contracts.AuthRequest, bool) {
	var req contracts.AuthRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	dec := json.NewDecoder(c.Request.Body)
	if err := dec.Decode(&req); err != nil {
		fail(c, 400, contracts.CodeInvalidInput, "invalid JSON body")
		return req, false
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		fail(c, 400, contracts.CodeInvalidInput, "expected one JSON object")
		return req, false
	}
	return req, true
}
