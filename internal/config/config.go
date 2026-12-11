// Package config loads MangaHub settings from environment variables
// (optionally pre-populated from a .env file). Every address and port in the
// project comes from here, so nothing is hardcoded elsewhere.
package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// Config holds all runtime settings for the three programs. Each program uses
// only the fields it needs; Validate* helpers check those.
type Config struct {
	// Backend listeners
	HTTPAddr  string // REST + WebSocket
	TCPAddr   string // TCP progress hub
	UDPAddr   string // UDP notification listener
	BackendDB string // SQLite file for users + library

	// Auth
	JWTSecret  string
	JWTTTL     time.Duration
	AdminUsers []string

	// Catalog service
	GRPCAddr  string // address the catalog gRPC server listens on
	CatalogDB string // SQLite file for manga
	SeedFile  string // seed JSON, imported only when the catalog is empty

	// Backend -> catalog gRPC client
	CatalogAddr string
	GRPCTimeout time.Duration

	// Optional Redis cache
	RedisAddr string
	CacheTTL  time.Duration

	// TUI client
	APIURL    string
	WSURL     string
	TCPServer string
	UDPServer string
}

// Load reads configuration from the environment, applying defaults that match
// the suggested ports in the assignment (HTTP/WS 8080, TCP 9090, UDP 9091,
// gRPC 9092, Redis 6379). It returns an error only for malformed values.
func Load() (*Config, error) {
	var errs []error
	dur := func(key, def string) time.Duration {
		raw := get(key, def)
		d, err := time.ParseDuration(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: invalid duration %q", key, raw))
			d, _ = time.ParseDuration(def)
		}
		return d
	}

	c := &Config{
		HTTPAddr:  get("MANGAHUB_HTTP_ADDR", ":8080"),
		TCPAddr:   get("MANGAHUB_TCP_ADDR", ":9090"),
		UDPAddr:   get("MANGAHUB_UDP_ADDR", ":9091"),
		BackendDB: get("MANGAHUB_BACKEND_DB", "data/backend.db"),

		JWTSecret:  get("MANGAHUB_JWT_SECRET", ""),
		JWTTTL:     dur("MANGAHUB_JWT_TTL", "24h"),
		AdminUsers: splitCSV(get("MANGAHUB_ADMIN_USERS", "admin")),

		GRPCAddr:  get("MANGAHUB_GRPC_ADDR", ":9092"),
		CatalogDB: get("MANGAHUB_CATALOG_DB", "data/catalog.db"),
		SeedFile:  get("MANGAHUB_SEED_FILE", "data/seed_manga.json"),

		CatalogAddr: get("MANGAHUB_CATALOG_ADDR", "localhost:9092"),
		GRPCTimeout: dur("MANGAHUB_GRPC_TIMEOUT", "2s"),

		RedisAddr: get("MANGAHUB_REDIS_ADDR", "localhost:6379"),
		CacheTTL:  dur("MANGAHUB_CACHE_TTL", "30s"),

		APIURL:    get("MANGAHUB_API_URL", "http://localhost:8080"),
		WSURL:     get("MANGAHUB_WS_URL", "ws://localhost:8080/ws"),
		TCPServer: get("MANGAHUB_TCP_SERVER", "localhost:9090"),
		UDPServer: get("MANGAHUB_UDP_SERVER", "localhost:9091"),
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return c, nil
}

// ValidateBackend checks the settings the Gin backend cannot run without.
func (c *Config) ValidateBackend() error {
	if c.JWTSecret == "" {
		return errors.New("MANGAHUB_JWT_SECRET must be set (see .env.example)")
	}
	if len(c.JWTSecret) < 16 {
		return errors.New("MANGAHUB_JWT_SECRET is too short (use at least 16 characters)")
	}
	return nil
}

// IsAdmin reports whether username may use the admin endpoints.
func (c *Config) IsAdmin(username string) bool {
	for _, a := range c.AdminUsers {
		if a == username {
			return true
		}
	}
	return false
}

// LoadDotEnv reads KEY=VALUE lines from path and sets any variable that is not
// already set in the environment. A missing file is not an error, so programs
// work with plain environment variables too. Supports full-line and trailing
// "# comments" and optional surrounding quotes.
func LoadDotEnv(path string) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if len(val) >= 2 && (val[0] == '"' || val[0] == '\'') && val[len(val)-1] == val[0] {
			val = val[1 : len(val)-1]
		} else if i := strings.Index(val, " #"); i >= 0 {
			val = strings.TrimSpace(val[:i])
		}
		if _, set := os.LookupEnv(key); !set {
			if err := os.Setenv(key, val); err != nil {
				return err
			}
		}
	}
	return sc.Err()
}

func get(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
