package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type mockTransport struct {
	roundTripFunc func(req *http.Request) (*http.Response, error)
}

func (m *mockTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return m.roundTripFunc(req)
}

func newResponse(statusCode int, body string) *http.Response {
	return &http.Response{
		StatusCode: statusCode,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

func newClientWithMock(baseURL, jwt string, transport http.RoundTripper) *Client {
	c := New(baseURL, jwt)
	c.HTTPClient.Transport = transport
	return c
}

func TestNew(t *testing.T) {
	c := New("https://api.github.com", "test-jwt")

	if c.BaseURL != "https://api.github.com" {
		t.Errorf("BaseURL = %q, want %q", c.BaseURL, "https://api.github.com")
	}
	if c.token != "test-jwt" {
		t.Errorf("token = %q, want %q", c.token, "test-jwt")
	}
	if c.HTTPClient == nil {
		t.Fatal("HTTPClient is nil")
	}
	if c.HTTPClient.Timeout != 10*time.Second {
		t.Errorf("Timeout = %v, want %v", c.HTTPClient.Timeout, 10*time.Second)
	}
}

func TestGetInstallationByOwner(t *testing.T) {
	tests := []struct {
		name          string
		owner         string
		roundTripFunc func(req *http.Request) (*http.Response, error)
		wantID        int64
		wantErr       bool
		checkReq      func(t *testing.T, req *http.Request)
	}{
		{
			name:  "正常系",
			owner: "myorg",
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return newResponse(http.StatusOK, `{"id": 42}`), nil
			},
			wantID:  42,
			wantErr: false,
		},
		{
			name:  "非200応答",
			owner: "myorg",
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return newResponse(http.StatusNotFound, `{"message": "Not Found"}`), nil
			},
			wantErr: true,
		},
		{
			name:  "不正なJSON",
			owner: "myorg",
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return newResponse(http.StatusOK, `not-json`), nil
			},
			wantErr: true,
		},
		{
			name:  "トランスポートエラー",
			owner: "myorg",
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return nil, errors.New("network error")
			},
			wantErr: true,
		},
		{
			name:  "リクエストヘッダー検証",
			owner: "testowner",
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return newResponse(http.StatusOK, `{"id": 1}`), nil
			},
			wantID:  1,
			wantErr: false,
			checkReq: func(t *testing.T, req *http.Request) {
				t.Helper()
				if got := req.Header.Get("Authorization"); got != "Bearer test-jwt" {
					t.Errorf("Authorization = %q, want %q", got, "Bearer test-jwt")
				}
				if got := req.Header.Get("Accept"); got != "application/vnd.github+json" {
					t.Errorf("Accept = %q, want %q", got, "application/vnd.github+json")
				}
				if got := req.Header.Get("X-GitHub-Api-Version"); got != "2022-11-28" {
					t.Errorf("X-GitHub-Api-Version = %q, want %q", got, "2022-11-28")
				}
				if got := req.Method; got != http.MethodGet {
					t.Errorf("Method = %q, want %q", got, http.MethodGet)
				}
				wantPath := "/users/testowner/installation"
				if got := req.URL.Path; got != wantPath {
					t.Errorf("Path = %q, want %q", got, wantPath)
				}
			},
		},
		{
			name:  "empty owner",
			owner: "",
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return nil, errors.New("request must not be sent for empty owner")
			},
			wantErr: true,
		},
		{
			name:  "owner containing path traversal is escaped",
			owner: "../app/installations",
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return newResponse(http.StatusOK, `{"id": 1}`), nil
			},
			wantID:  1,
			wantErr: false,
			checkReq: func(t *testing.T, req *http.Request) {
				t.Helper()
				wantPath := "/users/..%2Fapp%2Finstallations/installation"
				if got := req.URL.EscapedPath(); got != wantPath {
					t.Errorf("EscapedPath = %q, want %q", got, wantPath)
				}
			},
		},
		{
			name:  "owner containing query characters is escaped",
			owner: "owner?per_page=1#x",
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return newResponse(http.StatusOK, `{"id": 1}`), nil
			},
			wantID:  1,
			wantErr: false,
			checkReq: func(t *testing.T, req *http.Request) {
				t.Helper()
				if got := req.URL.RawQuery; got != "" {
					t.Errorf("RawQuery = %q, want empty", got)
				}
				if got := req.URL.Fragment; got != "" {
					t.Errorf("Fragment = %q, want empty", got)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var capturedReq *http.Request
			transport := &mockTransport{
				roundTripFunc: func(req *http.Request) (*http.Response, error) {
					capturedReq = req
					return tt.roundTripFunc(req)
				},
			}
			c := newClientWithMock("https://api.github.com", "test-jwt", transport)

			got, err := c.GetInstallationByOwner(context.Background(), tt.owner)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error but got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.ID != tt.wantID {
				t.Errorf("ID = %d, want %d", got.ID, tt.wantID)
			}
			if tt.checkReq != nil {
				tt.checkReq(t, capturedReq)
			}
		})
	}
}

