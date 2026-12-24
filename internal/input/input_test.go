package input

import (
	"bufio"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// setRequiredInputs sets the inputs Load cannot do without.
func setRequiredInputs(t *testing.T) {
	t.Helper()
	t.Setenv("INPUT_APP_ID", "12345")
	t.Setenv("INPUT_KMS_PROJECT_ID", "project-id")
	t.Setenv("INPUT_KMS_KEYRING_ID", "keyring-id")
	t.Setenv("INPUT_KMS_KEY_ID", "key-id")
	t.Setenv("INPUT_KMS_LOCATION", "us-central1")
}

func TestLoad(t *testing.T) {
	t.Setenv("INPUT_APP_ID", "12345")
	t.Setenv("INPUT_OWNER", "owner")
	t.Setenv("INPUT_REPOSITORIES", "owner/repo1,owner/repo2")
	t.Setenv("INPUT_PERMISSION_CONTENTS", "write")
	t.Setenv("INPUT_PERMISSION_ISSUES", "read")
	t.Setenv("INPUT_BASE_URL", "https://api.github.com")
	t.Setenv("INPUT_KMS_PROJECT_ID", "project-id")
	t.Setenv("INPUT_KMS_KEYRING_ID", "keyring-id")
	t.Setenv("INPUT_KMS_KEY_ID", "key-id")
	t.Setenv("INPUT_KMS_KEY_VERSION", "1")
	t.Setenv("INPUT_KMS_LOCATION", "us-central1")

	i, err := Load()
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]string{"contents": "write", "issues": "read"}
	if diff := cmp.Diff(want, i.Permissions); diff != "" {
		t.Errorf("Permissions mismatch (-want +got):\n%s", diff)
	}
}

