# CLAUDE.md — AI Assistant Guide for ghat

## Conventions for AI Assistants

- Write all PR titles and descriptions in **English**

---

## Project Overview

**ghat** is a GitHub Action (and standalone CLI tool) that generates GitHub App installation access tokens by signing JWTs with Google Cloud KMS rather than storing private keys locally. This improves security for CI/CD pipelines by leveraging Workload Identity Federation and hardware-backed key storage.

It also exposes a public Go library (`pkg/ghat`) that external Go modules can import to perform the same operations programmatically.

**Module path:** `github.com/yagihash/ghat/v2`
**Language:** Go 1.27+
**License:** MIT

---

## Repository Structure

```
ghat/
├── cmd/
│   ├── ghat/
│   │   ├── main.go            # Main action and CLI: generates and outputs GitHub App token
│   │   └── main_test.go
│   └── post/
│       ├── main.go            # Post-action cleanup: revokes the token after use
│       └── main_test.go
├── internal/
│   ├── actions/
│   │   ├── actions.go         # GitHub Actions workflow commands (output, state, masking, logging)
│   │   └── actions_test.go
│   ├── client/
│   │   ├── client.go          # GitHub API client (installation, token endpoints)
│   │   └── client_test.go
│   ├── input/
│   │   ├── input.go           # Config struct + envconfig-based loader, checks of the inputs
│   │   ├── permissions_gen.go # Generated: one field per permission_<resource> input
│   │   └── input_test.go
│   ├── jwt/
│   │   ├── jwt.go             # GitHub App JWT construction and signing
│   │   └── jwt_test.go
│   └── kms/
│       ├── kms.go             # Google Cloud KMS signer (interface + implementation)
│       └── kms_test.go
├── pkg/
│   └── ghat/
│       ├── ghat.go            # Public API: App struct (CreateGitHubAppToken, RevokeGitHubAppToken)
│       ├── signer.go          # Public API: Signer type (NewSigner, KeyVersionInfo, Close)
│       └── ghat_test.go
├── scripts/
│   ├── update-permissions.sh   # Syncs the permission inputs in action.yml from the GitHub REST API description
│   └── generate-permissions.sh # Generates internal/input/permissions_gen.go from the same description
├── .github/
│   └── workflows/             # CI/CD pipelines (test, release, linting)
├── action.yml                 # GitHub Action metadata (inputs, outputs, Docker entrypoint)
├── Dockerfile                 # Multi-stage build: golang:1.27-alpine → distroless/static
├── .dockerignore              # Allowlist: only go.mod, go.sum, cmd/, internal/ and pkg/ reach the build
├── mise.toml                  # Tool versions (Go) and task runner (build, test, coverage)
├── go.mod / go.sum
├── renovate.json
└── README.md
```

---

## Development Workflows

### Prerequisites

