package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/yagihash/ghat/v2/internal/actions"
	"github.com/yagihash/ghat/v2/internal/client"
	"github.com/yagihash/ghat/v2/internal/input"
	"github.com/yagihash/ghat/v2/internal/jwt"
	"github.com/yagihash/ghat/v2/internal/kms"
)

const (
	exitOK = iota
	exitErr
	exitUsage
)

// keySigner is what the command needs from the KMS signer.
type keySigner interface {
	Sign(ctx context.Context, data []byte) ([]byte, error)
	Close() error
	KeyVersionInfo() (version string, autoDetected bool)
	KeyVersionDetectionErr() error
}

// newSigner and newClient are replaced in tests, which have no KMS and talk to
// a local server.
var (
	newSigner = func(ctx context.Context, args *input.Config) (keySigner, error) {
		s, err := kms.NewSigner(ctx, args.KMSProjectID, args.KMSLocation, args.KMSKeyringID, args.KMSKeyID, args.KMSKeyVersion)
		if err != nil {
			return nil, err
		}
		return s, nil
	}
	newClient = client.New
)

func main() {
	os.Exit(realMain(os.Args[1:]))
}

func realMain(argv []string) int {
	flags := flag.NewFlagSet("ghat", flag.ContinueOnError)
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "Usage: ghat [-stdout]")
		fmt.Fprintln(flags.Output(), "\nIssues a GitHub App installation access token. The inputs of the action are read")
		fmt.Fprintln(flags.Output(), "from the INPUT_<NAME> environment variables (INPUT_APP_ID, INPUT_KMS_KEY_ID, ...).")
		fmt.Fprintln(flags.Output())
		flags.PrintDefaults()
	}
	toStdout := flags.Bool("stdout", false, "print the token to standard output also inside GitHub Actions,\nwhere the default is to set the output and the state of the step")
	if err := flags.Parse(argv); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if flags.NArg() > 0 {
		fmt.Fprintf(flags.Output(), "unexpected argument: %s\n", flags.Arg(0))
		flags.Usage()
		return exitUsage
	}

	// Inside GitHub Actions the token goes to the step's output and state, as
	// the action does it, unless -stdout asks for it on standard output. The
	// default must stay this way round: the action is this same binary, and a
	// token it printed would land in the job log.
	asAction := actions.IsGitHubActions() && !*toStdout
	if !asAction {
		// Standard output carries the token and nothing else.
		actions.LogToStderr(true)
	}

	ctx := context.Background()

	args, err := input.Load()
	if err != nil {
		actions.LogError("failed to load inputs: " + err.Error())
		return exitErr
	}

	signer, err := newSigner(ctx, args)
	if err != nil {
		actions.LogError("failed to create signer: " + err.Error())
		return exitErr
	}
	defer func() {
		if err := signer.Close(); err != nil {
			actions.LogWarning("failed to close KMS signer: " + err.Error())
		}
	}()
	if version, autoDetected := signer.KeyVersionInfo(); autoDetected {
		if err := signer.KeyVersionDetectionErr(); err != nil {
			actions.LogWarning(fmt.Sprintf("failed to detect latest KMS key version; using version %q as fallback: %s", version, err))
		} else {
			actions.LogNotice(fmt.Sprintf("auto-detected latest KMS key version: %s", version))
		}
	}

	signedJWT, err := jwt.Build(ctx, signer, args.AppID, time.Now())
	if err != nil {
		actions.LogError("failed to build jwt: " + err.Error())
		return exitErr
	}

	c := newClient(args.BaseURL, signedJWT)

	installation, err := c.GetInstallationByOwner(ctx, args.Owner)
	if err != nil {
		actions.LogError("failed to get installation: " + err.Error())
		return exitErr
	}

	if len(args.Repositories) == 0 {
		actions.LogNotice("Token will be scoped to all repositories accessible by the GitHub App installation")
	} else {
		actions.LogGroup(
			fmt.Sprintf("Token scope: %d repositories", len(args.Repositories)),
			args.Repositories...,
		)
	}

	if len(args.Permissions) == 0 {
		actions.LogNotice("Token will be granted all permissions of the GitHub App installation")
	} else {
		perms := make([]string, 0, len(args.Permissions))
		for k, v := range args.Permissions {
			perms = append(perms, k+":"+v)
		}
		actions.LogGroup(
			fmt.Sprintf("Token scope: %d permissions", len(args.Permissions)),
			perms...,
		)
	}

	accessToken, err := c.GetInstallationAccessToken(ctx, installation.ID, args.Permissions, args.Repositories)
	if err != nil {
		actions.LogError("failed to get access token: " + err.Error())
		return exitErr
	}
	if asAction {
		actions.AddMask(accessToken.Token)

		hash := sha256.Sum256([]byte(accessToken.Token))
		actions.LogNotice("Token hash: " + base64.StdEncoding.EncodeToString(hash[:]))

		if err := actions.SetState("token", accessToken.Token); err != nil {
			revokeOnFailure(ctx, args.BaseURL, accessToken.Token)
			actions.LogError(err.Error())
			return exitErr
		}

		if err := actions.SetOutput("token", accessToken.Token); err != nil {
			revokeOnFailure(ctx, args.BaseURL, accessToken.Token)
			actions.LogError(err.Error())
			return exitErr
		}
	} else {
		fmt.Print(accessToken.Token)
	}

	return exitOK
}

// revokeOnFailure best-effort revokes an already-issued installation access
// token when a subsequent step fails, so the token doesn't outlive the
// workflow run just because the post step never learns about it (e.g. when
// SetState itself failed).
func revokeOnFailure(ctx context.Context, baseURL, token string) {
	if err := newClient(baseURL, token).DeleteInstallationAccessToken(ctx); err != nil {
		actions.LogWarning("failed to revoke token after setup failure: " + err.Error())
	}
}