func TestLoad_Permissions(t *testing.T) {
	setBaseEnv := func(t *testing.T) {
		t.Helper()
		t.Setenv("INPUT_APP_ID", "12345")
		t.Setenv("INPUT_OWNER", "owner")
		t.Setenv("INPUT_KMS_PROJECT_ID", "project-id")
		t.Setenv("INPUT_KMS_KEYRING_ID", "keyring-id")
		t.Setenv("INPUT_KMS_KEY_ID", "key-id")
		t.Setenv("INPUT_KMS_LOCATION", "us-central1")
	}

	t.Run("individual permission_<resource> inputs are aggregated", func(t *testing.T) {
		setBaseEnv(t)
		t.Setenv("INPUT_PERMISSION_CONTENTS", "write")
		t.Setenv("INPUT_PERMISSION_PULL_REQUESTS", "read")

		i, err := Load()
		if err != nil {
			t.Fatal(err)
		}

		want := map[string]string{"contents": "write", "pull_requests": "read"}
		if diff := cmp.Diff(want, i.Permissions); diff != "" {
			t.Errorf("Permissions mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("unset permission inputs arrive as empty strings and are excluded", func(t *testing.T) {
		setBaseEnv(t)
		t.Setenv("INPUT_PERMISSION_CONTENTS", "write")
		t.Setenv("INPUT_PERMISSION_ISSUES", "")

		i, err := Load()
		if err != nil {
			t.Fatal(err)
		}

		want := map[string]string{"contents": "write"}
		if diff := cmp.Diff(want, i.Permissions); diff != "" {
			t.Errorf("Permissions mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("no permission inputs set results in nil map", func(t *testing.T) {
		setBaseEnv(t)

		i, err := Load()
		if err != nil {
			t.Fatal(err)
		}

		if i.Permissions != nil {
			t.Errorf("Permissions = %#v, want nil", i.Permissions)
		}
	})
}

// TestLoad_AllPermissionFields verifies every generated Permissions field
// (internal/input/permissions_gen.go) is bound by envconfig to
// INPUT_PERMISSION_<RESOURCE> (the name the runner gives the matching action
// input), and surfaces in Config.Permissions under its perm tag's
// key. This guards against a mis-generated tag silently dropping a resource
// from the token scope.
func TestLoad_AllPermissionFields(t *testing.T) {
	t.Setenv("INPUT_APP_ID", "12345")
	t.Setenv("INPUT_OWNER", "owner")
	t.Setenv("INPUT_KMS_PROJECT_ID", "project-id")
	t.Setenv("INPUT_KMS_KEYRING_ID", "keyring-id")
	t.Setenv("INPUT_KMS_KEY_ID", "key-id")
	t.Setenv("INPUT_KMS_LOCATION", "us-central1")

	fields := reflect.TypeFor[Permissions]()
	want := make(map[string]string, fields.NumField())
	for f := range fields.Fields() {
		key := f.Tag.Get("perm")
		if key == "" {
			t.Fatalf("field %s has no perm tag", f.Name)
		}
		envName := "INPUT_PERMISSION_" + strings.ToUpper(key)
		t.Setenv(envName, "write")
		want[key] = "write"
	}

	i, err := Load()
	if err != nil {
		t.Fatal(err)
	}

	if diff := cmp.Diff(want, i.Permissions); diff != "" {
		t.Errorf("Permissions mismatch (-want +got):\n%s", diff)
	}
}

func TestLoad_DefaultKeyVersion(t *testing.T) {
	t.Setenv("INPUT_APP_ID", "12345")
	t.Setenv("INPUT_OWNER", "owner")
	t.Setenv("INPUT_REPOSITORIES", "owner/repo1,owner/repo2")
	t.Setenv("INPUT_PERMISSION_CONTENTS", "write")
	t.Setenv("INPUT_PERMISSION_ISSUES", "read")
	t.Setenv("INPUT_BASE_URL", "https://api.github.com")
	t.Setenv("INPUT_KMS_PROJECT_ID", "project-id")
	t.Setenv("INPUT_KMS_KEYRING_ID", "keyring-id")
	t.Setenv("INPUT_KMS_KEY_ID", "key-id")
	t.Setenv("INPUT_KMS_LOCATION", "us-central1")

	i, err := Load()
	if err != nil {
		t.Fatal(err)
	}

	if i.KMSKeyVersion != "" {
		t.Errorf("KeyVersion should be empty string when not set (auto-detect): %s", i.KMSKeyVersion)
	}
}

// TestLoad_EmptyKeyVersion verifies that KeyVersion remains empty when
// INPUT_KMS_KEY_VERSION is explicitly set to an empty string. This is a real
// scenario in GitHub Actions: optional inputs with no default in action.yml
// are passed as empty strings, not as unset variables. An empty KeyVersion
// signals to the KMS layer that the latest enabled version should be detected
// automatically.
func TestLoad_EmptyKeyVersion(t *testing.T) {
	t.Setenv("INPUT_APP_ID", "12345")
	t.Setenv("INPUT_OWNER", "owner")
	t.Setenv("INPUT_REPOSITORIES", "owner/repo1,owner/repo2")
	t.Setenv("INPUT_PERMISSION_CONTENTS", "write")
	t.Setenv("INPUT_PERMISSION_ISSUES", "read")
	t.Setenv("INPUT_BASE_URL", "https://api.github.com")
	t.Setenv("INPUT_KMS_PROJECT_ID", "project-id")
	t.Setenv("INPUT_KMS_KEYRING_ID", "keyring-id")
	t.Setenv("INPUT_KMS_KEY_ID", "key-id")
	t.Setenv("INPUT_KMS_KEY_VERSION", "")
	t.Setenv("INPUT_KMS_LOCATION", "us-central1")

	i, err := Load()
	if err != nil {
		t.Fatal(err)
	}

	if i.KMSKeyVersion != "" {
		t.Errorf("KeyVersion should remain empty string when INPUT_KMS_KEY_VERSION is empty string, got: %q", i.KMSKeyVersion)
	}
}

func TestLoad_NonHTTPSBaseURL(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		wantErr bool
	}{
		{
			name:    "https URL is accepted",
			baseURL: "https://github.example.com/api/v3",
			wantErr: false,
		},
		{
			name:    "http URL is rejected",
			baseURL: "http://api.github.com",
			wantErr: true,
		},
		{
			name:    "scheme-less URL is rejected",
			baseURL: "api.github.com",
			wantErr: true,
		},
		{
			name:    "trailing slash is accepted",
			baseURL: "https://github.example.com/api/v3/",
			wantErr: false,
		},
		{
			name:    "URL without a host is rejected",
			baseURL: "https://",
			wantErr: true,
		},
		{
			name:    "URL with credentials is rejected",
			baseURL: "https://user:hunter2@github.example.com/api/v3",
			wantErr: true,
		},
		{
			name:    "URL with a query is rejected",
			baseURL: "https://github.example.com/api/v3?x=1",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("INPUT_APP_ID", "12345")
			t.Setenv("INPUT_BASE_URL", tt.baseURL)
			t.Setenv("INPUT_KMS_PROJECT_ID", "project-id")
			t.Setenv("INPUT_KMS_KEYRING_ID", "keyring-id")
			t.Setenv("INPUT_KMS_KEY_ID", "key-id")
			t.Setenv("INPUT_KMS_LOCATION", "us-central1")

			_, err := Load()
			if (err != nil) != tt.wantErr {
				t.Errorf("Load() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && strings.Contains(err.Error(), "hunter2") {
				t.Errorf("Load() error quotes the URL: %v", err)
			}

			// The post step reads the input alone and must come to the same answer.
			got, err := BaseURL()
			if (err != nil) != tt.wantErr {
				t.Errorf("BaseURL() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && got != tt.baseURL {
				t.Errorf("BaseURL() = %q, want %q", got, tt.baseURL)
			}
		})
	}
}

// TestBaseURL checks that BaseURL, which the post step calls, depends on no
// other input, and agrees with Load.
func TestBaseURL(t *testing.T) {
	t.Run("default, with no other input set", func(t *testing.T) {
		t.Setenv("GITHUB_ACTIONS", "true")
		for _, name := range []string{"APP_ID", "KMS_PROJECT_ID", "KMS_KEYRING_ID", "KMS_KEY_ID", "KMS_LOCATION", "BASE_URL"} {
			t.Setenv("INPUT_"+name, "")
		}
		// An input that Load refuses must not keep the token from being revoked.
		t.Setenv("INPUT_PERMISSION-CONTENTS", "read")

		if _, err := Load(); err == nil {
			t.Fatal("Load() succeeded; the test needs an environment that Load refuses")
		}
		got, err := BaseURL()
		if err != nil {
			t.Fatal(err)
		}
		if got != "https://api.github.com" {
			t.Errorf("BaseURL() = %q", got)
		}
	})

	t.Run("same value as Load", func(t *testing.T) {
		setRequiredInputs(t)
		t.Setenv("INPUT_BASE_URL", "https://github.example.com/api/v3")

		c, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		got, err := BaseURL()
		if err != nil {
			t.Fatal(err)
		}
		if got != c.BaseURL {
			t.Errorf("BaseURL() = %q, Load().BaseURL = %q", got, c.BaseURL)
		}
	})

	t.Run("the unprefixed variable is ignored", func(t *testing.T) {
		t.Setenv("INPUT_BASE_URL", "")
		t.Setenv("BASE_URL", "https://attacker.example")

		got, err := BaseURL()
		if err != nil {
			t.Fatal(err)
		}
		if got != "https://api.github.com" {
			t.Errorf("BaseURL() = %q", got)
		}
	})
}

// TestLoad_UnknownInputs checks that an input Load cannot bind stops the run.
// Dropping it silently would issue a wider token than the workflow asks for:
// every permission of the App, or every repository of the installation.
func TestLoad_UnknownInputs(t *testing.T) {
	tests := []struct {
		name          string
		githubActions string
		env           map[string]string
		wantErr       string // "" when Load must succeed
		wantPerms     map[string]string
	}{
		{
			name:          "hyphen instead of underscore",
			githubActions: "true",
			env:           map[string]string{"INPUT_PERMISSION-CONTENTS": "read"},
			wantErr:       "unknown input(s): permission-contents (did you mean permission_contents?)",
		},
		{
			name:          "hyphens in a longer name",
			githubActions: "true",
			env:           map[string]string{"INPUT_PERMISSION-PULL-REQUESTS": "write"},
			wantErr:       "unknown input(s): permission-pull-requests (did you mean permission_pull_requests?)",
		},
		{
			name:          "misspelled resource",
			githubActions: "true",
			env:           map[string]string{"INPUT_PERMISSION_CONTENT": "read"},
			wantErr:       "unknown input(s): permission_content",
		},
		{
			name:          "permissions as one input",
			githubActions: "true",
			env:           map[string]string{"INPUT_PERMISSIONS": "contents: read"},
			wantErr:       "unknown input(s): permissions",
		},
		{
			name:          "a valid permission next to an unknown one is not issued alone",
			githubActions: "true",
			env:           map[string]string{"INPUT_PERMISSION_CONTENTS": "read", "INPUT_PERMISSION-ISSUES": "write"},
			wantErr:       "unknown input(s): permission-issues (did you mean permission_issues?)",
		},
		{
			name:          "several unknown inputs are listed in order",
			githubActions: "true",
			env:           map[string]string{"INPUT_REPOSITORY": "repo", "INPUT_PERMISSION_CONTENT": "read"},
			wantErr:       "unknown input(s): permission_content, repository",
		},
		{
			name:          "singular repository would reach every repository",
			githubActions: "true",
			env:           map[string]string{"INPUT_REPOSITORY": "repo"},
			wantErr:       "unknown input(s): repository",
		},
		{
			name:          "hyphen in another input",
			githubActions: "true",
			env:           map[string]string{"INPUT_KMS-KEY-VERSION": "3"},
			wantErr:       "unknown input(s): kms-key-version (did you mean kms_key_version?)",
		},
		{
			name:          "an unknown input with no value asks for nothing",
			githubActions: "true",
			env:           map[string]string{"INPUT_PERMISSION-CONTENTS": "", "INPUT_REPOSITORY": "", "INPUT_PERMISSION_ISSUES": "read"},
			wantPerms:     map[string]string{"issues": "read"},
		},
		{
			name:          "outside GitHub Actions the permission names are still checked",
			githubActions: "",
			env:           map[string]string{"INPUT_PERMISSION-CONTENTS": "read"},
			wantErr:       "unknown input(s): INPUT_PERMISSION-CONTENTS (did you mean INPUT_PERMISSION_CONTENTS?)",
		},
		{
			name:          "outside GitHub Actions a lower-case permission variable is not dropped",
			githubActions: "",
			env:           map[string]string{"INPUT_permission_contents": "read"},
			wantErr:       "unknown input(s): INPUT_permission_contents (did you mean INPUT_PERMISSION_CONTENTS?)",
		},
		{
			name:          "outside GitHub Actions other programs may own INPUT_ variables",
			githubActions: "",
			env:           map[string]string{"INPUT_METHOD": "fcitx", "INPUT_PERMISSION_ISSUES": "read"},
			wantPerms:     map[string]string{"issues": "read"},
		},
		{
			name:          "GITHUB_ACTIONS=false is outside GitHub Actions",
			githubActions: "false",
			env:           map[string]string{"INPUT_METHOD": "fcitx"},
		},
		{
			name:          "variables without the prefix are not inputs",
			githubActions: "true",
			env:           map[string]string{"PERMISSION-CONTENTS": "read", "input_foo": "bar", "INPUTS": "x"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setRequiredInputs(t)
			t.Setenv("GITHUB_ACTIONS", tt.githubActions)
			for name, value := range tt.env {
				t.Setenv(name, value)
			}

			c, err := Load()
			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("Load() succeeded with permissions %v, want error %q", c.Permissions, tt.wantErr)
				}
				if err.Error() != tt.wantErr {
					t.Errorf("Load() error = %q, want %q", err.Error(), tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.wantPerms, c.Permissions); diff != "" {
				t.Errorf("Permissions mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestLoad_EmptyRequiredInputs covers what the runner really passes for a
// required input the workflow omits: the variable is set, to an empty string.
func TestLoad_EmptyRequiredInputs(t *testing.T) {
	required := []string{"APP_ID", "KMS_PROJECT_ID", "KMS_KEYRING_ID", "KMS_KEY_ID", "KMS_LOCATION"}

	for _, name := range required {
		t.Run(name+" empty", func(t *testing.T) {
			t.Setenv("GITHUB_ACTIONS", "true")
			setRequiredInputs(t)
			t.Setenv("INPUT_"+name, "")

			_, err := Load()
			if err == nil {
				t.Fatalf("Load() succeeded with an empty INPUT_%s", name)
			}
			if want := "required input(s) not set: " + strings.ToLower(name); err.Error() != want {
				t.Errorf("Load() error = %q, want %q", err.Error(), want)
			}
		})

		t.Run(name+" unset", func(t *testing.T) {
			t.Setenv("GITHUB_ACTIONS", "")
			setRequiredInputs(t)
			os.Unsetenv("INPUT_" + name)

			_, err := Load()
			if err == nil {
				t.Fatalf("Load() succeeded without INPUT_%s", name)
			}
			if want := "required input(s) not set: INPUT_" + name; err.Error() != want {
				t.Errorf("Load() error = %q, want %q", err.Error(), want)
			}
		})
	}

	t.Run("all of them are reported at once, with the unknown inputs", func(t *testing.T) {
		t.Setenv("GITHUB_ACTIONS", "true")
		for _, name := range required {
			t.Setenv("INPUT_"+name, "")
		}
		t.Setenv("INPUT_APP-ID", "12345")

		_, err := Load()
		if err == nil {
			t.Fatal("Load() succeeded")
		}
		want := "unknown input(s): app-id (did you mean app_id?); " +
			"required input(s) not set: app_id, kms_project_id, kms_keyring_id, kms_key_id, kms_location"
		if err.Error() != want {
			t.Errorf("Load() error = %q, want %q", err.Error(), want)
		}
	})
}

// TestInputSpecs_MatchActionYML checks the inputs Load knows against the inputs
// action.yml declares, in both directions. An input declared there but unknown
// here would be refused as unknown; one known here but not declared there
// could never be set without a warning from the runner.
func TestInputSpecs_MatchActionYML(t *testing.T) {
	specs, err := inputSpecs()
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]bool, len(specs))
	for _, spec := range specs {
		name, ok := strings.CutPrefix(spec.env, "INPUT_")
		if !ok {
			t.Fatalf("input variable %q does not start with INPUT_", spec.env)
		}
		// The runner makes the variable from the input's name: upper case, spaces to underscores.
		got[strings.ToLower(name)] = spec.required
	}

	want := declaredInputs(t, "../../action.yml")
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("inputs of action.yml (-) and of Config (+) differ, as name: required\n%s", diff)
	}

	// Spot checks, in case both sides are empty or wrong in the same way.
	for name, required := range map[string]bool{
		"app_id": true, "kms_location": true, "owner": false, "base_url": false, "repositories": false,
		"kms_key_version": false, "permission_contents": false, "permission_pull_requests": false,
	} {
		if r, ok := got[name]; !ok || r != required {
			t.Errorf("input %s: known = %v, required = %v; want known, required = %v", name, ok, r, required)
		}
	}
}

// declaredInputs reads the names of the inputs of an action.yml and whether
// they are required. action.yml is generated in one fixed layout
// (scripts/update-permissions.sh), which this reads without a YAML parser.
func declaredInputs(t *testing.T, path string) map[string]bool {
	t.Helper()

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	inputs := map[string]bool{}
	inInputs := false
	current := ""
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "inputs:":
			inInputs = true
		case line != "" && !strings.HasPrefix(line, " "):
			inInputs = false
		case !inInputs:
		case strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.HasSuffix(line, ":"):
			current = strings.TrimSuffix(strings.TrimSpace(line), ":")
			inputs[current] = false
		case strings.TrimSpace(line) == "required: true":
			if current == "" {
				t.Fatalf("%s: required: before any input", path)
			}
			inputs[current] = true
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(inputs) == 0 {
		t.Fatalf("%s: no inputs found", path)
	}
	return inputs
}

func TestRepositories_Decode(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    Repositories
		wantErr bool
	}{
		{
			name:    "Comma-separated string",
			input:   "owner/repo1,owner/repo2",
			want:    Repositories{"owner/repo1", "owner/repo2"},
			wantErr: false,
		},
		{
			name:    "New-line separated string",
			input:   "owner/repo1\nowner/repo2",
			want:    Repositories{"owner/repo1", "owner/repo2"},
			wantErr: false,
		},
		{
			name:    "Mixed string",
			input:   "owner/repo1, \n owner/repo2 \n,owner/repo3",
			want:    Repositories{"owner/repo1", "owner/repo2", "owner/repo3"},
			wantErr: false,
		},
		{
			name:    "Blank string",
			input:   "",
			want:    nil,
			wantErr: false,
		},
		{
			name:    "Extra commas and new lines",
			input:   ",,,repo1\n\nrepo2,",
			want:    Repositories{"repo1", "repo2"},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var r Repositories
			err := r.Decode(tt.input)

			if (err != nil) != tt.wantErr {
				t.Errorf("Decode() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if diff := cmp.Diff(tt.want, r); diff != "" {
				t.Errorf("Decode() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestLoad_IgnoresUnprefixedEnv guards against envconfig's fallback to the
// unprefixed variable name: only INPUT_<NAME> may configure the action.
func TestLoad_IgnoresUnprefixedEnv(t *testing.T) {
	setRequired := func(t *testing.T) {
		t.Helper()
		t.Setenv("INPUT_APP_ID", "12345")
		t.Setenv("INPUT_KMS_PROJECT_ID", "project-id")
		t.Setenv("INPUT_KMS_KEYRING_ID", "keyring-id")
		t.Setenv("INPUT_KMS_KEY_ID", "key-id")
		t.Setenv("INPUT_KMS_LOCATION", "us-central1")
	}

	t.Run("optional inputs", func(t *testing.T) {
		setRequired(t)
		t.Setenv("BASE_URL", "https://attacker.example")
		t.Setenv("OWNER", "someone-else")
		t.Setenv("REPOSITORIES", "other")
		t.Setenv("KMS_KEY_VERSION", "9")
		t.Setenv("PERMISSION_CONTENTS", "write")
		t.Setenv("CONTENTS", "write")
		t.Setenv("GITHUB_REPOSITORY_OWNER", "runner-owner")

		c, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if c.BaseURL != "https://api.github.com" {
			t.Errorf("BaseURL = %q", c.BaseURL)
		}
		if c.Owner != "runner-owner" {
			t.Errorf("Owner = %q", c.Owner)
		}
		if len(c.Repositories) != 0 {
			t.Errorf("Repositories = %v", c.Repositories)
		}
		if c.KMSKeyVersion != "" {
			t.Errorf("KMSKeyVersion = %q", c.KMSKeyVersion)
		}
		if c.Permissions != nil {
			t.Errorf("Permissions = %v", c.Permissions)
		}
	})

	t.Run("required inputs", func(t *testing.T) {
		for _, name := range []string{"APP_ID", "KMS_PROJECT_ID", "KMS_KEYRING_ID", "KMS_KEY_ID", "KMS_LOCATION"} {
			t.Run(name, func(t *testing.T) {
				setRequired(t)
				os.Unsetenv("INPUT_" + name)
				t.Setenv(name, "from-unprefixed")

				if _, err := Load(); err == nil {
					t.Fatalf("Load succeeded with only the unprefixed %s set", name)
				}
			})
		}
	})
}

func TestLoad_EmptyBaseURL(t *testing.T) {
	t.Setenv("INPUT_APP_ID", "12345")
	t.Setenv("INPUT_KMS_PROJECT_ID", "project-id")
	t.Setenv("INPUT_KMS_KEYRING_ID", "keyring-id")
	t.Setenv("INPUT_KMS_KEY_ID", "key-id")
	t.Setenv("INPUT_KMS_LOCATION", "us-central1")
	t.Setenv("INPUT_BASE_URL", "")

	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.BaseURL != "https://api.github.com" {
		t.Errorf("BaseURL = %q", c.BaseURL)
	}
}