- [mise](https://mise.jdx.dev/) (`mise install` to activate the Go version pinned in `mise.toml`)
- Docker (for building the container image)

### Common Tasks

```bash
# Run unit tests (verbose, with coverage and race detection)
mise run test
# equivalent: go test -v -cover -race ./...

# Build both binaries to dist/
mise run build

# Generate HTML coverage report
mise run coverage
```

### Building the Docker Image

```bash
docker build -t ghat .
```

The Dockerfile uses a two-stage build:
1. `golang:1.27-alpine` — compiles both binaries with `CGO_ENABLED=0`
2. `gcr.io/distroless/static-debian12` (root variant) — runtime image with only the two binaries and CA certificates. Not `:nonroot`: the runner-mounted `GITHUB_OUTPUT` / `GITHUB_STATE` files are not writable by uid 65532

---

## Key Conventions

### Package Structure

The repository uses two package hierarchies with different access rules:

**`internal/`** — implementation packages, not importable by external modules:

| Package | Responsibility |
|---------|---------------|
| `internal/actions` | GitHub Actions workflow command helpers (masking, output, state, logging) |
| `internal/client` | GitHub API HTTP client |
| `internal/input` | Environment variable parsing into `Config` struct; refuses unknown and empty required inputs |
| `internal/jwt` | GitHub App JWT construction and signing |
| `internal/kms` | KMS signing abstraction (interface + real implementation) |

**`pkg/`** — public API, importable by external Go modules:

| Package | Responsibility |
|---------|---------------|
| `pkg/ghat` | Public API: KMS signer, token issuance, token revocation |

**`cmd/`** — entry points:

| Package | Responsibility |
|---------|---------------|
| `cmd/ghat` | Orchestrates config, KMS, JWT, GitHub API; outputs token |
| `cmd/post` | Revokes token post-workflow; never fails the job |

`cmd/` packages import from `internal/` only. `pkg/ghat` imports from `internal/` and wraps them in a clean public API.

### Public API (`pkg/ghat`)

External Go consumers import `github.com/yagihash/ghat/v2/pkg/ghat`:

```go
// 1. Create a KMS-backed signer
signer, err := ghat.NewSigner(ctx, projectID, location, keyRingID, keyID, version)
defer signer.Close()

// 2. Create an App
app := ghat.New(appID, signer, "") // "" defaults to https://api.github.com

// 3. Issue a GitHub App installation access token
token, err := app.CreateGitHubAppToken(ctx, owner, permissions, repositories)

// 4. Revoke the token when done
err = app.RevokeGitHubAppToken(ctx, token)
```

`Signer.KeyVersionInfo()` and `Signer.KeyVersionDetectionErr()` tell which key version signs and whether it is the fallback (see `INPUT_KMS_KEY_VERSION` below).

### Naming Conventions

- Package names: short, lowercase (`input`, `kms`, `client`, `actions`, `jwt`, `ghat`)
- Exported identifiers: `PascalCase` (`NewSigner`, `SetOutput`, `Config`)
- Unexported identifiers: `camelCase` (`newRequest`, `writeKeyValue`, `newApp`)
- Environment variable constants: `UPPER_SNAKE_CASE` (`EnvGitHubOutput`, `EnvGitHubState`)

### Error Handling

- Always return explicit `error` values; never swallow errors silently
- Wrap errors with context using `fmt.Errorf("context: %w", err)`
- In `main.go`, `main` only calls `os.Exit(realMain(...))`. `realMain` reports an error with `actions.LogError` and returns the exit code, so that tests can call it
- `cmd/post` always exits 0: a failed revocation is a warning (the token expires within the hour), and a missing or no longer valid token is not an error. A failing post step would turn a successful job red

### Testing Patterns

- **Table-driven tests** for all non-trivial logic (see `internal/input/input_test.go`, `internal/kms/kms_test.go`)
- **Mock implementations** of interfaces for external dependencies (see `mockKMSClient` in `internal/kms/kms_test.go`)
- **Temporary directories** for any tests involving file I/O (see `internal/actions/actions_test.go`)
- **Environment variable setup/teardown** using `t.Setenv()` so tests don't leak state
- **`httptest.NewTLSServer`** for GitHub API calls in `pkg/ghat/ghat_test.go` and the `cmd/` tests (the client refuses plain HTTP)
- **`cmd/` tests** call `realMain` with the package variables `newSigner` / `newClient` replaced, and with standard output and standard error captured
- **`action.yml` and `input.Config` are compared** by `TestInputSpecs_MatchActionYML`: an input declared on one side only fails the test
- Tests live alongside their implementation files (`*_test.go`)
- `pkg/ghat` tests use `package ghat` (whitebox) to inject mock signers via the unexported `signerIface`

### Dependency Injection via Interfaces

External dependencies (KMS client, JWT signer) are abstracted behind interfaces to allow mocking in tests:

```go
// internal/kms/kms.go
type KMSClient interface {
    AsymmetricSign(ctx context.Context, ...) (*kmspb.AsymmetricSignResponse, error)
    Close() error
}

// internal/jwt/jwt.go
type Signer interface {
    Sign(ctx context.Context, data []byte) ([]byte, error)
}
```

Always define interface boundaries for any new external service integrations.

### Security Patterns

- **Token masking:** Always call `actions.AddMask(token)` before any token is logged or output
- **Token revocation:** The `post` binary deletes the token after use; preserve this behaviour. A token that cannot be handed over (state or output not writable) is revoked at once
- **No private keys stored locally:** All signing is done via KMS
- **Minimal permissions:** Tokens are scoped to the minimal required repositories and permissions
- **Unknown inputs are refused:** `input.Load` fails on an input it cannot bind (see Configuration). Dropping one silently would issue a token with every permission or every repository where the workflow asked for less
- **The token reaches standard output only on request:** inside GitHub Actions the binary acts as the action unless `-stdout` is given. Do not decide this by a marker that can get lost (a variable set in the image, for example): the action's standard output is the job log, so the failure mode would be a token in the log
- **The JWT and the token only go to the configured API:** the base URL must be `https://` with no credentials, query or fragment (`client.CheckBaseURL`), and the HTTP client does not follow redirects, which would resend the `Authorization` header (also to plain HTTP on the same host)

---

## Configuration and Environment Variables

All configuration is read from environment variables with the `INPUT_` prefix using [`kelseyhightower/envconfig`](https://github.com/kelseyhightower/envconfig).

Only `INPUT_<NAME>` is read. `Config` fields carry no `envconfig:"NAME"` tag on purpose: with one, envconfig falls back to the unprefixed variable (e.g. `BASE_URL`) when `INPUT_<NAME>` is unset, so an unrelated variable in the job could redirect the App JWT. Names are derived from the field names with `split_words:"true"` instead (`KMSProjectID` → `INPUT_KMS_PROJECT_ID`).

`input.Load` checks the environment before it binds it (`checkInputs`):

- A non-empty `INPUT_*` variable that no field binds is an error. The runner passes an input the action does not declare as it is written (`permission-contents` becomes `INPUT_PERMISSION-CONTENTS`), and envconfig would never read it. Inside GitHub Actions this covers every `INPUT_*` variable; outside, where other programs own such variables (`INPUT_METHOD` of an input method), only the `INPUT_PERMISSION*` ones
- A required input must be non-empty. The runner sets the variable of a declared input that the workflow omits to an empty string, so "is set" proves nothing

The post step reads only `INPUT_BASE_URL` (`input.BaseURL`), so that an input `Load` refuses does not keep the token from being revoked.

### Required Inputs

| Variable | Description |
|----------|-------------|
| `INPUT_APP_ID` | GitHub App ID |
| `INPUT_KMS_PROJECT_ID` | Google Cloud project ID |
| `INPUT_KMS_KEYRING_ID` | KMS key ring ID |
| `INPUT_KMS_KEY_ID` | KMS key ID |
| `INPUT_KMS_LOCATION` | KMS location (e.g., `asia-northeast1`) |

### Optional Inputs

| Variable | Default | Description |
|----------|---------|-------------|
| `INPUT_OWNER` | `GITHUB_REPOSITORY_OWNER` | GitHub org/user for app installation |
| `INPUT_REPOSITORIES` | (all) | Comma- or newline-separated repo list |
| `INPUT_KMS_KEY_VERSION` | (latest enabled) | KMS key version. Auto-detected when omitted. Falls back to `"1"` with a warning only when listing the versions is not permitted (`PermissionDenied`); any other detection error fails the run |
| `INPUT_BASE_URL` | `https://api.github.com` | GitHub API base URL (for GHES). Must be an `https://` URL without credentials, query or fragment |
| `INPUT_PERMISSION_*` | (unset) | Fine-grained permissions (60+ options) |

### GitHub Actions Runtime Variables

| Variable | Purpose |
|----------|---------|
| `GITHUB_ACTIONS` | Detected to switch between Actions mode and CLI mode. `ghat -stdout` asks for CLI mode inside Actions |
| `GITHUB_REPOSITORY_OWNER` | Default owner for token installation |
| `GITHUB_OUTPUT` | File path used by `actions.SetOutput()` |
| `GITHUB_STATE` | File path used by `actions.SetState()` / `GetState()` |
| `STATE_TOKEN` | Token passed from main action to post-action for revocation |

---

## CI/CD Pipelines

All workflows live in `.github/workflows/`.

| Workflow | Trigger | Purpose |
|----------|---------|---------|
| `ci.yml` | PR, push to `main` | Runs `check-actions-security` (ghalint + arbitre) / `test` (`gofmt`, `go vet`, `go test -v -cover -race ./...`, `docker build`), aggregated by the `ci-ok` job |
| `verify-action.yml` | PR to `main` (`pull_request_target`) | Checks that `runs` in `action.yml` is unchanged. In a release PR only `runs.image` may change: the head must be the commit `build-release.yml` adds (its parent plus the image digest), and the image must be attested as built from that parent. Runs from the base branch's definition, so it must never check out or execute anything from the PR |
| `build-release.yml` | Push to `tagpr-from-*` | Builds, pushes and attests the Docker image, then adds a commit on the commit it built that pins the digest in `action.yml`. The branch is only moved forward: if it has moved meanwhile, nothing is pinned |
| `release.yml` | Git tag `v*.*.*` | `build` job (no credentials) builds the CLI archives; `release` job verifies the image attestation and that the image was built from the tagged commit (but for `runs.image`), tags the image, moves the major tag, attests the archives and creates the release |
| `tagpr.yml` | Push to `main`, workflow dispatch | Creates or updates the release PR, and tags the merge of it |
| `pinact.yml` | Release published, workflow dispatch | Pins action references in README.md to the latest version and pushes to `main` |
| `sync-permissions.yml` | Weekly schedule, workflow dispatch | Regenerates the permission inputs (`action.yml`, `internal/input/permissions_gen.go`) from the GitHub REST API description and opens a PR |
| `test-run.yml` | Workflow dispatch | Runs the action of the branch and uses the token once |

**Required secrets/variables for workflows:**

- Secrets: `BOT_GITHUB_APP_ID`, `KMS_KEY_ID`, `KMS_KEYRING_ID`, `WORKLOAD_IDENTITY_PROVIDER`, `SERVICE_ACCOUNT`
- Variables: `KMS_LOCATION`, `KMS_PROJECT_ID`

---

## action.yml Conventions

- Input names use underscores. All GitHub App permission inputs follow the pattern `permission_<resource>` (e.g., `permission_contents`, `permission_pull_requests`)
- Permissions are kept in sync with the GitHub API via `scripts/update-permissions.sh` (`action.yml`) and `scripts/generate-permissions.sh` (`internal/input/permissions_gen.go`)
- The `token` output is the only output
- Dual entrypoints: `main: /ghat`, `post: /post`
- `runs` is changed by the release only: `verify-action.yml` fails any other pull request that touches it, and `build-release.yml` writes `runs.image`. The file holds the string `docker://` exactly once

---

## Adding New Features

### Adding a New Permission

Do not edit the permission inputs by hand. `sync-permissions.yml` regenerates them every week; to do it locally, run both scripts on the GitHub REST API description (`api.github.com.json` of `github/rest-api-description`):

```bash
./scripts/update-permissions.sh api.github.com.json    # action.yml
./scripts/generate-permissions.sh api.github.com.json  # internal/input/permissions_gen.go
```

### Adding a New Input

1. Add the field to `input.Config` in `internal/input/input.go`, named so that `split_words:"true"` yields the input name. Do not add an `envconfig:"NAME"` tag (see Configuration)
2. Add a corresponding input definition to `action.yml`, under the same name (`TestInputSpecs_MatchActionYML` compares the two)
3. Write table-driven tests in `internal/input/input_test.go`
4. Add it to the inputs table of `README.md`

### Adding a New GitHub API Call

1. Add the method to `internal/client/client.go`
2. Keep the HTTP client reusable (10s timeout, no redirects, standard headers already configured)
3. Follow the existing pattern: build request → set headers → execute → decode JSON response. Report an unexpected status with `unexpectedStatus`, so that callers can read the code from the `*client.StatusError`
4. If the call should also be available in the public API, expose it via `pkg/ghat/ghat.go`

### Extending the Public API (`pkg/ghat`)

1. Add the new operation to `pkg/ghat/ghat.go` (or a new file in `pkg/ghat/`)
2. Use `signerIface` for any signer dependency injection (keeps `internal/kms` out of public signatures)
3. Write whitebox tests in `pkg/ghat/ghat_test.go` using `mockSigner` and `httptest.NewTLSServer`
4. Do not expose `internal/` types in any exported function signature

---

## Dependencies

Key production dependencies (see `go.mod` for pinned versions):

| Dependency | Purpose |
|-----------|---------|
| `cloud.google.com/go/kms` | Google Cloud KMS API client |
| `github.com/googleapis/gax-go/v2` | Google API extensions (retry, call options) |
| `github.com/kelseyhightower/envconfig` | Environment variable parsing |
| `google.golang.org/grpc` | Status codes of KMS errors (`codes.PermissionDenied`) |
| `github.com/google/go-cmp` | Deep equality comparisons in tests |

Dependencies are managed via Renovate with semantic commits, scheduled weekly (Friday evenings JST), and GitHub Actions references are pinned to commit SHA digests for supply chain security.