func TestGetInstallationAccessToken(t *testing.T) {
	tests := []struct {
		name           string
		installationID int64
		permissions    map[string]string
		repos          []string
		roundTripFunc  func(req *http.Request) (*http.Response, error)
		wantToken      string
		wantErr        bool
		checkReq       func(t *testing.T, req *http.Request)
	}{
		{
			name:           "正常系",
			installationID: 123,
			permissions:    map[string]string{"contents": "read"},
			repos:          []string{"repo1", "repo2"},
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return newResponse(http.StatusCreated, `{"token": "ghs_xxx"}`), nil
			},
			wantToken: "ghs_xxx",
			wantErr:   false,
		},
		{
			name:           "非201応答",
			installationID: 123,
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return newResponse(http.StatusUnprocessableEntity, `{"message": "Validation Failed"}`), nil
			},
			wantErr: true,
		},
		{
			name:           "不正なJSON",
			installationID: 123,
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return newResponse(http.StatusCreated, `not-json`), nil
			},
			wantErr: true,
		},
		{
			name:           "トランスポートエラー",
			installationID: 123,
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return nil, errors.New("network error")
			},
			wantErr: true,
		},
		{
			name:           "リクエスト検証",
			installationID: 456,
			permissions:    map[string]string{"issues": "write"},
			repos:          []string{"myrepo"},
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return newResponse(http.StatusCreated, `{"token": "ghs_yyy"}`), nil
			},
			wantToken: "ghs_yyy",
			wantErr:   false,
			checkReq: func(t *testing.T, req *http.Request) {
				t.Helper()
				if got := req.Method; got != http.MethodPost {
					t.Errorf("Method = %q, want %q", got, http.MethodPost)
				}
				wantPath := "/app/installations/456/access_tokens"
				if got := req.URL.Path; got != wantPath {
					t.Errorf("Path = %q, want %q", got, wantPath)
				}
				if got := req.Header.Get("Content-Type"); got != "application/json" {
					t.Errorf("Content-Type = %q, want %q", got, "application/json")
				}

				body, err := io.ReadAll(req.Body)
				if err != nil {
					t.Fatalf("failed to read body: %v", err)
				}
				var payload AccessTokenRequest
				if err := json.Unmarshal(body, &payload); err != nil {
					t.Fatalf("failed to unmarshal body: %v", err)
				}
				if len(payload.Repositories) != 1 || payload.Repositories[0] != "myrepo" {
					t.Errorf("Repositories = %v, want [myrepo]", payload.Repositories)
				}
				if payload.Permissions["issues"] != "write" {
					t.Errorf("Permissions[issues] = %q, want %q", payload.Permissions["issues"], "write")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var capturedReq *http.Request
			transport := &mockTransport{
				roundTripFunc: func(req *http.Request) (*http.Response, error) {
					capturedReq = req
					return tt.roundTripFunc(req)
				},
			}
			c := newClientWithMock("https://api.github.com", "test-jwt", transport)

			got, err := c.GetInstallationAccessToken(context.Background(), tt.installationID, tt.permissions, tt.repos)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error but got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Token != tt.wantToken {
				t.Errorf("Token = %q, want %q", got.Token, tt.wantToken)
			}
			if tt.checkReq != nil {
				tt.checkReq(t, capturedReq)
			}
		})
	}
}

