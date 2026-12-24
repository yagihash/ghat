package client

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
	"time"
)

const (
	// DefaultBaseURL is the API of github.com.
	DefaultBaseURL = "https://api.github.com"

	// maxResponseBytes bounds a successful JSON response. The real ones are a
	// few KiB; the limit only matters if BaseURL points at something else.
	maxResponseBytes = 1 << 20
	// maxErrorBodyBytes bounds how much of an error response is read and
	// copied into the returned error (and from there into the job log).
	maxErrorBodyBytes = 64 << 10
)

type Client struct {
	BaseURL    string
	HTTPClient *http.Client
	token      string
}

type InstallationResponse struct {
	ID int64 `json:"id"`
}

type AccessTokenRequest struct {
	Repositories []string          `json:"repositories,omitempty"`
	Permissions  map[string]string `json:"permissions,omitempty"`
}

type AccessTokenResponse struct {
	Token string `json:"token"`
}

// StatusError is the error of a call that the API answered with a status
// other than the one the call expects.
type StatusError struct {
	// Op says what was attempted, e.g. "failed to get installation".
	Op         string
	StatusCode int
	// Status is the status line, e.g. "401 Unauthorized".
	Status string

	detail string
	err    error
}

func (e *StatusError) Error() string {
	return e.Op + ": " + e.Status + e.detail
}

// Unwrap returns the error that kept the response body from being read, if
// there was one.
func (e *StatusError) Unwrap() error {
	return e.err
}

func New(baseURL, jwt string) *Client {
	return &Client{
		BaseURL: baseURL,
		token:   jwt,
		HTTPClient: &http.Client{
			Timeout: 10 * time.Second,
			// A redirect is never followed. net/http sends the Authorization
			// header again when the target is the same host or one of its
			// subdomains, even if the target is plain http, so a redirect
			// could move the App JWT or the token off the configured origin.
			// The API does not redirect these calls; a 3xx answer is returned
			// to the caller as an unexpected status.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// CheckBaseURL reports why baseURL cannot be the API base URL, or nil.
//
// Every request carries the App JWT or the installation token in its
// Authorization header, so the URL has to be https, and it has to say plainly
// where the requests go: no credentials, no query, no fragment.
//
// The error never quotes the URL, which may hold credentials.
func CheckBaseURL(baseURL string) error {
	u, err := url.Parse(baseURL)
	if err != nil {
		return errors.New("base URL is not a valid URL")
	}

	switch {
	case u.Scheme != "https":
		return errors.New("base URL must start with https://")
	case u.Hostname() == "":
		return errors.New("base URL has no host")
	case u.User != nil:
		return errors.New("base URL must not contain credentials")
	case strings.ContainsAny(baseURL, "?#"):
		return errors.New("base URL must not contain a query or a fragment")
	}

	return nil
}

func (c *Client) newRequest(ctx context.Context, method, path string, body any) (*http.Request, error) {
	// The callers check the URL where it is configured. It is checked here
	// again so that no path to this function can send the token in plaintext.
	if err := CheckBaseURL(c.BaseURL); err != nil {
		return nil, err
	}
	// A base URL may end with a slash (https://ghes.example.com/api/v3/).
	endpoint := strings.TrimRight(c.BaseURL, "/") + "/" + path

	var bodyReader io.Reader
	if body != nil {
		jsonBytes, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewBuffer(jsonBytes)
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, bodyReader)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", fmt.Sprintf("Bearer %s", c.token))
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	return req, nil
}

func (c *Client) GetInstallationByOwner(ctx context.Context, owner string) (*InstallationResponse, error) {
	if owner == "" {
		return nil, fmt.Errorf("owner is empty")
	}
	// PathEscape prevents path traversal / query injection when owner comes
	// from untrusted callers of the public pkg/ghat API.
	path := fmt.Sprintf("users/%s/installation", url.PathEscape(owner))
	req, err := c.newRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, unexpectedStatus("failed to get installation", resp, true)
	}

	var installation InstallationResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&installation); err != nil {
		return nil, err
	}

	return &installation, nil
}

func (c *Client) GetInstallationAccessToken(ctx context.Context, installationID int64, permissions map[string]string, repos []string) (*AccessTokenResponse, error) {
	path := fmt.Sprintf("app/installations/%d/access_tokens", installationID)

	payload := AccessTokenRequest{
		Repositories: repos,
		Permissions:  permissions,
	}

	req, err := c.newRequest(ctx, http.MethodPost, path, payload)
	if err != nil {
		return nil, err
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		return nil, unexpectedStatus("failed to get token", resp, true)
	}

	var tokenResp AccessTokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&tokenResp); err != nil {
		return nil, err
	}

	return &tokenResp, nil
}

// DeleteInstallationAccessToken revokes the token the client was created
// with. For a token that is no longer valid (expired, or revoked before) the
// API answers 401, which is returned as a *StatusError like any other status.
func (c *Client) DeleteInstallationAccessToken(ctx context.Context) error {
	path := "installation/token"

	req, err := c.newRequest(ctx, http.MethodDelete, path, nil)
	if err != nil {
		return err
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent {
		return unexpectedStatus("failed to delete token", resp, false)
	}

	return nil
}

// unexpectedStatus builds the error for a response whose status is not the
// one the call expects. withBody copies the response body, up to
// maxErrorBodyBytes, into the message.
func unexpectedStatus(op string, resp *http.Response, withBody bool) error {
	e := &StatusError{Op: op, StatusCode: resp.StatusCode, Status: resp.Status}

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		e.detail = " (redirects are not followed)"
	}

	if withBody {
		body, err := readErrorBody(resp.Body)
		if err != nil {
			e.detail += fmt.Sprintf(" (failed to read body: %s)", err)
			e.err = err
		} else {
			e.detail += ", body: " + body
		}
	}

	return e
}

func readErrorBody(r io.Reader) (string, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxErrorBodyBytes))
	if err != nil {
		return "", err
	}
	return string(body), nil
}
