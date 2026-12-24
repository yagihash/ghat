package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/yagihash/ghat/v2/internal/client"
)

const savedToken = "ghs_savedtoken"

// apiCall is one request the fake API received.
type apiCall struct {
	Method string
	Path   string
	Auth   string
}

// fakeAPI is a local stand-in for the GitHub API that answers every request
// with one status.
type fakeAPI struct {
	mu     sync.Mutex
	calls  []apiCall
	status int
}

func (a *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	a.calls = append(a.calls, apiCall{Method: r.Method, Path: r.URL.Path, Auth: r.Header.Get("Authorization")})
	a.mu.Unlock()

	w.WriteHeader(a.status)
	if a.status != http.StatusNoContent {
		_, _ = io.WriteString(w, `{"message": "Bad credentials"}`)
	}
}

func (a *fakeAPI) recorded() []apiCall {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]apiCall(nil), a.calls...)
}

// setup starts a fake API that answers with status, and gives the post step
// the environment the runner gives it: the state of the main step and the
// inputs of the action.
func setup(t *testing.T, status int) (*fakeAPI, *httptest.Server) {
	t.Helper()

	api := &fakeAPI{status: status}
	srv := httptest.NewTLSServer(api)
	t.Cleanup(srv.Close)

	orig := newClient
	newClient = func(baseURL, token string) *client.Client {
		c := client.New(baseURL, token)
		c.HTTPClient.Transport = srv.Client().Transport
		return c
	}
	t.Cleanup(func() { newClient = orig })

	t.Setenv("GITHUB_ACTIONS", "true")
	t.Setenv("STATE_TOKEN", savedToken)
	t.Setenv("INPUT_BASE_URL", srv.URL)

	return api, srv
}

// run calls realMain with standard output and standard error captured.
func run(t *testing.T) (stdout, stderr string, code int) {
	t.Helper()

	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	read := func(r *os.File) <-chan string {
		ch := make(chan string, 1)
		go func() {
			b, _ := io.ReadAll(r)
			ch <- string(b)
		}()
		return ch
	}
	outCh, errCh := read(outR), read(errR)

	origOut, origErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = outW, errW
	func() {
		defer func() {
			os.Stdout, os.Stderr = origOut, origErr
			outW.Close()
			errW.Close()
		}()
		code = realMain()
	}()

	return <-outCh, <-errCh, code
}

func TestRealMain_RevokesToken(t *testing.T) {
	api, _ := setup(t, http.StatusNoContent)

	stdout, stderr, code := run(t)
	if code != exitOK {
		t.Errorf("exit code = %d, want %d", code, exitOK)
	}
	if want := "::notice::Successfully deleted installation access token\n"; stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want empty", stderr)
	}

	calls := api.recorded()
	want := apiCall{Method: http.MethodDelete, Path: "/installation/token", Auth: "Bearer " + savedToken}
	if len(calls) != 1 || calls[0] != want {
		t.Errorf("API calls = %+v, want %+v", calls, want)
	}
}

// TestRealMain_NothingToRevoke covers a main step that failed before it issued
// a token. The runner runs the post step all the same, and it must not add a
// second failure to the one the main step reported.
func TestRealMain_NothingToRevoke(t *testing.T) {
	for _, state := range []string{"unset", "empty"} {
		t.Run(state, func(t *testing.T) {
			api, _ := setup(t, http.StatusNoContent)
			if state == "unset" {
				os.Unsetenv("STATE_TOKEN")
			} else {
				t.Setenv("STATE_TOKEN", "")
			}

			stdout, _, code := run(t)
			if code != exitOK {
				t.Errorf("exit code = %d, want %d", code, exitOK)
			}
			if want := "No token was issued; nothing to revoke\n"; stdout != want {
				t.Errorf("stdout = %q, want %q", stdout, want)
			}
			if calls := api.recorded(); len(calls) != 0 {
				t.Errorf("API calls = %+v, want none", calls)
			}
		})
	}
}

// TestRealMain_TokenNoLongerValid covers a token that expired during a job of
// more than an hour, or that was revoked before the post step ran.
func TestRealMain_TokenNoLongerValid(t *testing.T) {
	api, _ := setup(t, http.StatusUnauthorized)

	stdout, _, code := run(t)
	if code != exitOK {
		t.Errorf("exit code = %d, want %d", code, exitOK)
	}
	if want := "The token is no longer valid (expired or already revoked); nothing to revoke\n"; stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
	if calls := api.recorded(); len(calls) != 1 {
		t.Errorf("API calls = %+v, want one", calls)
	}
}

// TestRealMain_RevocationFails checks that a revocation that fails for another
// reason is reported as a warning and does not fail the job.
func TestRealMain_RevocationFails(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		prepare func(t *testing.T, srv *httptest.Server)
		want    string
	}{
		{
			name:   "server error",
			status: http.StatusInternalServerError,
			want:   "::warning::failed to revoke the token, it stays valid until it expires: failed to delete token: 500 Internal Server Error\n",
		},
		{
			name:   "forbidden",
			status: http.StatusForbidden,
			want:   "::warning::failed to revoke the token, it stays valid until it expires: failed to delete token: 403 Forbidden\n",
		},
		{
			name:    "API cannot be reached",
			status:  http.StatusNoContent,
			prepare: func(t *testing.T, srv *httptest.Server) { srv.Close() },
			want:    "::warning::failed to revoke the token, it stays valid until it expires: ",
		},
		{
			name:    "base URL is not usable",
			status:  http.StatusNoContent,
			prepare: func(t *testing.T, srv *httptest.Server) { t.Setenv("INPUT_BASE_URL", "http://ghes.example.com") },
			want:    "::warning::failed to revoke the token, it stays valid until it expires: invalid base_url: base URL must start with https://\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, srv := setup(t, tt.status)
			if tt.prepare != nil {
				tt.prepare(t, srv)
			}

			stdout, stderr, code := run(t)
			if code != exitOK {
				t.Errorf("exit code = %d, want %d", code, exitOK)
			}
			if !strings.HasPrefix(stdout, tt.want) || strings.Count(stdout, "\n") != 1 {
				t.Errorf("stdout = %q, want one line starting with %q", stdout, tt.want)
			}
			if strings.Contains(stdout+stderr, savedToken) {
				t.Errorf("the token is printed:\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
			}
		})
	}
}

// TestRealMain_IgnoresOtherInputs checks that the token is revoked whatever the
// other inputs are: the post step gets the same inputs as the main step, and
// only the base URL matters to it.
func TestRealMain_IgnoresOtherInputs(t *testing.T) {
	api, srv := setup(t, http.StatusNoContent)
	t.Setenv("INPUT_BASE_URL", srv.URL+"/api/v3/")
	t.Setenv("INPUT_APP_ID", "")
	t.Setenv("INPUT_KMS_KEY_ID", "")
	t.Setenv("INPUT_PERMISSION-CONTENTS", "read")
	t.Setenv("INPUT_REPOSITORY", "repo")

	stdout, _, code := run(t)
	if code != exitOK {
		t.Errorf("exit code = %d, want %d", code, exitOK)
	}
	if want := "::notice::Successfully deleted installation access token\n"; stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}

	calls := api.recorded()
	want := apiCall{Method: http.MethodDelete, Path: "/api/v3/installation/token", Auth: "Bearer " + savedToken}
	if len(calls) != 1 || calls[0] != want {
		t.Errorf("API calls = %+v, want %+v", calls, want)
	}
}
