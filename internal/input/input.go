package input

import (
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/kelseyhightower/envconfig"
)

// Config is populated from the INPUT_<NAME> variables the runner sets for each
// action input.
//
// Fields deliberately carry no `envconfig:"NAME"` tag: with one, envconfig
// falls back to the unprefixed variable (e.g. BASE_URL) whenever INPUT_<NAME>
// is unset, so an unrelated variable in the job's environment could redirect
// the App JWT to another host. The variable name is derived from the field
// name instead (split_words), which has no such fallback.
type Config struct {
	AppID        string `split_words:"true" required:"true"`
	Owner        string
	Repositories Repositories
	Permission   Permissions       `split_words:"true"`
	Permissions  map[string]string `ignored:"true"`
	BaseURL      string            `split_words:"true" default:"https://api.github.com"`

	KMSProjectID string `split_words:"true" required:"true"`
	KMSKeyringID string `split_words:"true" required:"true"`
	KMSKeyID     string `split_words:"true" required:"true"`
	// KMSKeyVersion defaults to "" to signal automatic detection of the latest
	// enabled KMS key version. GitHub Actions passes an explicit empty string
	// for optional inputs the user leaves unset, so the zero value carries the
	// same semantic.
	KMSKeyVersion string `split_words:"true" default:""`
	KMSLocation   string `split_words:"true" required:"true"`
}

func Load() (*Config, error) {
	var c Config
	if err := envconfig.Process("INPUT", &c); err != nil {
		return nil, err
	}

	// The JWT and the issued token are sent in the Authorization header, so
	// plaintext transport must never be allowed.
	// GitHub Actions passes an empty string for an input the workflow omits.
	if c.BaseURL == "" {
		c.BaseURL = "https://api.github.com"
	}
	if !strings.HasPrefix(c.BaseURL, "https://") {
		return nil, fmt.Errorf("base_url must start with https://: %s", c.BaseURL)
	}

	if c.Owner == "" {
		c.Owner = os.Getenv("GITHUB_REPOSITORY_OWNER")
	}

	c.Permissions = c.Permission.toMap()

	return &c, nil
}

// toMap flattens the envconfig-bound per-resource fields into the
// map[string]string shape the GitHub API expects, keyed by each field's perm
// tag (its exact API resource name). Fields envconfig left unset stay "" and
// are excluded.
func (p Permissions) toMap() map[string]string {
	v := reflect.ValueOf(p)

	permissions := make(map[string]string, v.NumField())
	for f := range reflect.TypeFor[Permissions]().Fields() {
		value := v.FieldByName(f.Name).String()
		if value == "" {
			continue
		}
		permissions[f.Tag.Get("perm")] = value
	}

	if len(permissions) == 0 {
		return nil
	}

	return permissions
}

type Repositories []string

func (r *Repositories) Decode(value string) error {
	if value == "" {
		return nil
	}

	res := make(Repositories, 0)
	normalized := strings.ReplaceAll(value, "\n", ",")
	repos := strings.SplitSeq(normalized, ",")
	for repo := range repos {
		trimmed := strings.TrimSpace(repo)
		if trimmed != "" {
			res = append(res, trimmed)
		}
	}

	*r = res

	return nil
}
