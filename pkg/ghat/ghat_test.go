package ghat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// mockSigner satisfies signerIface for tests without requiring real KMS.
type mockSigner struct {
	signFn func(ctx context.Context, data []byte) ([]byte, error)
}

func (m *mockSigner) Sign(ctx context.Context, data []byte) ([]byte, error) {
	return m.signFn(ctx, data)
}

// fakeSig is a minimal signature that produces a valid base64url encoding.
var fakeSig = []byte("fakesig")

func successfulSigner() *mockSigner {
	return &mockSigner{signFn: func(ctx context.Context, data []byte) ([]byte, error) {
		return fakeSig, nil
	}}
}

func failingSigner(errMsg string) *mockSigner {
	return &mockSigner{signFn: func(ctx context.Context, data []byte) ([]byte, error) {
		return nil, errors.New(errMsg)
	}}
}

// newResponse builds an *http.Response suitable for use in httptest handlers.
func jsonResponse(w http.ResponseWriter, statusCode int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	_, _ = io.WriteString(w, body)
}

func TestNew_DefaultBaseURL(t *testing.T) {
	s := &mockSigner{signFn: func(ctx context.Context, data []byte) ([]byte, error) { return fakeSig, nil }}
	app := newApp("123", s, "")
	if app.baseURL != "https://api.github.com" {
		t.Errorf("baseURL = %q, want %q", app.baseURL, "https://api.github.com")
	}
}

func TestNew_CustomBaseURL(t *testing.T) {
	s := &mockSigner{signFn: func(ctx context.Context, data []byte) ([]byte, error) { return fakeSig, nil }}
	app := newApp("123", s, "https://github.example.com/api/v3")
	if app.baseURL != "https://github.example.com/api/v3" {
		t.Errorf("baseURL = %q, want %q", app.baseURL, "https://github.example.com/api/v3")
	}
}

func TestApp_CreateGitHubAppToken(t *testing.T) {
	tests := []struct {
		name        string
		signer      *mockSigner
		handler     http.HandlerFunc
		owner       string
		permissions map[string]string
		repos       []string
		wantToken   string
		wantErr     bool
	}{
		{
			name:   "happy path returns token",
			signer: successfulSigner(),
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.Contains(r.URL.Path, "/installation") && r.Method == http.MethodGet:
					jsonResponse(w, http.StatusOK, `{"id": 42}`)
				case strings.Contains(r.URL.Path, "/access_tokens") && r.Method == http.MethodPost:
					jsonResponse(w, http.StatusCreated, `{"token": "ghs_testtoken"}`)
				default:
					http.Error(w, "unexpected path: "+r.URL.Path, http.StatusNotFound)
				}
			}),
			owner:     "myorg",
			wantToken: "ghs_testtoken",
			wantErr:   false,
		},
		{
			name:    "KMS sign error",
			signer:  failingSigner("sign failed"),
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}),
			owner:   "myorg",
			wantErr: true,
		},
		{
			name:   "installation not found",
			signer: successfulSigner(),
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				jsonResponse(w, http.StatusNotFound, `{"message": "Not Found"}`)
			}),
			owner:   "myorg",
			wantErr: true,
		},
		{
			name:   "access token creation fails",
			signer: successfulSigner(),
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.Contains(r.URL.Path, "/installation") && r.Method == http.MethodGet:
					jsonResponse(w, http.StatusOK, `{"id": 99}`)
				case strings.Contains(r.URL.Path, "/access_tokens") && r.Method == http.MethodPost:
					jsonResponse(w, http.StatusUnprocessableEntity, `{"message": "Validation Failed"}`)
				}
			}),
			owner:   "myorg",
			wantErr: true,
		},
		{
			name:   "permissions and repos are forwarded",
			signer: successfulSigner(),
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.Contains(r.URL.Path, "/installation") && r.Method == http.MethodGet:
					jsonResponse(w, http.StatusOK, `{"id": 7}`)
				case strings.Contains(r.URL.Path, "/access_tokens") && r.Method == http.MethodPost:
					body, _ := io.ReadAll(r.Body)
					var req struct {
						Repositories []string          `json:"repositories"`
						Permissions  map[string]string `json:"permissions"`
					}
					if err := json.Unmarshal(body, &req); err != nil {
						http.Error(w, "bad body", http.StatusBadRequest)
						return
					}
					if len(req.Repositories) != 1 || req.Repositories[0] != "myrepo" {
						http.Error(w, fmt.Sprintf("unexpected repos: %v", req.Repositories), http.StatusBadRequest)
						return
					}
					if req.Permissions["contents"] != "read" {
						http.Error(w, fmt.Sprintf("unexpected perms: %v", req.Permissions), http.StatusBadRequest)
						return
					}
					jsonResponse(w, http.StatusCreated, `{"token": "ghs_scoped"}`)
				}
			}),
			owner:       "myorg",
			permissions: map[string]string{"contents": "read"},
			repos:       []string{"myrepo"},
			wantToken:   "ghs_scoped",
			wantErr:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(tt.handler)
			defer srv.Close()

			app := newApp("12345", tt.signer, srv.URL)
			app.httpClient = srv.Client()
			got, err := app.CreateGitHubAppToken(context.Background(), tt.owner, tt.permissions, tt.repos)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error but got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.wantToken {
				t.Errorf("token = %q, want %q", got, tt.wantToken)
			}
		})
	}
}

