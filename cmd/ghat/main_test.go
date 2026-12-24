package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/yagihash/ghat/v2/internal/actions"
	"github.com/yagihash/ghat/v2/internal/client"
	"github.com/yagihash/ghat/v2/internal/input"
)

const issuedToken = "ghs_issuedtoken"

// fakeSigner stands in for the KMS signer.
type fakeSigner struct {
	version      string
	autoDetected bool
	detectionErr error
	signErr      error
	closed       bool
}

func (s *fakeSigner) Sign(ctx context.Context, data []byte) ([]byte, error) {
	if s.signErr != nil {
		return nil, s.signErr
	}
	return []byte("signature"), nil
}

func (s *fakeSigner) Close() error {
	s.closed = true
	return nil
}

func (s *fakeSigner) KeyVersionInfo() (string, bool) { return s.version, s.autoDetected }

func (s *fakeSigner) KeyVersionDetectionErr() error { return s.detectionErr }

// apiCall is one request the fake API received.
type apiCall struct {
	Method string
	Path   string
	Auth   string
	Body   string
}

// fakeAPI is a local stand-in for the GitHub API. It answers like the real one
// for an installation of "owner" unless a field says otherwise.
type fakeAPI struct {
	mu    sync.Mutex
	calls []apiCall

	installationStatus int // 0: 200
	tokenStatus        int // 0: 201
	deleteStatus       int // 0: 204
}

func (a *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	a.mu.Lock()
	a.calls = append(a.calls, apiCall{Method: r.Method, Path: r.URL.Path, Auth: r.Header.Get("Authorization"), Body: string(body)})
	a.mu.Unlock()

	status := func(configured, standard int) int {
		if configured != 0 {
			return configured
		}
		return standard
	}

	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/users/owner/installation":
		w.WriteHeader(status(a.installationStatus, http.StatusOK))
		_, _ = io.WriteString(w, `{"id": 42}`)
	case r.Method == http.MethodPost && r.URL.Path == "/app/installations/42/access_tokens":
		w.WriteHeader(status(a.tokenStatus, http.StatusCreated))
		_, _ = io.WriteString(w, `{"token": "`+issuedToken+`"}`)
	case r.Method == http.MethodDelete && r.URL.Path == "/installation/token":
		w.WriteHeader(status(a.deleteStatus, http.StatusNoContent))
	default:
		http.Error(w, "unexpected request: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
	}
}

func (a *fakeAPI) recorded() []apiCall {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]apiCall(nil), a.calls...)
}

// env is what a test starts from: a fake API and signer in place of the real
// ones, the required inputs set, and the runner's files in a temporary
// directory.
type env struct {
	api         *fakeAPI
	signer      *fakeSigner
	signerErr   error
	signerCalls int
	signerArgs  *input.Config
	outputPath  string
	statePath   string
}

func setup(t *testing.T, githubActions string) *env {
	t.Helper()

	e := &env{api: &fakeAPI{}, signer: &fakeSigner{version: "1"}}

	srv := httptest.NewTLSServer(e.api)
	t.Cleanup(srv.Close)

	origClient, origSigner := newClient, newSigner
	newClient = func(baseURL, token string) *client.Client {
		c := client.New(baseURL, token)
		c.HTTPClient.Transport = srv.Client().Transport
		return c
	}
	newSigner = func(ctx context.Context, args *input.Config) (keySigner, error) {
		e.signerCalls++
		e.signerArgs = args
		if e.signerErr != nil {
			return nil, e.signerErr
		}
		return e.signer, nil
	}
	t.Cleanup(func() {
		newClient, newSigner = origClient, origSigner
		actions.LogToStderr(false)
	})

	dir := t.TempDir()
	e.outputPath = filepath.Join(dir, "output")
	e.statePath = filepath.Join(dir, "state")

	// The runner's files are always pointed at the temporary directory: when
	// these tests run in CI, the variables name the real files of the step.
	t.Setenv("GITHUB_ACTIONS", githubActions)
	t.Setenv("GITHUB_OUTPUT", e.outputPath)
	t.Setenv("GITHUB_STATE", e.statePath)
	t.Setenv("GITHUB_REPOSITORY_OWNER", "runner-owner")

	t.Setenv("INPUT_APP_ID", "12345")
	t.Setenv("INPUT_OWNER", "owner")
	t.Setenv("INPUT_BASE_URL", srv.URL)
	t.Setenv("INPUT_KMS_PROJECT_ID", "project-id")
	t.Setenv("INPUT_KMS_KEYRING_ID", "keyring-id")
	t.Setenv("INPUT_KMS_KEY_ID", "key-id")
	t.Setenv("INPUT_KMS_KEY_VERSION", "")
	t.Setenv("INPUT_KMS_LOCATION", "us-central1")
	t.Setenv("INPUT_REPOSITORIES", "")

	return e
}

