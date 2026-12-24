package actions

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetOutput(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "/github_output")

	t.Setenv(EnvGitHubOutput, path)

	if err := SetOutput("key", "value"); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Fatalf("file %s does not exist", path)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if string(content) != "key=value\n" {
		t.Fatalf("unexpected content: %s", content)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Fatalf("unexpected file permission: %o", perm)
	}
}

func TestSetOutput_NewlineInValue(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "/github_output")

	t.Setenv(EnvGitHubOutput, path)

	err := SetOutput("key", "line1\nline2")
	if err == nil {
		t.Fatal("expected error for newline in value, got nil")
	}
}

func TestSetState(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "/github_state")

	t.Setenv(EnvGitHubState, path)

	if err := SetState("key", "value"); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Fatalf("file %s does not exist", path)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if string(content) != "KEY=value\n" {
		t.Fatalf("unexpected content: %s", content)
	}
}

func TestGetState(t *testing.T) {
	t.Setenv("STATE_KEY", "value")

	val, err := GetState("key")
	if err != nil {
		t.Fatal(err)
	}

	if val != "value" {
		t.Fatalf("unexpected value: %s", val)
	}
}

func TestSetOutput_EnvNotSet(t *testing.T) {
	t.Setenv(EnvGitHubOutput, "")

	err := SetOutput("key", "value")
	if err == nil {
		t.Fatal("expected error when GITHUB_OUTPUT is not set, got nil")
	}
}

func TestSetOutput_Append(t *testing.T) {
	tempDir := t.TempDir()
	path := filepath.Join(tempDir, "github_output")
	t.Setenv(EnvGitHubOutput, path)

	if err := SetOutput("key1", "value1"); err != nil {
		t.Fatal(err)
	}
	if err := SetOutput("key2", "value2"); err != nil {
		t.Fatal(err)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "key1=value1\nkey2=value2\n"
	if string(content) != want {
		t.Errorf("content = %q, want %q", string(content), want)
	}
}

func TestSetState_EnvNotSet(t *testing.T) {
	t.Setenv(EnvGitHubState, "")

	err := SetState("key", "value")
	if err == nil {
		t.Fatal("expected error when GITHUB_STATE is not set, got nil")
	}
}

func TestSetState_EmptyKey(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv(EnvGitHubState, filepath.Join(tempDir, "github_state"))

	err := SetState("", "value")
	if err == nil {
		t.Fatal("expected error for empty key, got nil")
	}
}

func TestSetState_EmptyValue(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv(EnvGitHubState, filepath.Join(tempDir, "github_state"))

	err := SetState("key", "")
	if err == nil {
		t.Fatal("expected error for empty value, got nil")
	}
}

func TestSetState_NewlineInValue(t *testing.T) {
	tempDir := t.TempDir()
	t.Setenv(EnvGitHubState, filepath.Join(tempDir, "github_state"))

	err := SetState("key", "line1\nline2")
	if err == nil {
		t.Fatal("expected error for newline in value, got nil")
	}
}

func TestSetState_KeyNormalization(t *testing.T) {
	tests := []struct {
		key     string
		wantKey string
	}{
		{"my-key", "MY_KEY"},
		{"MY-KEY", "MY_KEY"},
		{"token", "TOKEN"},
	}

	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			tempDir := t.TempDir()
			path := filepath.Join(tempDir, "github_state")
			t.Setenv(EnvGitHubState, path)

			if err := SetState(tt.key, "value"); err != nil {
				t.Fatal(err)
			}

			content, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf("%s=value\n", tt.wantKey)
			if string(content) != want {
				t.Errorf("content = %q, want %q", string(content), want)
			}
		})
	}
}

// TestState_RoundTrip checks that a state can be read back under the key it was
// saved with. The runner gives the post step each saved state as the variable
// STATE_<name>, with the name exactly as the main step wrote it.
func TestState_RoundTrip(t *testing.T) {
	for _, key := range []string{"token", "my-key", "My_Key"} {
		t.Run(key, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "github_state")
			t.Setenv(EnvGitHubState, path)

			if err := SetState(key, "value"); err != nil {
				t.Fatal(err)
			}

			content, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			saved, value, ok := strings.Cut(strings.TrimSuffix(string(content), "\n"), "=")
			if !ok {
				t.Fatalf("unexpected state file content: %q", content)
			}
			t.Setenv("STATE_"+saved, value)

			got, err := GetState(key)
			if err != nil {
				t.Fatalf("GetState(%q) after SetState(%q): %v", key, key, err)
			}
			if got != "value" {
				t.Errorf("GetState(%q) = %q, want %q", key, got, "value")
			}
		})
	}
}

func TestGetState_NotFound(t *testing.T) {
	_, err := GetState("nonexistent-key")
	if err == nil {
		t.Fatal("expected error for missing state key, got nil")
	}
}

func TestGetState_KeyNormalization(t *testing.T) {
	t.Setenv("STATE_MY_KEY", "hello")

	val, err := GetState("my-key")
	if err != nil {
		t.Fatal(err)
	}
	if val != "hello" {
		t.Errorf("val = %q, want %q", val, "hello")
	}
}

