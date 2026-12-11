package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	for _, k := range []string{"MANGAHUB_HTTP_ADDR", "MANGAHUB_TCP_ADDR", "MANGAHUB_UDP_ADDR", "MANGAHUB_GRPC_ADDR", "MANGAHUB_GRPC_TIMEOUT"} {
		t.Setenv(k, "")
	}
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":8080" || c.TCPAddr != ":9090" || c.UDPAddr != ":9091" || c.GRPCAddr != ":9092" {
		t.Fatalf("unexpected default ports: %+v", c)
	}
	if c.GRPCTimeout != 2*time.Second {
		t.Fatalf("GRPCTimeout = %v, want 2s", c.GRPCTimeout)
	}
}

func TestLoadOverrideAndBadDuration(t *testing.T) {
	t.Setenv("MANGAHUB_HTTP_ADDR", ":1234")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.HTTPAddr != ":1234" {
		t.Fatalf("HTTPAddr = %q", c.HTTPAddr)
	}

	t.Setenv("MANGAHUB_GRPC_TIMEOUT", "soon")
	if _, err := Load(); err == nil {
		t.Fatal("expected error for invalid duration")
	}
}

func TestValidateBackend(t *testing.T) {
	c := &Config{}
	if c.ValidateBackend() == nil {
		t.Fatal("empty secret must be rejected")
	}
	c.JWTSecret = "short"
	if c.ValidateBackend() == nil {
		t.Fatal("short secret must be rejected")
	}
	c.JWTSecret = "a-long-enough-secret-value"
	if err := c.ValidateBackend(); err != nil {
		t.Fatal(err)
	}
}

func TestIsAdmin(t *testing.T) {
	c := &Config{AdminUsers: splitCSV("admin, teacher ,")}
	if !c.IsAdmin("teacher") || !c.IsAdmin("admin") || c.IsAdmin("bob") {
		t.Fatalf("IsAdmin wrong for %v", c.AdminUsers)
	}
}

func TestLoadDotEnv(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".env")
	content := "# comment\nDOTENV_A=one\nDOTENV_B=\"two words\"  \nDOTENV_C=three # trailing\nDOTENV_KEEP=fromfile\n"
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOTENV_KEEP", "fromenv")
	for _, k := range []string{"DOTENV_A", "DOTENV_B", "DOTENV_C"} {
		os.Unsetenv(k)
		t.Cleanup(func() { os.Unsetenv(k) })
	}
	if err := LoadDotEnv(p); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("DOTENV_A") != "one" || os.Getenv("DOTENV_B") != "two words" || os.Getenv("DOTENV_C") != "three" {
		t.Fatal("dotenv values not loaded correctly")
	}
	if os.Getenv("DOTENV_KEEP") != "fromenv" {
		t.Fatal("existing environment must win over .env")
	}
	if err := LoadDotEnv(filepath.Join(dir, "missing.env")); err != nil {
		t.Fatalf("missing file must not error: %v", err)
	}
}
