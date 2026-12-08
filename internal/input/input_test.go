package input

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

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
		})
	}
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
