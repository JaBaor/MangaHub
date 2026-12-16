package tui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mangahub/internal/contracts"
)

func TestAPIClientRequiresTokenForAuthenticatedRequest(t *testing.T) {
	requestReceived := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requestReceived = true
	}))
	defer server.Close()

	client, err := NewAPIClient(server.URL, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.SearchManga(context.Background(), "")
	if err == nil || err.Error() != "sign in to continue" {
		t.Fatalf("SearchManga error = %v, want sign-in error", err)
	}
	if requestReceived {
		t.Fatal("request reached server without a token")
	}
}

func TestAPIClientSendsBearerTokenAndParsesSearchResults(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer in-memory-token" {
			t.Errorf("Authorization = %q, want bearer token", got)
		}
		if got := r.URL.Query().Get("q"); got != "space cats" {
			t.Errorf("query = %q, want decoded search term", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"id": "space-cats", "title": "Space Cats", "total_chapters": 12},
		})
	}))
	defer server.Close()

	client, err := NewAPIClient(server.URL, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	client.SetToken("in-memory-token")
	results, err := client.SearchManga(context.Background(), "space cats")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].ID != "space-cats" || results[0].TotalChapters != 12 {
		t.Fatalf("unexpected search response: %+v", results)
	}
}

func TestAPIClientLoginKeepsTokenForAuthenticatedRequests(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"token":    "issued-token",
				"username": "reader",
				"role":     "user",
			})
		case "/api/manga":
			if got := r.Header.Get("Authorization"); got != "Bearer issued-token" {
				t.Errorf("Authorization = %q, want login token", got)
			}
			_, _ = w.Write([]byte("[]"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := NewAPIClient(server.URL, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Login(context.Background(), "reader", "correct-horse")
	if err != nil {
		t.Fatal(err)
	}
	if response.Username != "reader" || response.Role != contracts.RoleUser {
		t.Fatalf("login identity = %+v, want reader/user", response)
	}
	if _, err := client.SearchManga(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
}

func TestAPIClientReturnsStructuredBackendError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"code":"invalid_input","message":"chapter must be between 0 and 12"}}`))
	}))
	defer server.Close()

	client, err := NewAPIClient(server.URL, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	client.SetToken("token")
	_, err = client.SearchManga(context.Background(), "")
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("error type = %T, want *APIError", err)
	}
	if apiErr.Status != http.StatusBadRequest || apiErr.Code != "invalid_input" || apiErr.Message != "chapter must be between 0 and 12" {
		t.Fatalf("unexpected API error: %+v", apiErr)
	}
}

func TestAPIClientAddsTCPOriginHeaderToProgressWrites(t *testing.T) {
	seen := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("X-Session-ID")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	client, err := NewAPIClient(server.URL, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	client.SetToken("token")
	client.SetSessionID("session-abc")
	if _, err := client.UpdateProgress(context.Background(), "one-piece", contracts.ProgressRequest{CurrentChapter: 12}); err != nil {
		t.Fatal(err)
	}
	if got := <-seen; got != "session-abc" {
		t.Fatalf("X-Session-ID=%q", got)
	}
}

func TestAPIClientHidesTransportDetails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	client, err := NewAPIClient(server.URL, time.Second)
	if err != nil {
		server.Close()
		t.Fatal(err)
	}
	server.Close()

	err = client.Health(context.Background())
	if err == nil || err.Error() != "backend unavailable" {
		t.Fatalf("Health error = %v, want sanitized backend-unavailable message", err)
	}
}

func TestNewAPIClientRejectsInvalidURLOrTimeout(t *testing.T) {
	for _, test := range []struct {
		name    string
		url     string
		timeout time.Duration
	}{
		{name: "relative URL", url: "/api", timeout: time.Second},
		{name: "unsupported scheme", url: "file:///tmp/api", timeout: time.Second},
		{name: "zero timeout", url: "http://localhost", timeout: 0},
		{name: "query in base URL", url: "http://localhost?token=unexpected", timeout: time.Second},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NewAPIClient(test.url, test.timeout); err == nil {
				t.Fatal("NewAPIClient returned nil error")
			}
		})
	}
}
