package main

import (
	"context"
	"errors"
	"net/http"
	"os"

	"github.com/yagihash/ghat/v2/internal/actions"
	"github.com/yagihash/ghat/v2/internal/client"
	"github.com/yagihash/ghat/v2/internal/input"
)

const exitOK = 0

// newClient is replaced in tests, which talk to a local server.
var newClient = client.New

func main() {
	os.Exit(realMain())
}

// realMain revokes the token the main step issued. It never fails the job:
// by now the job's own steps are done, and a failure here cannot bring the
// token back under control. What could not be done is left as a warning.
func realMain() int {
	token, err := actions.GetState("token")
	if err != nil {
		// The main step failed before it issued a token, and has said why.
		actions.LogInfo("No token was issued; nothing to revoke")
		return exitOK
	}

	baseURL, err := input.BaseURL()
	if err != nil {
		actions.LogWarning("failed to revoke the token, it stays valid until it expires: " + err.Error())
		return exitOK
	}

	err = newClient(baseURL, token).DeleteInstallationAccessToken(context.Background())

	var statusErr *client.StatusError
	switch {
	case err == nil:
		actions.LogNotice("Successfully deleted installation access token")
	case errors.As(err, &statusErr) && statusErr.StatusCode == http.StatusUnauthorized:
		// The API no longer knows the token: it expired (an hour after it was
		// issued), or something revoked it before.
		actions.LogInfo("The token is no longer valid (expired or already revoked); nothing to revoke")
	default:
		actions.LogWarning("failed to revoke the token, it stays valid until it expires: " + err.Error())
	}

	return exitOK
}
