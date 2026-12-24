# yagihash/ghat

GitHub Action for creating GitHub App Token based on Google Cloud KMS.

```mermaid
sequenceDiagram
    participant GHA as GitHub Actions
    participant KMS as Google Cloud KMS
    participant GH as GitHub API
    
    Note over GHA: 1. Generate unsigned JWT
    GHA->>KMS: 2. Request signature for unsigned JWT
    KMS-->>GHA: 3. Return signature
    Note over GHA: 4. Join header, payload, and signature to generate signed JWT
    
    Note over GHA: 5. Exchange JWT for GitHub App Token
    GHA->>GH: 6. POST /app/installations/{installation_id}/access_tokens
    GH-->>GHA: 7. Return GitHub App Token
    
    Note over GHA: 8. Use Token for API operations
```

## Example
```yaml
name: Sample yagihash/ghat

on:
  workflow_dispatch:

jobs:
  test:
    runs-on: ubuntu-latest
    timeout-minutes: 30
    permissions:
      contents: read
      id-token: write

    steps:
      - uses: google-github-actions/auth@7c6bc770dae815cd3e89ee6cdf493a5fab2cc093 # v3.0.0
        with:
          workload_identity_provider: your-workload-identity-provider-resource-name
          service_account: your-service-account

      - name: Run yagihash/ghat
        id: token
        uses: yagihash/ghat@a4c2097f9f095c49d60797ed7dbb9981ee9b0d06 # v2.5.3
        with:
          app_id: your-github-app-id
          kms_key_id: your-kms-key-id
          kms_keyring_id: your-kms-keyring-id
          kms_location: your-kms-location e.g. asia-northeast1
          kms_project_id: your-google-cloud-project-id
          # Narrow the token to what the job needs. Without these, it gets every repository and every permission
          # of the installation.
          repositories: your-repository
          permission_contents: read

      - name: Use token
        env:
          GH_TOKEN: ${{ steps.token.outputs.token }}
        run: |
          gh auth status
```

The token is revoked when the job ends. If that fails, the job does not fail: a warning is logged, and the token expires an hour after it was issued.

## Inputs

| Input | Required | Description |
|-------|----------|-------------|
| `app_id` | yes | ID of the GitHub App |
| `kms_project_id` | yes | Google Cloud project of the key |
| `kms_location` | yes | Location of the key ring, e.g. `asia-northeast1` |
| `kms_keyring_id` | yes | Key ring of the key |
| `kms_key_id` | yes | Key that holds the private key of the GitHub App |
| `kms_key_version` | no | Version of the key. Default: the latest enabled version, which needs `roles/cloudkms.viewer` (see below). Without that permission, version `1` is used and a warning is logged |
| `owner` | no | Account the GitHub App is installed on. Default: the owner of the repository the workflow runs in |
| `repositories` | no | Names of the repositories the token can access, separated by commas or newlines. Default: every repository of the installation |
| `permission_<resource>` | no | Level of one permission of the token, e.g. `permission_contents: read`. Default: every permission of the installation. [action.yml](action.yml) lists the resources and their levels |
| `base_url` | no | Base URL of the GitHub REST API, for GitHub Enterprise Server. It must start with `https://`. Default: `https://api.github.com` |

The only output is `token`.

The names are written with underscores: `permission_contents`, not `permission-contents`. An input that the action does not know stops it with an error. If it went on without that input, the token would have every permission, or every repository, where the workflow asked for less.

