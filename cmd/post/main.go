package main

import (
	"context"
	"os"

	"github.com/yagihash/ghat/v2/internal/actions"
	"github.com/yagihash/ghat/v2/internal/client"
	"github.com/yagihash/ghat/v2/internal/input"
)

const (
	exitOK = iota
	exitErr
)

func main() {
	os.Exit(realMain())
}

func realMain() int {
	token, err := actions.GetState("token")
	if err != nil {
		actions.LogError("token is not found in state")
		return exitErr
	}

	args, err := input.Load()
	if err != nil {
		actions.LogError(err.Error())
		return exitErr
	}

	c := client.New(args.BaseURL, token)
	if err := c.DeleteInstallationAccessToken(context.Background()); err != nil {
		actions.LogError(err.Error())
		return exitErr
	}

	actions.LogNotice("Successfully deleted installation access token")

	return exitOK
}