func TestApp_RevokeGitHubAppToken(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		token   string
		wantErr bool
	}{
		{
			name: "happy path",
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodDelete {
					http.Error(w, "expected DELETE", http.StatusMethodNotAllowed)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}),
			token:   "ghs_sometoken",
			wantErr: false,
		},
		{
			name: "server error",
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			}),
			token:   "ghs_sometoken",
			wantErr: true,
		},
		{
			name: "authorization header contains token",
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Authorization"); got != "Bearer ghs_checktoken" {
					http.Error(w, "wrong auth: "+got, http.StatusUnauthorized)
					return
				}
				w.WriteHeader(http.StatusNoContent)
			}),
			token:   "ghs_checktoken",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(tt.handler)
			defer srv.Close()

			// RevokeGitHubAppToken only needs baseURL and token; signer is irrelevant.
			app := newApp("12345", successfulSigner(), srv.URL)
			app.httpClient = srv.Client()
			err := app.RevokeGitHubAppToken(context.Background(), tt.token)

			if tt.wantErr {
				if err == nil {
					t.Error("expected error but got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// TestApp_RejectsUnsafeBaseURL checks that nothing is signed and nothing is
// sent for a base URL that is plaintext, or that does not plainly name where
// the requests go.
func TestApp_RejectsUnsafeBaseURL(t *testing.T) {
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
	}))
	defer srv.Close()

	tests := []struct {
		name    string
		baseURL string
	}{
		{name: "plain http", baseURL: srv.URL},
		{name: "no scheme", baseURL: strings.TrimPrefix(srv.URL, "http://")},
		{name: "credentials", baseURL: "https://user:hunter2@" + strings.TrimPrefix(srv.URL, "http://")},
		{name: "query", baseURL: "https://" + strings.TrimPrefix(srv.URL, "http://") + "?x=1"},
		{name: "no host", baseURL: "https://"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requests = 0
			signed := false
			signer := &mockSigner{signFn: func(ctx context.Context, data []byte) ([]byte, error) {
				signed = true
				return fakeSig, nil
			}}
			app := newApp("12345", signer, tt.baseURL)

			_, err := app.CreateGitHubAppToken(context.Background(), "owner", nil, nil)
			if err == nil {
				t.Error("CreateGitHubAppToken: expected an error")
			} else if strings.Contains(err.Error(), "hunter2") {
				t.Errorf("CreateGitHubAppToken: the error quotes the URL: %v", err)
			}
			if err := app.RevokeGitHubAppToken(context.Background(), "ghs_token"); err == nil {
				t.Error("RevokeGitHubAppToken: expected an error")
			}
			if signed {
				t.Error("JWT was signed although the base URL was rejected")
			}
			if requests != 0 {
				t.Errorf("%d requests were sent to the plaintext server", requests)
			}
		})
	}
}

// TestApp_BaseURLWithTrailingSlash checks that a base URL written with a
// trailing slash, as GitHub Enterprise Server URLs often are, reaches the same
// paths.
func TestApp_BaseURLWithTrailingSlash(t *testing.T) {
	var paths []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		switch r.Method {
		case http.MethodGet:
			jsonResponse(w, http.StatusOK, `{"id": 42}`)
		case http.MethodPost:
			jsonResponse(w, http.StatusCreated, `{"token": "ghs_testtoken"}`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()

	app := newApp("12345", successfulSigner(), srv.URL+"/api/v3/")
	app.httpClient = srv.Client()

	token, err := app.CreateGitHubAppToken(context.Background(), "myorg", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.RevokeGitHubAppToken(context.Background(), token); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"GET /api/v3/users/myorg/installation",
		"POST /api/v3/app/installations/42/access_tokens",
		"DELETE /api/v3/installation/token",
	}
	if strings.Join(paths, "\n") != strings.Join(want, "\n") {
		t.Errorf("requests = %q, want %q", paths, want)
	}
}

func TestApp_ContextCancellation(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("request reached the server although the context was cancelled")
	}))
	defer srv.Close()

	app := newApp("12345", successfulSigner(), srv.URL)
	app.httpClient = srv.Client()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := app.CreateGitHubAppToken(ctx, "owner", nil, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("CreateGitHubAppToken error = %v, want context.Canceled", err)
	}
	if err := app.RevokeGitHubAppToken(ctx, "ghs_token"); !errors.Is(err, context.Canceled) {
		t.Errorf("RevokeGitHubAppToken error = %v, want context.Canceled", err)
	}
}