func TestDeleteInstallationAccessToken(t *testing.T) {
	tests := []struct {
		name          string
		roundTripFunc func(req *http.Request) (*http.Response, error)
		wantErr       bool
		checkReq      func(t *testing.T, req *http.Request)
	}{
		{
			name: "正常系",
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return newResponse(http.StatusNoContent, ""), nil
			},
			wantErr: false,
		},
		{
			name: "非204応答",
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return newResponse(http.StatusInternalServerError, "Internal Server Error"), nil
			},
			wantErr: true,
		},
		{
			name: "トランスポートエラー",
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return nil, errors.New("network error")
			},
			wantErr: true,
		},
		{
			name: "リクエスト検証",
			roundTripFunc: func(req *http.Request) (*http.Response, error) {
				return newResponse(http.StatusNoContent, ""), nil
			},
			wantErr: false,
			checkReq: func(t *testing.T, req *http.Request) {
				t.Helper()
				if got := req.Method; got != http.MethodDelete {
					t.Errorf("Method = %q, want %q", got, http.MethodDelete)
				}
				wantPath := "/installation/token"
				if got := req.URL.Path; got != wantPath {
					t.Errorf("Path = %q, want %q", got, wantPath)
				}
				if got := req.Header.Get("Authorization"); got != "Bearer test-jwt" {
					t.Errorf("Authorization = %q, want %q", got, "Bearer test-jwt")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var capturedReq *http.Request
			transport := &mockTransport{
				roundTripFunc: func(req *http.Request) (*http.Response, error) {
					capturedReq = req
					return tt.roundTripFunc(req)
				},
			}
			c := newClientWithMock("https://api.github.com", "test-jwt", transport)

			err := c.DeleteInstallationAccessToken(context.Background())

			if tt.wantErr {
				if err == nil {
					t.Error("expected error but got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tt.checkReq != nil {
				tt.checkReq(t, capturedReq)
			}
		})
	}
}

func TestErrorBodyIsBounded(t *testing.T) {
	huge := strings.Repeat("A", maxErrorBodyBytes*4)
	c := newClientWithMock("https://api.github.com", "jwt", &mockTransport{
		roundTripFunc: func(req *http.Request) (*http.Response, error) {
			return newResponse(http.StatusInternalServerError, huge), nil
		},
	})

	_, err := c.GetInstallationByOwner(context.Background(), "owner")
	if err == nil {
		t.Fatal("expected error")
	}
	if len(err.Error()) > maxErrorBodyBytes+256 {
		t.Errorf("installation error is %d bytes, want at most about %d", len(err.Error()), maxErrorBodyBytes)
	}

	_, err = c.GetInstallationAccessToken(context.Background(), 1, nil, nil)
	if err == nil {
		t.Fatal("expected error")
	}
	if len(err.Error()) > maxErrorBodyBytes+256 {
		t.Errorf("token error is %d bytes, want at most about %d", len(err.Error()), maxErrorBodyBytes)
	}
}

func TestSuccessBodyIsBounded(t *testing.T) {
	huge := `{"token":"` + strings.Repeat("A", maxResponseBytes*2) + `"}`
	c := newClientWithMock("https://api.github.com", "jwt", &mockTransport{
		roundTripFunc: func(req *http.Request) (*http.Response, error) {
			return newResponse(http.StatusCreated, huge), nil
		},
	})

	if _, err := c.GetInstallationAccessToken(context.Background(), 1, nil, nil); err == nil {
		t.Error("expected a decode error for a response over the size limit")
	}
}

func TestRequestsCarryContext(t *testing.T) {
	type ctxKey struct{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "marker")

	var seen int
	c := newClientWithMock("https://api.github.com", "jwt", &mockTransport{
		roundTripFunc: func(req *http.Request) (*http.Response, error) {
			if req.Context().Value(ctxKey{}) == "marker" {
				seen++
			}
			return newResponse(http.StatusTeapot, ""), nil
		},
	})

	_, _ = c.GetInstallationByOwner(ctx, "owner")
	_, _ = c.GetInstallationAccessToken(ctx, 1, nil, nil)
	_ = c.DeleteInstallationAccessToken(ctx)

	if seen != 3 {
		t.Errorf("%d of 3 requests carried the caller's context", seen)
	}
}

func TestCheckBaseURL(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		wantErr bool
	}{
		{name: "github.com API", baseURL: "https://api.github.com"},
		{name: "GHES API", baseURL: "https://ghes.example.com/api/v3"},
		{name: "trailing slash", baseURL: "https://ghes.example.com/api/v3/"},
		{name: "port", baseURL: "https://ghes.example.com:8443/api/v3"},
		{name: "upper-case scheme", baseURL: "HTTPS://api.github.com"},
		{name: "IPv6 host", baseURL: "https://[::1]:8443"},

		{name: "empty", baseURL: "", wantErr: true},
		{name: "plain http", baseURL: "http://api.github.com", wantErr: true},
		{name: "no scheme", baseURL: "api.github.com", wantErr: true},
		{name: "scheme-relative", baseURL: "//api.github.com", wantErr: true},
		{name: "other scheme", baseURL: "ftp://api.github.com", wantErr: true},
		{name: "scheme only", baseURL: "https://", wantErr: true},
		{name: "no host", baseURL: "https:///api/v3", wantErr: true},
		{name: "port only", baseURL: "https://:443", wantErr: true},
		{name: "opaque", baseURL: "https:api.github.com", wantErr: true},
		{name: "credentials", baseURL: "https://user:hunter2@ghes.example.com", wantErr: true},
		{name: "user only", baseURL: "https://api.github.com@evil.example", wantErr: true},
		{name: "query", baseURL: "https://ghes.example.com/api/v3?x=1", wantErr: true},
		{name: "empty query", baseURL: "https://ghes.example.com/api/v3?", wantErr: true},
		{name: "fragment", baseURL: "https://ghes.example.com/#/api/v3", wantErr: true},
		{name: "empty fragment", baseURL: "https://ghes.example.com#", wantErr: true},
		{name: "leading space", baseURL: " https://api.github.com", wantErr: true},
		{name: "trailing line break", baseURL: "https://api.github.com\n", wantErr: true},
		{name: "unparsable with credentials", baseURL: "https://user:hunter2%ZZ@ghes.example.com", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckBaseURL(tt.baseURL)
			if (err != nil) != tt.wantErr {
				t.Fatalf("CheckBaseURL(%q) error = %v, wantErr %v", tt.baseURL, err, tt.wantErr)
			}
			// The URL may hold credentials, and the error ends up in the job log.
			if err != nil && strings.Contains(err.Error(), "hunter2") {
				t.Errorf("the error quotes the URL: %v", err)
			}
		})
	}
}

