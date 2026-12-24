package actions

import (
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	EnvGitHubOutput = "GITHUB_OUTPUT"
	EnvGitHubState  = "GITHUB_STATE"
)

func SetOutput(key, value string) error {
	outputFilePath := os.Getenv("GITHUB_OUTPUT")
	if outputFilePath == "" {
		return fmt.Errorf("GITHUB_OUTPUT environment variable is not set")
	}

	// The value may be a secret, so it must not be echoed back in the error.
	if strings.Contains(value, "\n") {
		return fmt.Errorf("SetOutput does not support new-line characters in the value")
	}

	if err := writeKeyValue(outputFilePath, key, value); err != nil {
		return fmt.Errorf("failed to write output: %w", err)
	}

	return nil
}

func SetState(key, value string) error {
	stateFilePath := os.Getenv("GITHUB_STATE")
	if stateFilePath == "" {
		return fmt.Errorf("GITHUB_STATE environment variable is not set")
	}

	if key == "" {
		return fmt.Errorf("key is empty")
	}

	if value == "" {
		return fmt.Errorf("value is empty")
	}

	// The value may be a secret, so it must not be echoed back in the error.
	if strings.Contains(value, "\n") {
		return fmt.Errorf("SetState does not support new-line characters in the value")
	}

	if err := writeKeyValue(stateFilePath, stateKey(key), value); err != nil {
		return fmt.Errorf("failed to write state: %w", err)
	}

	return nil
}

func GetState(key string) (string, error) {
	formatted := "STATE_" + stateKey(key)
	value := os.Getenv(formatted)
	if value == "" {
		return "", fmt.Errorf("state %s is not found", formatted)
	}

	return value, nil
}

// LogGroup prints messages inside a collapsible group. The title is the data
// of the ::group:: command, so it is escaped. The messages are plain log
// lines: the runner does not decode them, so escaping would show up verbatim
// (e.g. "%25" for "%"). Pass only values that cannot contain a line break or
// start with "::" — today that is the workflow author's own inputs.
func LogGroup(title string, messages ...string) {
	w := logWriter()
	fmt.Fprintln(w, "::group::"+escapeData(title))
	for _, v := range messages {
		fmt.Fprintln(w, v)
	}
	fmt.Fprintln(w, "::endgroup::")
}

// LogInfo prints a plain log line, which leaves no annotation on the run.
// Like the lines of LogGroup it is not escaped, so pass only text that cannot
// contain a line break or start a workflow command.
func LogInfo(message string) {
	fmt.Fprintln(logWriter(), message)
}

func LogDebug(value string) {
	workflowCommand("debug", value, nil)
}

func LogNotice(value string) {
	workflowCommand("notice", value, nil)
}

func LogWarning(value string) {
	workflowCommand("warning", value, nil)
}

func LogError(value string) {
	workflowCommand("error", value, nil)
}

func AddMask(value string) {
	workflowCommand("add-mask", value, nil)
}

func workflowCommand(command string, value string, params map[string]string) {
	w := logWriter()
	if len(params) == 0 {
		fmt.Fprintf(w, "::%s::%s\n", command, escapeData(value))
	} else {
		p := make([]string, 0, len(params))
		for k, v := range params {
			p = append(p, fmt.Sprintf("%s=%s", k, escapeProperty(v)))
		}
		fmt.Fprintf(w, "::%s %s::%s\n", command, strings.Join(p, ","), escapeData(value))
	}
}

// escapeData encodes the data part of a workflow command the way
// actions/toolkit does. The runner decodes it again, so the value is shown as
// written. Without it, a line break in the value (an API error body, for
// example) ends the command, and the rest is parsed as a new one — such as
// ::stop-commands::, which would switch off the ::add-mask:: that follows.
func escapeData(s string) string {
	return dataEscaper.Replace(s)
}

// escapeProperty encodes a workflow command property value, which must also
// not contain the ":" and "," separators.
func escapeProperty(s string) string {
	return propertyEscaper.Replace(s)
}

var (
	dataEscaper     = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	propertyEscaper = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
)

// IsGitHubActions reports whether the process runs inside a GitHub Actions
// job, as the action itself or as a command of a `run` step.
func IsGitHubActions() bool {
	return os.Getenv("GITHUB_ACTIONS") == "true"
}

// stderrOnly is set by LogToStderr.
var stderrOnly bool

// LogToStderr makes every later log line go to standard error, also inside
// GitHub Actions. The CLI turns it on when standard output has to carry the
// token and nothing else.
func LogToStderr(on bool) {
	stderrOnly = on
}

// logWriter picks the stream for log lines and workflow commands
// (::notice::, ::warning::, ...). Inside GitHub Actions it is standard output,
// where actions/toolkit writes them too. Outside (plain CLI usage) nothing
// parses these lines, and standard output is reserved for the output of the
// command (the issued token), so they go to standard error.
func logWriter() io.Writer {
	if IsGitHubActions() && !stderrOnly {
		return os.Stdout
	}
	return os.Stderr
}

// stateKey is the name a state is saved and read back under. The runner gives
// a saved state to the post step as the variable STATE_<name>, with the name
// exactly as it was saved, so both sides have to agree on one form.
func stateKey(key string) string {
	return strings.ToUpper(strings.ReplaceAll(key, "-", "_"))
}

func writeKeyValue(path, key, value string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0600)
	if err != nil {
		return fmt.Errorf("failed to open %s: %w", path, err)
	}

	if _, err := fmt.Fprintf(f, "%s=%s\n", key, value); err != nil {
		_ = f.Close()
		return fmt.Errorf("failed to write value: %w", err)
	}

	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("failed to sync: %w", err)
	}

	return f.Close()
}