// run calls realMain with standard output and standard error captured.
func run(t *testing.T, argv ...string) (stdout, stderr string, code int) {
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
		code = realMain(argv)
	}()

	return <-outCh, <-errCh, code
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// withoutMask returns log with the ::add-mask:: line of the token removed,
// which is the only place where the token may appear.
func withoutMask(log string) string {
	return strings.Replace(log, "::add-mask::"+issuedToken+"\n", "", 1)
}

func TestRealMain_Action(t *testing.T) {
	e := setup(t, "true")
	t.Setenv("INPUT_REPOSITORIES", "repo1\nrepo2")
	t.Setenv("INPUT_PERMISSION_CONTENTS", "read")
	t.Setenv("INPUT_PERMISSION_PULL_REQUESTS", "write")

	stdout, stderr, code := run(t)
	if code != exitOK {
		t.Fatalf("exit code = %d, stdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}

	if got, want := readFile(t, e.outputPath), "token="+issuedToken+"\n"; got != want {
		t.Errorf("GITHUB_OUTPUT = %q, want %q", got, want)
	}
	if got, want := readFile(t, e.statePath), "TOKEN="+issuedToken+"\n"; got != want {
		t.Errorf("GITHUB_STATE = %q, want %q", got, want)
	}

	// The token is masked before anything else mentions it, and is not
	// printed anywhere else.
	if !strings.Contains(stdout, "::add-mask::"+issuedToken+"\n") {
		t.Errorf("stdout has no ::add-mask:: for the token:\n%s", stdout)
	}
	if strings.Contains(withoutMask(stdout), issuedToken) {
		t.Errorf("stdout shows the token outside ::add-mask:::\n%s", stdout)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want empty", stderr)
	}
	for _, want := range []string{
		"::group::Token scope: 2 repositories\nrepo1\nrepo2\n::endgroup::\n",
		"::group::Token scope: 2 permissions\n",
		"contents:read\n",
		"pull_requests:write\n",
		"::notice::Token hash: ",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}

	calls := e.api.recorded()
	if len(calls) != 2 {
		t.Fatalf("API calls = %+v, want the installation lookup and the token request", calls)
	}
	for _, call := range calls {
		assertAppJWT(t, call.Auth, "12345")
	}
	var payload struct {
		Repositories []string          `json:"repositories"`
		Permissions  map[string]string `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(calls[1].Body), &payload); err != nil {
		t.Fatalf("token request body %q: %v", calls[1].Body, err)
	}
	if diff := cmp.Diff([]string{"repo1", "repo2"}, payload.Repositories); diff != "" {
		t.Errorf("requested repositories (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(map[string]string{"contents": "read", "pull_requests": "write"}, payload.Permissions); diff != "" {
		t.Errorf("requested permissions (-want +got):\n%s", diff)
	}

	if e.signerArgs == nil || e.signerArgs.KMSKeyID != "key-id" || e.signerArgs.KMSProjectID != "project-id" {
		t.Errorf("the signer was created with %+v", e.signerArgs)
	}
	if !e.signer.closed {
		t.Error("the signer was not closed")
	}
}

// assertAppJWT checks that auth carries a JWT issued for the App.
func assertAppJWT(t *testing.T, auth, appID string) {
	t.Helper()
	token, ok := strings.CutPrefix(auth, "Bearer ")
	parts := strings.Split(token, ".")
	if !ok || len(parts) != 3 {
		t.Errorf("Authorization = %q, want a bearer JWT", auth)
		return
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Errorf("JWT payload: %v", err)
		return
	}
	var claims struct {
		Iss string `json:"iss"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Iss != appID {
		t.Errorf("JWT claims = %s (%v), want iss %q", payload, err, appID)
	}
}

func TestRealMain_ActionWithoutScope(t *testing.T) {
	e := setup(t, "true")

	stdout, _, code := run(t)
	if code != exitOK {
		t.Fatalf("exit code = %d, stdout:\n%s", code, stdout)
	}
	for _, want := range []string{
		"::notice::Token will be scoped to all repositories accessible by the GitHub App installation\n",
		"::notice::Token will be granted all permissions of the GitHub App installation\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, stdout)
		}
	}
	if calls := e.api.recorded(); len(calls) != 2 || calls[1].Body != "{}" {
		t.Errorf("API calls = %+v, want a token request with an empty body", calls)
	}
}

// TestRealMain_CLI covers the command outside GitHub Actions: the token is all
// that is printed to standard output, and the files of the runner are left
// alone even if their variables are set.
func TestRealMain_CLI(t *testing.T) {
	for _, githubActions := range []string{"", "false"} {
		t.Run("GITHUB_ACTIONS="+githubActions, func(t *testing.T) {
			e := setup(t, githubActions)
			t.Setenv("INPUT_PERMISSION_CONTENTS", "read")

			stdout, stderr, code := run(t)
			if code != exitOK {
				t.Fatalf("exit code = %d, stderr:\n%s", code, stderr)
			}
			if stdout != issuedToken {
				t.Errorf("stdout = %q, want the token and nothing else", stdout)
			}
			if strings.Contains(stderr, issuedToken) {
				t.Errorf("stderr shows the token:\n%s", stderr)
			}
			if !strings.Contains(stderr, "Token scope: 1 permissions") {
				t.Errorf("stderr lacks the log:\n%s", stderr)
			}
			if got := readFile(t, e.outputPath) + readFile(t, e.statePath); got != "" {
				t.Errorf("the runner's files were written: %q", got)
			}
		})
	}
}

// TestRealMain_StdoutFlag covers the command in a `run` step of a workflow,
// where GITHUB_ACTIONS is true as it is for the action: only -stdout makes it
// print the token, and then standard output carries nothing else.
func TestRealMain_StdoutFlag(t *testing.T) {
	for _, flagName := range []string{"-stdout", "--stdout"} {
		t.Run(flagName, func(t *testing.T) {
			e := setup(t, "true")

			stdout, stderr, code := run(t, flagName)
			if code != exitOK {
				t.Fatalf("exit code = %d, stderr:\n%s", code, stderr)
			}
			if stdout != issuedToken {
				t.Errorf("stdout = %q, want the token and nothing else", stdout)
			}
			if strings.Contains(stderr, issuedToken) {
				t.Errorf("stderr shows the token:\n%s", stderr)
			}
			if !strings.Contains(stderr, "::notice::Token will be granted all permissions") {
				t.Errorf("stderr lacks the log:\n%s", stderr)
			}
			if got := readFile(t, e.outputPath) + readFile(t, e.statePath); got != "" {
				t.Errorf("the runner's files were written: %q", got)
			}
		})
	}
}

// TestRealMain_NoTokenOnStdoutByDefault is the other half: without -stdout the
// command inside GitHub Actions never prints the token as output. The action
// is this binary, and its standard output is the job log.
func TestRealMain_NoTokenOnStdoutByDefault(t *testing.T) {
	setup(t, "true")

	stdout, stderr, code := run(t)
	if code != exitOK {
		t.Fatalf("exit code = %d, stdout:\n%s", code, stdout)
	}
	if strings.Contains(withoutMask(stdout), issuedToken) || strings.Contains(stderr, issuedToken) {
		t.Errorf("the token is printed outside ::add-mask:::\nstdout:\n%s\nstderr:\n%s", stdout, stderr)
	}
}

func TestRealMain_UnknownInput(t *testing.T) {
	e := setup(t, "true")
	t.Setenv("INPUT_PERMISSION-CONTENTS", "read")

	stdout, _, code := run(t)
	if code != exitErr {
		t.Errorf("exit code = %d, want %d", code, exitErr)
	}
	want := "::error::failed to load inputs: unknown input(s): permission-contents (did you mean permission_contents?)\n"
	if stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
	if e.signerCalls != 0 || len(e.api.recorded()) != 0 {
		t.Errorf("the run went on: %d signer(s) created, API calls %+v", e.signerCalls, e.api.recorded())
	}
	if got := readFile(t, e.outputPath) + readFile(t, e.statePath); got != "" {
		t.Errorf("the runner's files were written: %q", got)
	}
}

func TestRealMain_MissingRequiredInput(t *testing.T) {
	e := setup(t, "true")
	t.Setenv("INPUT_APP_ID", "")

	stdout, _, code := run(t)
	if code != exitErr {
		t.Errorf("exit code = %d, want %d", code, exitErr)
	}
	if want := "::error::failed to load inputs: required input(s) not set: app_id\n"; stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
	if e.signerCalls != 0 || len(e.api.recorded()) != 0 {
		t.Errorf("the run went on: %d signer(s) created, API calls %+v", e.signerCalls, e.api.recorded())
	}
}

// TestRealMain_RevokesTokenItCannotHandOver checks that a token which cannot
// be saved for the post step, or given to the workflow, is revoked at once.
func TestRealMain_RevokesTokenItCannotHandOver(t *testing.T) {
	tests := []struct {
		name       string
		unsetFile  string
		wantOutput string
		wantState  string
	}{
		{name: "state cannot be saved", unsetFile: "GITHUB_STATE"},
		{name: "output cannot be set", unsetFile: "GITHUB_OUTPUT", wantState: "TOKEN=" + issuedToken + "\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := setup(t, "true")
			t.Setenv(tt.unsetFile, "")

			stdout, _, code := run(t)
			if code != exitErr {
				t.Errorf("exit code = %d, want %d", code, exitErr)
			}
			if !strings.Contains(stdout, "::error::"+tt.unsetFile+" environment variable is not set\n") {
				t.Errorf("stdout lacks the error:\n%s", stdout)
			}
			if strings.Contains(withoutMask(stdout), issuedToken) {
				t.Errorf("stdout shows the token outside ::add-mask:::\n%s", stdout)
			}

			calls := e.api.recorded()
			if len(calls) != 3 {
				t.Fatalf("API calls = %+v, want the token to be revoked", calls)
			}
			if last := calls[2]; last.Method != http.MethodDelete || last.Path != "/installation/token" || last.Auth != "Bearer "+issuedToken {
				t.Errorf("last API call = %+v, want the token to be revoked", last)
			}

			if got := readFile(t, e.outputPath); got != tt.wantOutput {
				t.Errorf("GITHUB_OUTPUT = %q, want %q", got, tt.wantOutput)
			}
			if got := readFile(t, e.statePath); got != tt.wantState {
				t.Errorf("GITHUB_STATE = %q, want %q", got, tt.wantState)
			}
		})
	}
}

func TestRealMain_Failures(t *testing.T) {
	tests := []struct {
		name      string
		prepare   func(e *env)
		wantError string
		wantCalls int
	}{
		{
			name:      "signer cannot be created",
			prepare:   func(e *env) { e.signerErr = errors.New("failed to detect the latest enabled key version: not found") },
			wantError: "::error::failed to create signer: failed to detect the latest enabled key version: not found\n",
			wantCalls: 0,
		},
		{
			name:      "signing fails",
			prepare:   func(e *env) { e.signer.signErr = errors.New("kms is down") },
			wantError: "::error::failed to build jwt: jwt: sign: kms is down\n",
			wantCalls: 0,
		},
		{
			name:      "the App is not installed for the owner",
			prepare:   func(e *env) { e.api.installationStatus = http.StatusNotFound },
			wantError: "::error::failed to get installation: failed to get installation: 404 Not Found, body: ",
			wantCalls: 1,
		},
		{
			name:      "the token request is refused",
			prepare:   func(e *env) { e.api.tokenStatus = http.StatusUnprocessableEntity },
			wantError: "::error::failed to get access token: failed to get token: 422 Unprocessable Entity, body: ",
			wantCalls: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := setup(t, "true")
			tt.prepare(e)

			stdout, _, code := run(t)
			if code != exitErr {
				t.Errorf("exit code = %d, want %d", code, exitErr)
			}
			if !strings.Contains(stdout, tt.wantError) {
				t.Errorf("stdout lacks %q:\n%s", tt.wantError, stdout)
			}
			if got := len(e.api.recorded()); got != tt.wantCalls {
				t.Errorf("%d API calls, want %d: %+v", got, tt.wantCalls, e.api.recorded())
			}
			if got := readFile(t, e.outputPath) + readFile(t, e.statePath); got != "" {
				t.Errorf("the runner's files were written: %q", got)
			}
			if e.signerErr == nil && !e.signer.closed {
				t.Error("the signer was not closed")
			}
		})
	}
}