func captureStdout(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stdout
	os.Stdout = w
	f()
	w.Close()
	os.Stdout = orig
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func captureStderr(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stderr
	os.Stderr = w
	f()
	w.Close()
	os.Stderr = orig
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestLogDebug(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	out := captureStdout(t, func() { LogDebug("debug message") })
	if want := "::debug::debug message\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

func TestLogNotice(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	out := captureStdout(t, func() { LogNotice("notice message") })
	if want := "::notice::notice message\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

func TestLogWarning(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	out := captureStdout(t, func() { LogWarning("warning message") })
	if want := "::warning::warning message\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

func TestLogError(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	out := captureStdout(t, func() { LogError("error message") })
	if want := "::error::error message\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

func TestAddMask(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	out := captureStdout(t, func() { AddMask("secret-token") })
	if want := "::add-mask::secret-token\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

func TestLogGroup(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	out := captureStdout(t, func() { LogGroup("my group", "line1", "line2") })
	want := "::group::my group\nline1\nline2\n::endgroup::\n"
	if out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

func TestWorkflowCommand_WithParams(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	out := captureStdout(t, func() {
		workflowCommand("error", "something went wrong", map[string]string{"file": "main.go", "line": "42"})
	})
	if !strings.HasPrefix(out, "::error ") {
		t.Errorf("output should start with ::error , got %q", out)
	}
	if !strings.Contains(out, "something went wrong") {
		t.Errorf("output should contain value, got %q", out)
	}
	if !strings.Contains(out, "file=main.go") || !strings.Contains(out, "line=42") {
		t.Errorf("output should contain params, got %q", out)
	}
}

func TestLogNotice_NonActionsWritesToStderr(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "false")

	stdout := captureStdout(t, func() {
		stderr := captureStderr(t, func() { LogNotice("notice message") })
		if want := "::notice::notice message\n"; stderr != want {
			t.Errorf("stderr = %q, want %q", stderr, want)
		}
	})
	if stdout != "" {
		t.Errorf("stdout = %q, want empty (should not mix with command output)", stdout)
	}
}

func TestLogInfo(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	out := captureStdout(t, func() { LogInfo("plain message") })
	if want := "plain message\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

// TestLogToStderr checks that, once it is on, nothing is logged to standard
// output even inside GitHub Actions: the CLI prints the token there.
func TestLogToStderr(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")
	LogToStderr(true)
	t.Cleanup(func() { LogToStderr(false) })

	logAll := func() {
		LogInfo("info")
		LogDebug("debug")
		LogNotice("notice")
		LogWarning("warning")
		LogError("error")
		AddMask("mask")
		LogGroup("group", "line")
	}

	var stderr string
	stdout := captureStdout(t, func() {
		stderr = captureStderr(t, logAll)
	})
	if stdout != "" {
		t.Errorf("stdout = %q, want empty", stdout)
	}
	want := "info\n::debug::debug\n::notice::notice\n::warning::warning\n::error::error\n::add-mask::mask\n::group::group\nline\n::endgroup::\n"
	if stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}

	LogToStderr(false)
	if out := captureStdout(t, func() { LogNotice("back") }); out != "::notice::back\n" {
		t.Errorf("after LogToStderr(false), stdout = %q", out)
	}
}

func TestLogGroup_NonActionsWritesToStderr(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "false")

	stderr := captureStderr(t, func() { LogGroup("my group", "line1") })
	want := "::group::my group\nline1\n::endgroup::\n"
	if stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
}

func TestWorkflowCommand_EscapesData(t *testing.T) {
	t.Setenv("GITHUB_ACTIONS", "true")

	tests := []struct {
		name string
		fn   func()
		want string
	}{
		{
			name: "line breaks cannot start a new command",
			fn:   func() { LogError("failed: 404\n::stop-commands::x\r\n::add-mask::y") },
			want: "::error::failed: 404%0A::stop-commands::x%0D%0A::add-mask::y\n",
		},
		{
			name: "percent is encoded first so the runner decodes it back",
			fn:   func() { LogWarning("100% %0A") },
			want: "::warning::100%25 %250A\n",
		},
		{
			name: "add-mask",
			fn:   func() { AddMask("a\nb") },
			want: "::add-mask::a%0Ab\n",
		},
		{
			name: "properties also encode the separators",
			fn: func() {
				workflowCommand("error", "msg", map[string]string{"file": "a:b,c\nd%"})
			},
			want: "::error file=a%3Ab%2Cc%0Ad%25::msg\n",
		},
		{
			name: "group title is escaped, group lines are not",
			fn:   func() { LogGroup("title\n::endgroup::", "contents:read", "100%") },
			want: "::group::title%0A::endgroup::\ncontents:read\n100%\n::endgroup::\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if out := captureStdout(t, tt.fn); out != tt.want {
				t.Errorf("output = %q, want %q", out, tt.want)
			}
		})
	}
}
