package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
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

func New(baseURL, jwt string) *Client {
	return &Client{
		BaseURL: baseURL,
		token:   jwt,
		HTTPClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

func (c *Client) newRequest(ctx context.Context, method, path string, body any) (*http.Request, error) {
	url := fmt.Sprintf("%s/%s", c.BaseURL, path)

	var bodyReader io.Reader
	if body != nil {
		jsonBytes, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewBuffer(jsonBytes)
	}

	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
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
		body, err := readErrorBody(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("failed to get installation: %s (failed to read body: %w)", resp.Status, err)
		}
		return nil, fmt.Errorf("failed to get installation: %s, body: %s", resp.Status, body)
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
		body, err := readErrorBody(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("failed to get token: %s (failed to read body: %w)", resp.Status, err)
		}
		return nil, fmt.Errorf("failed to get token: %s, body: %s", resp.Status, body)
	}

	var tokenResp AccessTokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&tokenResp); err != nil {
		return nil, err
	}

	return &tokenResp, nil
}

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
		return fmt.Errorf("failed to delete token: %s", resp.Status)
	}

	return nil
}

func readErrorBody(r io.Reader) (string, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxErrorBodyBytes))
	if err != nil {
		return "", err
	}
	return string(body), nil
}
