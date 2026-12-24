package input

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/kelseyhightower/envconfig"

	"github.com/yagihash/ghat/v2/internal/actions"
	"github.com/yagihash/ghat/v2/internal/client"
)

const (
	// envPrefix starts the name of the variable of every input: the runner
	// gives an action its input `name` as INPUT_<NAME>.
	envPrefix = "INPUT"
	// permissionEnvPrefix starts the name of the variable of every
	// permission_<resource> input.
	permissionEnvPrefix = envPrefix + "_PERMISSION"
	// baseURLEnv is the variable of the base_url input.
	baseURLEnv = envPrefix + "_BASE_URL"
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
	BaseURL      string            `split_words:"true"`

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
	specs, err := inputSpecs()
	if err != nil {
		return nil, err
	}
	if err := checkInputs(specs, os.Environ(), actions.IsGitHubActions()); err != nil {
		return nil, err
	}

	var c Config
	if err := envconfig.Process(envPrefix, &c); err != nil {
		return nil, err
	}

	if c.BaseURL, err = baseURL(c.BaseURL); err != nil {
		return nil, err
	}

	if c.Owner == "" {
		c.Owner = os.Getenv("GITHUB_REPOSITORY_OWNER")
	}

	c.Permissions = c.Permission.toMap()

	return &c, nil
}

// BaseURL returns the base_url input alone, checked like Load checks it. The
// post step uses it: revoking a token must not depend on the inputs that only
// matter for issuing one.
func BaseURL() (string, error) {
	return baseURL(os.Getenv(baseURLEnv))
}

func baseURL(value string) (string, error) {
	// GitHub Actions passes an empty string for an input the workflow omits.
	if value == "" {
		return client.DefaultBaseURL, nil
	}
	if err := client.CheckBaseURL(value); err != nil {
		return "", fmt.Errorf("invalid base_url: %w", err)
	}
	return value, nil
}

// inputSpec is one input as envconfig binds it.
type inputSpec struct {
	// env is the variable the input is read from, e.g. INPUT_APP_ID.
	env      string
	required bool
}

// inputSpecs lists the inputs of Config. The names come from envconfig itself,
// so the checks of checkInputs cannot drift from what Process binds.
func inputSpecs() ([]inputSpec, error) {
	var out strings.Builder
	const format = "{{range .}}{{usage_key .}}\t{{usage_required .}}\n{{end}}"
	if err := envconfig.Usagef(envPrefix, &Config{}, &out, format); err != nil {
		return nil, fmt.Errorf("failed to list the inputs: %w", err)
	}

	var specs []inputSpec
	for line := range strings.Lines(out.String()) {
		env, required, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "\t")
		specs = append(specs, inputSpec{env: env, required: required == "true"})
	}
	return specs, nil
}

// checkInputs fails on the inputs that Process would silently leave out:
// variables that look like an input but match none, and required inputs that
// are empty.
//
// A misspelled input does not merely go unused. Without `repositories` the
// token reaches every repository of the installation, and without a
// permission_<resource> input it gets every permission of the App. So an input
// that matches nothing must stop the run instead of widening the token.
//
// With strict (inside GitHub Actions, where the runner makes INPUT_<NAME> from
// the step's `with`, declared in action.yml or not) every non-empty INPUT_*
// variable must be an input. Elsewhere other programs may own INPUT_*
// variables (INPUT_METHOD, for one), and only the names under
// INPUT_PERMISSION are checked.
func checkInputs(specs []inputSpec, environ []string, strict bool) error {
	known := make(map[string]bool, len(specs))
	for _, spec := range specs {
		known[spec.env] = true
	}

	values := make(map[string]string, len(specs))
	var unknown []string
	for _, entry := range environ {
		name, value, _ := strings.Cut(entry, "=")
		if known[name] {
			// The first of two entries with one name is the one os.Getenv,
			// and so Process, reads.
			if _, seen := values[name]; !seen {
				values[name] = value
			}
			continue
		}
		// The runner passes an empty string for every declared input the
		// workflow omits; an empty value asks for nothing.
		if value == "" {
			continue
		}
		// The runner upper-cases an input's name. A lower-case variable under
		// the permission prefix is still a permission somebody meant to set.
		isPermission := strings.HasPrefix(strings.ToUpper(name), permissionEnvPrefix)
		if isPermission || (strict && strings.HasPrefix(name, envPrefix+"_")) {
			unknown = append(unknown, name)
		}
	}
	slices.Sort(unknown)

	var problems []string

	if len(unknown) > 0 {
		labels := make([]string, 0, len(unknown))
		for _, name := range unknown {
			label := inputLabel(name, strict)
			// The hyphen is the usual mistake: the inputs are spelled with
			// underscores, and the runner keeps a hyphen as it is.
			if fixed := strings.ToUpper(strings.ReplaceAll(name, "-", "_")); known[fixed] {
				shownAsInput := label != name
				label += fmt.Sprintf(" (did you mean %s?)", inputLabel(fixed, shownAsInput))
			}
			labels = append(labels, label)
		}
		problems = append(problems, "unknown input(s): "+strings.Join(labels, ", "))
	}

	var missing []string
	for _, spec := range specs {
		if spec.required && values[spec.env] == "" {
			missing = append(missing, inputLabel(spec.env, strict))
		}
	}
	if len(missing) > 0 {
		problems = append(problems, "required input(s) not set: "+strings.Join(missing, ", "))
	}

	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// inputLabel names the variable env the way its author wrote it: inside GitHub
// Actions as the input of the step (the runner upper-cases the name, so it is
// shown in lower case, as action.yml spells the inputs), and elsewhere as the
// variable itself.
func inputLabel(env string, asInput bool) string {
	name, isInput := strings.CutPrefix(env, envPrefix+"_")
	if !asInput || !isInput || name == "" || name != strings.ToUpper(name) {
		return env
	}
	return strings.ToLower(name)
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