// TestRequestURL checks how the base URL and the path of a call are joined.
func TestRequestURL(t *testing.T) {
	tests := []struct {
		baseURL string
		want    string
	}{
		{"https://api.github.com", "https://api.github.com/users/owner/installation"},
		{"https://api.github.com/", "https://api.github.com/users/owner/installation"},
		{"https://ghes.example.com/api/v3", "https://ghes.example.com/api/v3/users/owner/installation"},
		{"https://ghes.example.com/api/v3/", "https://ghes.example.com/api/v3/users/owner/installation"},
		{"https://ghes.example.com/api/v3//", "https://ghes.example.com/api/v3/users/owner/installation"},
	}

	for _, tt := range tests {
		t.Run(tt.baseURL, func(t *testing.T) {
			var got string
			c := newClientWithMock(tt.baseURL, "jwt", &mockTransport{
				roundTripFunc: func(req *http.Request) (*http.Response, error) {
					got = req.URL.String()
					return newResponse(http.StatusOK, `{"id": 1}`), nil
				},
			})

			if _, err := c.GetInstallationByOwner(context.Background(), "owner"); err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("request URL = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestNoRequestToUncheckedBaseURL checks that the client itself refuses a base
// URL that CheckBaseURL rejects, whatever its caller checked.
func TestNoRequestToUncheckedBaseURL(t *testing.T) {
	for _, baseURL := range []string{"http://api.github.com", "https://user:pass@ghes.example.com", "api.github.com", ""} {
		t.Run(baseURL, func(t *testing.T) {
			c := newClientWithMock(baseURL, "jwt", &mockTransport{
				roundTripFunc: func(req *http.Request) (*http.Response, error) {
					t.Errorf("a request was sent to %s", req.URL.Redacted())
					return newResponse(http.StatusTeapot, ""), nil
				},
			})

			if _, err := c.GetInstallationByOwner(context.Background(), "owner"); err == nil {
				t.Error("GetInstallationByOwner: expected an error")
			}
			if _, err := c.GetInstallationAccessToken(context.Background(), 1, nil, nil); err == nil {
				t.Error("GetInstallationAccessToken: expected an error")
			}
			if err := c.DeleteInstallationAccessToken(context.Background()); err == nil {
				t.Error("DeleteInstallationAccessToken: expected an error")
			}
		})
	}
}

// TestRedirectIsNotFollowed runs the client against real servers. The API
// server answers every call with a redirect; the target must never see a
// request, since net/http would send it the Authorization header as well
// (same host, even over plain http).
func TestRedirectIsNotFollowed(t *testing.T) {
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		for _, target := range []string{"plain http on the same host", "https on the same host"} {
			t.Run(http.StatusText(status)+" to "+target, func(t *testing.T) {
				var followed atomic.Int32
				var leaked atomic.Value
				record := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					followed.Add(1)
					leaked.Store(r.Header.Get("Authorization"))
					w.WriteHeader(http.StatusNoContent)
				})

				plain := httptest.NewServer(record)
				defer plain.Close()

				var location string
				api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if strings.HasPrefix(r.URL.Path, "/elsewhere") {
						record(w, r)
						return
					}
					http.Redirect(w, r, location, status)
				}))
				defer api.Close()

				if target == "plain http on the same host" {
					location = plain.URL + "/elsewhere"
				} else {
					location = api.URL + "/elsewhere"
				}

				c := New(api.URL, "secret-token")
				c.HTTPClient.Transport = api.Client().Transport

				_, err := c.GetInstallationByOwner(context.Background(), "owner")
				assertRedirectError(t, "GetInstallationByOwner", err, status)
				_, err = c.GetInstallationAccessToken(context.Background(), 1, nil, nil)
				assertRedirectError(t, "GetInstallationAccessToken", err, status)
				err = c.DeleteInstallationAccessToken(context.Background())
				assertRedirectError(t, "DeleteInstallationAccessToken", err, status)

				if n := followed.Load(); n != 0 {
					t.Errorf("%d requests followed the redirect, with Authorization %q", n, leaked.Load())
				}
			})
		}
	}
}