## How to set up KMS
### Create GitHub App
See [Creating GitHub Apps](https://docs.github.com/en/apps/creating-github-apps). Generate a private key of the GitHub App.

### Create Google Cloud KMS resources
Example terraform codes.

```terraform
resource "google_kms_key_ring" "github_app" {
  name     = "github-app-keyring"
  project  = "your-project-id"
  location = "your-preferred-region"
}

resource "google_kms_crypto_key" "github_app_signing_key" {
  name                          = "github-app-signing-key"
  key_ring                      = google_kms_key_ring.github_app.id
  purpose                       = "ASYMMETRIC_SIGN"
  import_only                   = true
  skip_initial_version_creation = true

  version_template {
    algorithm        = "RSA_SIGN_PKCS1_2048_SHA256"
    protection_level = "SOFTWARE" # Depends on what you run with your app
  }
}

resource "google_kms_key_ring_import_job" "github_app_keyring_import_job" {
  key_ring = google_kms_key_ring.github_app.id

  import_job_id = "github-app-key-import-job-1"

  import_method    = "RSA_OAEP_3072_SHA1_AES_256"
  protection_level = "SOFTWARE" # Depends on what you run with your app
}

resource "google_kms_crypto_key_iam_member" "gha_is_cloudkms_signer" {
  crypto_key_id = google_kms_crypto_key.github_app_signing_key.id
  role          = "roles/cloudkms.signer"
  member        = "serviceAccount:your-service-account"
}

# Optional: grant cloudkms.viewer so ghat can auto-detect the latest enabled
# key version when kms_key_version is omitted.
resource "google_kms_crypto_key_iam_member" "gha_is_cloudkms_viewer" {
  crypto_key_id = google_kms_crypto_key.github_app_signing_key.id
  role          = "roles/cloudkms.viewer"
  member        = "serviceAccount:your-service-account"
}
```

### Import Your GitHub App Private Key
Example commands on macOS.

```bash
# Convert key format
openssl pkcs8 -topk8 -nocrypt -inform PEM -outform DER -in your-app.private-key.pem -out formatted-your-app-private-key.der

# It seems required
brew install cryptography

# Import key with wrapping encryption
CLOUDSDK_PYTHON_SITEPACKAGES=1 gcloud kms keys versions import \
  --import-job=github-app-key-import-job-1 \
  --location=your-location \
  --keyring=github-app-keyring \
  --key=github-app-signing-key \
  --algorithm=rsa-sign-pkcs1-2048-sha256 \
  --target-key-file=./formatted-your-app-private-key.der
```

## For other use-cases
You can also use this as a standalone CLI tool. Binaries for Linux and macOS are available in [GitHub Releases](https://github.com/yagihash/ghat/releases).

### Installing from GitHub Releases

Download the binary for your platform and verify build provenance with [GitHub Attestation](https://docs.github.com/en/actions/security-guides/using-artifact-attestations-to-establish-provenance-for-builds):

```bash
gh release download --repo yagihash/ghat --pattern "ghat_*_darwin_arm64.tar.gz"
gh attestation verify ghat_*_darwin_arm64.tar.gz --repo yagihash/ghat --signer-workflow yagihash/ghat/.github/workflows/release.yml
tar -xzf ghat_*_darwin_arm64.tar.gz

# macOS only: remove quarantine attribute added by the OS when downloading files
xattr -d com.apple.quarantine ./ghat
```

### Installing with go install

```bash
go install github.com/yagihash/ghat/v2/cmd/ghat@latest
```

### Usage

The command reads the inputs of the action from `INPUT_<NAME>` environment variables, and prints the token to standard output. Its log goes to standard error.

```bash
INPUT_KMS_PROJECT_ID=YOUR_GOOGLE_CLOUD_PROJECT_ID \
INPUT_KMS_KEYRING_ID=YOUR_KMS_KEYRING_ID \
INPUT_KMS_KEY_ID=YOUR_KMS_KEY_ID \
INPUT_KMS_LOCATION=YOUR_KMS_REGION \
INPUT_OWNER=YOUR_GITHUB_USER_OR_ORG_NAME \
INPUT_APP_ID=YOUR_GITHUB_APP_ID \
ghat

# with env vars
GH_TOKEN=$(ghat) gh auth status
```

Nothing revokes a token that the command issued: it stays valid for an hour.

#### In a workflow

Inside GitHub Actions the command does by default what the action does: it masks the token and sets it as the `token` output of the step, and what it prints is meant for the runner. To get the token alone on standard output there, pass `-stdout`. The command does not mask the token then, so mask it before anything else:

```yaml
      - name: Use the command in a step
        env:
          INPUT_APP_ID: your-github-app-id
          # ... the other inputs
        run: |
          token=$(ghat -stdout)
          echo "::add-mask::$token"
          GH_TOKEN="$token" gh auth status
```