func TestRealMain_KeyVersionLog(t *testing.T) {
	tests := []struct {
		name    string
		signer  fakeSigner
		want    string
		wantNot string
	}{
		{
			name:    "a given version is not announced",
			signer:  fakeSigner{version: "3"},
			wantNot: "KMS key version",
		},
		{
			name:   "a detected version is announced",
			signer: fakeSigner{version: "5", autoDetected: true},
			want:   "::notice::auto-detected latest KMS key version: 5\n",
		},
		{
			name:   "the fallback is a warning with its cause",
			signer: fakeSigner{version: "1", autoDetected: true, detectionErr: errors.New("permission denied")},
			want:   "::warning::failed to detect latest KMS key version; using version \"1\" as fallback: permission denied\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := setup(t, "true")
			signer := tt.signer
			e.signer = &signer

			stdout, _, code := run(t)
			if code != exitOK {
				t.Fatalf("exit code = %d, stdout:\n%s", code, stdout)
			}
			if tt.want != "" && !strings.Contains(stdout, tt.want) {
				t.Errorf("stdout lacks %q:\n%s", tt.want, stdout)
			}
			if tt.wantNot != "" && strings.Contains(stdout, tt.wantNot) {
				t.Errorf("stdout has %q:\n%s", tt.wantNot, stdout)
			}
		})
	}
}

func TestRealMain_Usage(t *testing.T) {
	tests := []struct {
		name     string
		argv     []string
		wantCode int
		want     string
	}{
		{name: "help", argv: []string{"-h"}, wantCode: exitOK, want: "Usage: ghat [-stdout]"},
		{name: "unknown flag", argv: []string{"-print"}, wantCode: exitUsage, want: "flag provided but not defined: -print"},
		{name: "argument", argv: []string{"token"}, wantCode: exitUsage, want: "unexpected argument: token"},
		{name: "argument after the flag", argv: []string{"-stdout", "token"}, wantCode: exitUsage, want: "unexpected argument: token"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := setup(t, "true")

			stdout, stderr, code := run(t, tt.argv...)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if stdout != "" {
				t.Errorf("stdout = %q, want empty", stdout)
			}
			if !strings.Contains(stderr, tt.want) {
				t.Errorf("stderr lacks %q:\n%s", tt.want, stderr)
			}
			if e.signerCalls != 0 || len(e.api.recorded()) != 0 {
				t.Errorf("the run went on: %d signer(s) created, API calls %+v", e.signerCalls, e.api.recorded())
			}
		})
	}
}