func assertRedirectError(t *testing.T, call string, err error, status int) {
	t.Helper()
	var statusErr *StatusError
	if !errors.As(err, &statusErr) {
		t.Errorf("%s error = %v, want a *StatusError", call, err)
		return
	}
	if statusErr.StatusCode != status {
		t.Errorf("%s status = %d, want %d", call, statusErr.StatusCode, status)
	}
	if !strings.Contains(err.Error(), "redirects are not followed") {
		t.Errorf("%s error does not say that the redirect was not followed: %v", call, err)
	}
}

// TestStatusError checks that a caller can tell the status of a failed call,
// which the post step needs for a token that is no longer valid.
func TestStatusError(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"message": "Bad credentials"}`)
	}))
	defer srv.Close()

	c := New(srv.URL, "expired-token")
	c.HTTPClient.Transport = srv.Client().Transport

	err := c.DeleteInstallationAccessToken(context.Background())
	var statusErr *StatusError
	if !errors.As(err, &statusErr) {
		t.Fatalf("error = %v, want a *StatusError", err)
	}
	if statusErr.StatusCode != http.StatusUnauthorized {
		t.Errorf("StatusCode = %d, want %d", statusErr.StatusCode, http.StatusUnauthorized)
	}
	if want := "failed to delete token: 401 Unauthorized"; err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}

	_, err = c.GetInstallationByOwner(context.Background(), "owner")
	if !errors.As(err, &statusErr) {
		t.Fatalf("error = %v, want a *StatusError", err)
	}
	if want := `failed to get installation: 401 Unauthorized, body: {"message": "Bad credentials"}`; err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}
