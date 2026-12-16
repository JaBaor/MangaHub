package api

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"

	"golang.org/x/crypto/bcrypt"
	"mangahub/internal/config"
)

var (
	ErrDuplicate          = errors.New("username already exists")
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrReserved           = errors.New("username is reserved for local admin provisioning")
	ErrProtectedAdmin     = errors.New("configured admin accounts cannot be disabled")
	usernamePattern       = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{2,31}$`)
)

type User struct {
	ID          int64
	Username    string
	AuthVersion int64
}
type Account struct {
	Username string `json:"username"`
	Role     string `json:"role"`
	Active   bool   `json:"active"`
}
type Users struct {
	db        *sql.DB
	cfg       *config.Config
	dummyHash []byte
}

func NewUsers(db *sql.DB, cfg *config.Config) (*Users, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte("unused timing equalizer"), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	return &Users{db: db, cfg: cfg, dummyHash: hash}, nil
}

func ValidateCredentials(username, password string) error {
	if !usernamePattern.MatchString(username) {
		return errors.New("username must be 3-32 ASCII letters, digits, underscores, dots or hyphens, starting with a letter, digit or underscore")
	}
	if len(password) < 8 || len(password) > 72 {
		return errors.New("password must be 8-72 bytes")
	}
	if strings.TrimSpace(password) == "" {
		return errors.New("password cannot be blank")
	}
	return nil
}

func (u *Users) Register(ctx context.Context, username, password string) error {
	if u.cfg.IsAdmin(username) {
		return ErrReserved
	}
	return u.create(ctx, username, password)
}

// ProvisionAdmin is deliberately local-only, not an HTTP endpoint.
func (u *Users) ProvisionAdmin(ctx context.Context, username, password string) error {
	if !u.cfg.IsAdmin(username) {
		return errors.New("username is not in MANGAHUB_ADMIN_USERS")
	}
	return u.create(ctx, username, password)
}

func (u *Users) create(ctx context.Context, username, password string) error {
	if err := ValidateCredentials(username, password); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	res, err := u.db.ExecContext(ctx, `INSERT INTO users(username,password_hash) VALUES(?,?) ON CONFLICT(username) DO NOTHING`, username, string(hash))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrDuplicate
	}
	return nil
}

func (u *Users) Authenticate(ctx context.Context, username, password string) (User, error) {
	var user User
	var hash string
	var active bool
	err := u.db.QueryRowContext(ctx, `SELECT id,username,password_hash,active,auth_version FROM users WHERE username=?`, username).Scan(&user.ID, &user.Username, &hash, &active, &user.AuthVersion)
	if errors.Is(err, sql.ErrNoRows) {
		_ = bcrypt.CompareHashAndPassword(u.dummyHash, []byte(password))
		return User{}, ErrInvalidCredentials
	}
	if err != nil {
		return User{}, err
	}
	passwordValid := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
	if !active || !passwordValid {
		return User{}, ErrInvalidCredentials
	}
	return user, nil
}

func (u *Users) IsActive(ctx context.Context, userID int64, username string, authVersion int64) bool {
	var active bool
	var currentVersion int64
	err := u.db.QueryRowContext(ctx, `SELECT active,auth_version FROM users WHERE id=? AND username=?`, userID, username).Scan(&active, &currentVersion)
	return err == nil && active && currentVersion == authVersion
}

func (u *Users) ListAccounts(ctx context.Context) ([]Account, error) {
	rows, err := u.db.QueryContext(ctx, `SELECT username,active FROM users ORDER BY username COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	accounts := make([]Account, 0)
	for rows.Next() {
		var account Account
		if err := rows.Scan(&account.Username, &account.Active); err != nil {
			return nil, err
		}
		account.Role = u.cfgRole(account.Username)
		accounts = append(accounts, account)
	}
	return accounts, rows.Err()
}

func (u *Users) SetAccountActive(ctx context.Context, username string, active bool) error {
	if u.cfg.IsAdmin(username) {
		return ErrProtectedAdmin
	}
	result, err := u.db.ExecContext(ctx, `UPDATE users SET active=?,auth_version=auth_version+1 WHERE username=? AND active<>?`, active, username, active)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		var exists int
		if err := u.db.QueryRowContext(ctx, `SELECT 1 FROM users WHERE username=?`, username).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
			return sql.ErrNoRows
		} else if err != nil {
			return err
		}
	}
	return nil
}

func (u *Users) cfgRole(username string) string {
	if u.cfg.IsAdmin(username) {
		return "admin"
	}
	return "user"
}

func (u *Users) IsAdmin(username string) bool { return u.cfg.IsAdmin(username) }
