package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"mangahub/internal/contracts"
)

const maxResponseSize = 1 << 20

// APIClient is the TUI's HTTP boundary. Its token remains in memory only.
type APIClient struct {
	baseURL string
	http    *http.Client

	mu        sync.RWMutex
	token     string
	sessionID string
}

// APIError is a controlled error returned by the backend.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("backend returned HTTP %d", e.Status)
}

// NewAPIClient validates the configured API URL and prepares a bounded client.
func NewAPIClient(baseURL string, timeout time.Duration) (*APIClient, error) {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("API URL must be an absolute http or https URL")
	}
	if timeout <= 0 {
		return nil, errors.New("HTTP timeout must be greater than zero")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return &APIClient{
		baseURL: strings.TrimRight(u.String(), "/"),
		http:    &http.Client{Timeout: timeout},
	}, nil
}

// SetToken updates the in-memory bearer token. An empty value signs out.
func (c *APIClient) SetToken(token string) {
	c.mu.Lock()
	c.token = token
	c.mu.Unlock()
}

func (c *APIClient) getToken() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.token
}

// SetSessionID attaches the current TCP session to progress writes for echo suppression.
func (c *APIClient) SetSessionID(sessionID string) {
	c.mu.Lock()
	c.sessionID = sessionID
	c.mu.Unlock()
}

func (c *APIClient) getSessionID() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sessionID
}

func (c *APIClient) Health(ctx context.Context) error {
	var response struct {
		Status string `json:"status"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/health", nil, false, &response); err != nil {
		return err
	}
	if response.Status != "ok" {
		return errors.New("backend health check returned an unexpected response")
	}
	return nil
}

func (c *APIClient) Register(ctx context.Context, username, password string) error {
	return c.do(ctx, http.MethodPost, "/api/auth/register", contracts.AuthRequest{
		Username: username,
		Password: password,
	}, false, nil)
}

func (c *APIClient) Login(ctx context.Context, username, password string) (contracts.LoginResponse, error) {
	var response contracts.LoginResponse
	err := c.do(ctx, http.MethodPost, "/api/auth/login", contracts.AuthRequest{
		Username: username,
		Password: password,
	}, false, &response)
	if err != nil {
		return contracts.LoginResponse{}, err
	}
	if response.Token == "" || response.Username == "" || (response.Role != contracts.RoleUser && response.Role != contracts.RoleAdmin) {
		return contracts.LoginResponse{}, errors.New("backend returned an incomplete login response")
	}
	c.SetToken(response.Token)
	return response, nil
}

func (c *APIClient) PublishRelease(ctx context.Context, mangaID string, chapter int) (contracts.ReleaseResponse, error) {
	var response contracts.ReleaseResponse
	err := c.do(ctx, http.MethodPost, "/api/admin/manga/"+url.PathEscape(mangaID)+"/release", contracts.ReleaseRequest{Chapter: chapter}, true, &response)
	return response, err
}

func (c *APIClient) AdminAccounts(ctx context.Context) ([]contracts.AdminAccount, error) {
	var response []contracts.AdminAccount
	err := c.do(ctx, http.MethodGet, "/api/admin/users", nil, true, &response)
	return response, err
}

func (c *APIClient) SetAccountActive(ctx context.Context, username string, active bool) error {
	return c.do(ctx, http.MethodPut, "/api/admin/users/"+url.PathEscape(username)+"/active", struct {
		Active bool `json:"active"`
	}{Active: active}, true, nil)
}

func (c *APIClient) SearchManga(ctx context.Context, query string) ([]contracts.Manga, error) {
	path := "/api/manga"
	if query != "" {
		path += "?q=" + url.QueryEscape(query)
	}
	var response []contracts.Manga
	if err := c.do(ctx, http.MethodGet, path, nil, true, &response); err != nil {
		return nil, err
	}
	if response == nil {
		response = []contracts.Manga{}
	}
	return response, nil
}

func (c *APIClient) GetManga(ctx context.Context, id string) (contracts.Manga, error) {
	var response contracts.Manga
	err := c.do(ctx, http.MethodGet, "/api/manga/"+url.PathEscape(id), nil, true, &response)
	return response, err
}

func (c *APIClient) AddToLibrary(ctx context.Context, mangaID, status string) (contracts.LibraryEntry, error) {
	var response contracts.LibraryEntry
	err := c.do(ctx, http.MethodPost, "/api/library", contracts.AddLibraryRequest{
		MangaID: mangaID,
		Status:  status,
	}, true, &response)
	return response, err
}

func (c *APIClient) MyLibrary(ctx context.Context) ([]contracts.LibraryEntry, error) {
	var response []contracts.LibraryEntry
	if err := c.do(ctx, http.MethodGet, "/api/library", nil, true, &response); err != nil {
		return nil, err
	}
	if response == nil {
		response = []contracts.LibraryEntry{}
	}
	return response, nil
}

func (c *APIClient) UpdateProgress(ctx context.Context, mangaID string, request contracts.ProgressRequest) (contracts.LibraryEntry, error) {
	var response contracts.LibraryEntry
	err := c.do(ctx, http.MethodPut, "/api/library/"+url.PathEscape(mangaID)+"/progress", request, true, &response)
	return response, err
}

func (c *APIClient) RemoveFromLibrary(ctx context.Context, mangaID string) error {
	return c.do(ctx, http.MethodDelete, "/api/library/"+url.PathEscape(mangaID), nil, true, nil)
}

func (c *APIClient) do(ctx context.Context, method, path string, body any, authenticated bool, dst any) error {
	var requestBody io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		requestBody = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, requestBody)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if authenticated {
		token := c.getToken()
		if token == "" {
			return errors.New("sign in to continue")
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if method == http.MethodPut && strings.HasSuffix(path, "/progress") {
		if sessionID := c.getSessionID(); sessionID != "" {
			req.Header.Set("X-Session-ID", sessionID)
		}
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return errors.New("backend unavailable")
	}
	defer resp.Body.Close()
	reader := io.LimitReader(resp.Body, maxResponseSize+1)
	data, err := io.ReadAll(reader)
	if err != nil {
		return fmt.Errorf("read backend response: %w", err)
	}
	if len(data) > maxResponseSize {
		return errors.New("backend response exceeded the size limit")
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		var errorResponse contracts.ErrorResponse
		if err := json.Unmarshal(data, &errorResponse); err != nil {
			return &APIError{Status: resp.StatusCode, Message: fmt.Sprintf("backend returned HTTP %d", resp.StatusCode)}
		}
		return &APIError{
			Status:  resp.StatusCode,
			Code:    errorResponse.Error.Code,
			Message: errorResponse.Error.Message,
		}
	}
	if dst == nil || len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("decode backend response: %w", err)
	}
	return nil
}
